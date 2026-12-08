package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/fxamacker/cbor/v2"
	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const appProofBody = `{"device_id":"proof-fixture","name":"Maple Code proof fixture","group":"default"}`

func setupAppTokenProof(t *testing.T) (*model.User, service.AuthIdentity, service.AuthIdentity) {
	t.Helper()
	user, browser := setupAppClientTest(t)
	require.NoError(t, model.InitAuthDataKey())
	previous := system_setting.ServerAddress
	system_setting.ServerAddress = "https://example.com"
	t.Cleanup(func() { system_setting.ServerAddress = previous })
	appBundle, err := service.CreateLoginSession(user.Id, "device", "127.0.0.1", "proof-app")
	require.NoError(t, err)
	app, err := service.ParseAccessToken(appBundle.AccessToken)
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.TokenCreateVerificationPreference{UserID: user.Id, Mode: "on", Version: 1}).Error)
	return user, app, browser
}

func startAppTokenProof(t *testing.T, identity service.AuthIdentity) service.AppTokenProofStart {
	t.Helper()
	response := securityEnrollmentRequest("POST", "/api/token/prepare-create", appProofBody, "", identity, PrepareTokenCreateVerification)
	var prepared struct {
		Success bool
		Data    struct{ Operation service.VerificationOperation }
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &prepared))
	require.True(t, prepared.Success, response.Body.String())
	body, err := common.Marshal(map[string]any{"operation": prepared.Data.Operation})
	require.NoError(t, err)
	response = securityEnrollmentRequest("POST", "/api/app/token/proof/start", string(body), "", identity, StartAppTokenProof)
	var result struct {
		Success bool
		Data    service.AppTokenProofStart
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Equal(t, int64(5), result.Data.Interval)
	require.Equal(t, "https://example.com/app-token-proof?request_id="+result.Data.RequestID, result.Data.VerificationURI)
	require.NotContains(t, response.Body.String(), identity.SessionID)
	require.NotContains(t, response.Body.String(), "access_token")
	return result.Data
}

func appTokenApprovalView(t *testing.T, requestID string, browser service.AuthIdentity) *service.AppTokenProofView {
	t.Helper()
	view, err := service.InspectAppTokenProof(t.Context(), requestID, browser)
	require.NoError(t, err)
	require.Equal(t, service.VerificationScopeAppTokenCreateApprove, view.Operation.Scope)
	return view
}

func approveAppTokenProof(t *testing.T, requestID string, browser service.AuthIdentity, proof string) {
	t.Helper()
	response := securityEnrollmentRequest("POST", "/api/app/token/proof/approve", fmt.Sprintf(`{"request_id":%q}`, requestID), proof, browser, ApproveAppTokenProof)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"success":true`)
}

func TestAppTokenProofPasswordBridgeExactBodyAndSingleUse(t *testing.T) {
	user, app, browser := setupAppTokenProof(t)
	start := startAppTokenProof(t, app)
	view := appTokenApprovalView(t, start.RequestID, browser)
	body, err := common.Marshal(service.VerificationInput{Method: "password", Scope: view.Operation.Scope, Context: view.Operation.Context, Password: "enrollment-password"})
	require.NoError(t, err)
	response := securityEnrollmentRequest("POST", "/api/verify", string(body), "", browser, UniversalVerify)
	var verified struct {
		Success bool
		Data    service.SecurityProof
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &verified))
	require.True(t, verified.Success, response.Body.String())
	approveAppTokenProof(t, start.RequestID, browser, verified.Data.ProofToken)
	result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.NoError(t, err)
	require.Empty(t, result.Error)
	require.NotNil(t, result.Proof)
	require.Equal(t, "token.create", result.Proof.Scope)
	require.LessOrEqual(t, result.Proof.ExpiresAt, verified.Data.ExpiresAt)
	require.NotEqual(t, verified.Data.ProofToken, result.Proof.ProofToken)
	_, err = service.PrepareOperationProof(result.Proof.ProofToken, browser, service.TokenCreateOperation("create", nil, 1, []byte(appProofBody)))
	require.Error(t, err, "app proof must retain the original app SID")
	ensure := func(c *gin.Context) { c.Set("group", user.Group); EnsureAppClientToken(c) }
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", appProofBody, verified.Data.ProofToken, app, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", " "+appProofBody, result.Proof.ProofToken, app, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", appProofBody, result.Proof.ProofToken, app, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"created":true`)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", appProofBody, result.Proof.ProofToken, app, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	replayed, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.NoError(t, err)
	require.Equal(t, "expired_token", replayed.Error)
	require.Nil(t, replayed.Proof)
}

func TestAppTokenProofPasskeyOnlyRealCeremony(t *testing.T) {
	user, app, browser := setupAppTokenProof(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	id := sha256.Sum256(elliptic.Marshal(key.Curve, key.X, key.Y))
	publicKey, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: key.X.FillBytes(make([]byte, 32)), -3: key.Y.FillBytes(make([]byte, 32))})
	require.NoError(t, err)
	rpID := "example.com"
	require.NoError(t, model.DB.Create(&model.PasskeyCredential{UserID: user.Id, RPID: &rpID, Name: "Fixture", CredentialID: base64.StdEncoding.EncodeToString(id[:]), PublicKey: base64.StdEncoding.EncodeToString(publicKey), UserPresent: true, UserVerified: true, AttestationType: "none"}).Error)
	require.NoError(t, model.DB.Model(user).Update("password", "").Error)
	common.PasswordLoginEnabled = false
	start := startAppTokenProof(t, app)
	view := appTokenApprovalView(t, start.RequestID, browser)
	requirements, err := service.GetVerificationRequirements(browser, view.Operation.Scope)
	require.NoError(t, err)
	require.Equal(t, []service.VerificationMethodOption{{Method: "passkey", Available: true}}, requirements.Methods)
	body, err := common.Marshal(view.Operation)
	require.NoError(t, err)
	response := securityEnrollmentRequest("POST", "/api/user/passkey/verify/begin", string(body), "", browser, PasskeyVerifyBegin)
	var envelope securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	require.True(t, envelope.Success, response.Body.String())
	var begin struct {
		FlowToken string `json:"flow_token"`
		Options   struct {
			PublicKey struct {
				Challenge string `json:"challenge"`
			} `json:"publicKey"`
		} `json:"options"`
	}
	require.NoError(t, common.Unmarshal(envelope.Data, &begin))
	finish, err := common.Marshal(passkeyFinishRequest{FlowToken: begin.FlowToken, Credential: securityPasskeyResponse(t, key, begin.Options.PublicKey.Challenge, false, 1)})
	require.NoError(t, err)
	response = securityEnrollmentRequest("POST", "/api/user/passkey/verify/finish", string(finish), "", browser, PasskeyVerifyFinish)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	require.True(t, envelope.Success, response.Body.String())
	var proof service.SecurityProof
	require.NoError(t, common.Unmarshal(envelope.Data, &proof))
	approveAppTokenProof(t, start.RequestID, browser, proof.ProofToken)
	result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.NoError(t, err)
	require.NotNil(t, result.Proof)
	require.Equal(t, "passkey", result.Proof.Method)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", appProofBody, result.Proof.ProofToken, app, func(c *gin.Context) { c.Set("group", user.Group); EnsureAppClientToken(c) })
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"created":true`)
}

func TestAppTokenProofPollingDenialCancellationAndExpiry(t *testing.T) {
	_, app, browser := setupAppTokenProof(t)
	start := startAppTokenProof(t, app)
	for _, expected := range []string{"authorization_pending", "slow_down", "slow_down"} {
		result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
		require.NoError(t, err)
		require.Equal(t, expected, result.Error)
		if expected == "slow_down" {
			require.GreaterOrEqual(t, result.Interval, int64(10))
		}
	}
	require.NoError(t, service.DecideAppTokenProof(t.Context(), start.RequestID, browser, false, nil))
	result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.NoError(t, err)
	require.Equal(t, "access_denied", result.Error)
	for _, approved := range []bool{false, true} {
		start = startAppTokenProof(t, app)
		if approved {
			view := appTokenApprovalView(t, start.RequestID, browser)
			approveAppTokenProof(t, start.RequestID, browser, issueSecurityEnrollmentProof(t, browser, view.Operation, "password"))
		}
		result, err = service.PollAppTokenProof(t.Context(), start.RequestID, app, true)
		require.NoError(t, err)
		require.Equal(t, "cancelled", result.Error)
		result, err = service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
		require.NoError(t, err)
		require.Equal(t, "cancelled", result.Error)
		require.Error(t, service.DecideAppTokenProof(t.Context(), start.RequestID, browser, false, nil))
	}
	start = startAppTokenProof(t, app)
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeAppTokenProof).Update("expires_at", time.Now().Add(-time.Second)).Error)
	result, err = service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.NoError(t, err)
	require.Equal(t, "expired_token", result.Error)
}

func TestAppTokenProofIdentityAndPreferenceRevocation(t *testing.T) {
	for _, mutation := range []string{"app revoked", "browser revoked", "auth version", "preference", "factor removed"} {
		t.Run(mutation, func(t *testing.T) {
			user, app, browser := setupAppTokenProof(t)
			start := startAppTokenProof(t, app)
			view := appTokenApprovalView(t, start.RequestID, browser)
			approveAppTokenProof(t, start.RequestID, browser, issueSecurityEnrollmentProof(t, browser, view.Operation, "password"))
			switch mutation {
			case "app revoked":
				_, err := model.RevokeUserSession(user.Id, app.SessionID, "fixture")
				require.NoError(t, err)
			case "browser revoked":
				_, err := model.RevokeUserSession(user.Id, browser.SessionID, "fixture")
				require.NoError(t, err)
			case "auth version":
				require.NoError(t, model.DB.Model(user).Update("auth_version", 2).Error)
			case "preference":
				require.NoError(t, model.DB.Model(&model.TokenCreateVerificationPreference{}).Where("user_id = ?", user.Id).Update("version", 2).Error)
			case "factor removed":
				require.NoError(t, model.DB.Model(user).Update("password", "").Error)
			}
			result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
			require.NoError(t, err)
			require.Equal(t, "access_denied", result.Error)
			require.Nil(t, result.Proof)
		})
	}
}

func TestAppTokenProofRejectsCrossIdentityScopeAndRequest(t *testing.T) {
	_, app, browser := setupAppTokenProof(t)
	first, second := startAppTokenProof(t, app), startAppTokenProof(t, app)
	view := appTokenApprovalView(t, first.RequestID, browser)
	proof := issueSecurityEnrollmentProof(t, browser, view.Operation, "password")
	for _, identity := range []service.AuthIdentity{browser, {UserID: app.UserID + 1, SessionID: app.SessionID, SubsiteID: 0, UserAuthVersion: 1, SessionVersion: 1}, {UserID: app.UserID, SessionID: app.SessionID, SubsiteID: 9, UserAuthVersion: 1, SessionVersion: 1}} {
		result, err := service.PollAppTokenProof(t.Context(), first.RequestID, identity, false)
		require.NoError(t, err)
		require.Nil(t, result.Proof)
		require.Equal(t, "expired_token", result.Error)
	}
	response := securityEnrollmentRequest("POST", "/api/app/token/proof/approve", fmt.Sprintf(`{"request_id":%q}`, second.RequestID), proof, browser, ApproveAppTokenProof)
	require.Equal(t, http.StatusForbidden, response.Code)
	deviceProof := issueSecurityEnrollmentProof(t, browser, service.AppDeviceApprovalOperation(fmt.Sprintf("%064x", 1)), "password")
	response = securityEnrollmentRequest("POST", "/api/app/token/proof/approve", fmt.Sprintf(`{"request_id":%q}`, first.RequestID), deviceProof, browser, ApproveAppTokenProof)
	require.Equal(t, http.StatusForbidden, response.Code)
	wrong := browser
	wrong.UserID++
	_, err := service.InspectAppTokenProof(t.Context(), first.RequestID, wrong)
	require.ErrorIs(t, err, service.ErrVerificationForbidden)
	pat := app
	pat.SessionID = model.AccessTokenSessionID(1)
	_, err = service.StartAppTokenProof(t.Context(), pat, service.TokenCreateOperation("create", nil, 1, []byte(appProofBody)))
	require.ErrorIs(t, err, service.ErrVerificationForbidden)
	_, err = service.GetVerificationRequirements(pat, service.VerificationScopeAppTokenCreateApprove)
	require.ErrorIs(t, err, service.ErrVerificationForbidden)
	approveAppTokenProof(t, first.RequestID, browser, proof)
}

func TestAppTokenProofConcurrentPollAndRollback(t *testing.T) {
	_, app, browser := setupAppTokenProof(t)
	start := startAppTokenProof(t, app)
	view := appTokenApprovalView(t, start.RequestID, browser)
	approveAppTokenProof(t, start.RequestID, browser, issueSecurityEnrollmentProof(t, browser, view.Operation, "password"))
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("app-token-proof:fail", func(tx *gorm.DB) {
		if tx.Statement.Table == "auth_flows" {
			_ = tx.AddError(errors.New("private-proof-storage-error"))
		}
	}))
	_, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.Error(t, err)
	require.NoError(t, model.DB.Callback().Create().Remove("app-token-proof:fail"))
	results := make(chan *service.AppTokenProofPoll, 2)
	errors := make(chan error, 2)
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
			results <- result
			errors <- err
		})
	}
	workers.Wait()
	close(results)
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	issued := 0
	for result := range results {
		if result.Proof != nil {
			issued++
		} else {
			require.Equal(t, "expired_token", result.Error)
		}
	}
	require.Equal(t, 1, issued)
}

func TestAppTokenProofTwoFAAndExistingAuthFlowRestart(t *testing.T) {
	user, app, browser := setupAppTokenProof(t)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	legacyToken, legacy, err := model.CreateAuthFlow(model.AuthFlowCreate{Purpose: "oauth", UserId: user.Id, SessionId: browser.SessionID, Payload: "representative existing payload", ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, model.DB.AutoMigrate(&model.AuthFlow{}))
	}
	preserved, err := model.GetAuthFlow(legacyToken, model.AuthFlowMatch{Purpose: "oauth", UserId: user.Id})
	require.NoError(t, err)
	require.Equal(t, legacy.Id, preserved.Id)
	require.Equal(t, legacy.Payload, preserved.Payload)
	duplicate := *legacy
	duplicate.Id = 0
	require.Error(t, model.DB.Create(&duplicate).Error, "existing token uniqueness survives repeated startup")
	start := startAppTokenProof(t, app)
	view := appTokenApprovalView(t, start.RequestID, browser)
	code, err := totp.GenerateCode("JBSWY3DPEHPK3PXP", time.Now())
	require.NoError(t, err)
	proof, err := service.VerifySecurityInput(browser, service.VerificationInput{Method: "2fa", Scope: view.Operation.Scope, Context: view.Operation.Context, Code: code})
	require.NoError(t, err)
	approveAppTokenProof(t, start.RequestID, browser, proof.ProofToken)
	result, err := service.PollAppTokenProof(t.Context(), start.RequestID, app, false)
	require.NoError(t, err)
	require.NotNil(t, result.Proof)
	require.Equal(t, "2fa", result.Proof.Method)
}

func TestAppTokenProofHTTPJWTAndBrowserOriginContracts(t *testing.T) {
	user, app, browser := setupAppTokenProof(t)
	previousSecure, previousTrusted := common.SessionCookieSecure, common.SessionCookieTrustedURLs
	common.SessionCookieSecure, common.SessionCookieTrustedURLs = true, []string{"https://example.com"}
	t.Cleanup(func() { common.SessionCookieSecure, common.SessionCookieTrustedURLs = previousSecure, previousTrusted })
	router := gin.New()
	RegisterAppTokenProofRoutes(router.Group("/api/app", middleware.UserAuth(), middleware.DisableCache()))
	appToken, _, err := service.IssueAccessToken(app)
	require.NoError(t, err)
	browserToken, _, err := service.IssueAccessToken(browser)
	require.NoError(t, err)
	request := func(method, path, body, token, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://example.com"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	body, err := common.Marshal(map[string]any{"operation": service.TokenCreateOperation("create", nil, 1, []byte(appProofBody))})
	require.NoError(t, err)
	response := request("POST", "/api/app/token/proof/start", string(body), appToken, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var started struct {
		Success bool
		Data    service.AppTokenProofStart
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &started))
	require.True(t, started.Success, response.Body.String())
	viewURL := "/api/app/token/proof/authorization?request_id=" + started.Data.RequestID
	for _, origin := range []string{"", "null", "https://example.com.attacker.example"} {
		response = request("GET", viewURL, "", browserToken, origin)
		require.Equal(t, http.StatusForbidden, response.Code)
		require.Contains(t, response.Body.String(), "AUTH_ORIGIN_FORBIDDEN")
	}
	response = request("GET", viewURL, "", browserToken, "https://example.com")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var inspected struct {
		Success bool
		Data    service.AppTokenProofView
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &inspected))
	require.True(t, inspected.Success)
	requestBody := fmt.Sprintf(`{"request_id":%q}`, started.Data.RequestID)
	response = request("POST", "/api/app/token/proof/poll", requestBody, appToken, "")
	appDeviceProtocolError(t, response, "authorization_pending")
	response = request("POST", "/api/app/token/proof/cancel", requestBody, appToken, "")
	appDeviceProtocolError(t, response, "cancelled")
	pat, _ := createScopedAccessToken(t, user.Id, 0, "api_key:write")
	response = request("POST", "/api/app/token/proof/start", string(body), pat, "")
	require.Equal(t, http.StatusForbidden, response.Code)
	require.Contains(t, response.Body.String(), "AUTH_SESSION_REQUIRED")
	var logs []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action LIKE ?", "app.token.proof.%").Find(&logs).Error)
	require.NotEmpty(t, logs)
	encoded, err := common.Marshal(logs)
	require.NoError(t, err)
	for _, secret := range []string{appToken, browserToken, started.Data.RequestID, app.SessionID, browser.SessionID, "enrollment-password"} {
		require.NotContains(t, string(encoded), secret)
	}
}
