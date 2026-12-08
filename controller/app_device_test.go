package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAppDeviceHTTP(t *testing.T) (*model.User, service.AuthIdentity) {
	t.Helper()
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.InitAuthDataKey())
	require.NoError(t, model.DB.AutoMigrate(model.AppDeviceMigrationModels()...))
	previousAddress, previousPassword := system_setting.ServerAddress, common.PasswordLoginEnabled
	system_setting.ServerAddress, common.PasswordLoginEnabled = "https://example.com", true
	t.Cleanup(func() { system_setting.ServerAddress, common.PasswordLoginEnabled = previousAddress, previousPassword })
	return user, identity
}

func createAppDeviceHTTP(t *testing.T, identity service.AuthIdentity) service.AppDeviceCode {
	t.Helper()
	response := securityEnrollmentRequest("POST", "/api/app/device/code", `{"client":"maple_code","device_name":"Pixel fixture"}`, "", identity, AppDeviceCode)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	var payload struct {
		Success bool                  `json:"success"`
		Data    service.AppDeviceCode `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.Equal(t, int64(600), payload.Data.ExpiresIn)
	require.Equal(t, int64(5), payload.Data.Interval)
	require.Equal(t, "https://example.com/device", payload.Data.VerificationURI)
	require.Contains(t, payload.Data.VerificationURIComplete, payload.Data.UserCode)
	return payload.Data
}

func pollAppDeviceHTTP(t *testing.T, identity service.AuthIdentity, code string) *httptest.ResponseRecorder {
	t.Helper()
	return securityEnrollmentRequest("POST", "/api/app/device/token", fmt.Sprintf(`{"device_code":%q}`, code), "", identity, AppDeviceToken)
}

func appDeviceProtocolError(t *testing.T, response *httptest.ResponseRecorder, expected string) {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Error string `json:"error"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
	require.False(t, payload.Success)
	require.Equal(t, expected, payload.Data.Error)
	require.Empty(t, response.Result().Cookies())
}

func TestAppDeviceHTTPApprovalCreatesIndependentSingleUseSession(t *testing.T) {
	user, identity := setupAppDeviceHTTP(t)
	code := createAppDeviceHTTP(t, identity)
	requestID := service.AppDeviceHash(code.DeviceCode)
	var row model.AppDeviceAuthorization
	require.NoError(t, model.DB.First(&row, "device_hash = ?", requestID).Error)
	require.NotContains(t, fmt.Sprintf("%+v", row), code.DeviceCode)
	require.NotContains(t, fmt.Sprintf("%+v", row), code.UserCode)
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, code.DeviceCode), "authorization_pending")
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, code.DeviceCode), "slow_down")
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, code.DeviceCode), "slow_down")
	require.NoError(t, model.DB.First(&row, "device_hash = ?", requestID).Error)
	require.Equal(t, int64(15), row.PollInterval)
	response := securityEnrollmentRequest("GET", "/api/app/device/authorization?code="+strings.ToLower(code.UserCode), "", "", identity, InspectAppDevice)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "Pixel fixture")
	require.Contains(t, response.Body.String(), requestID)
	require.NotContains(t, response.Body.String(), code.DeviceCode)
	request := fmt.Sprintf(`{"request_id":%q}`, requestID)
	response = securityEnrollmentRequest("POST", "/api/app/device/approve", request, "", identity, ApproveAppDevice)
	require.Equal(t, http.StatusForbidden, response.Code)
	require.Contains(t, response.Body.String(), "SECURITY_PROOF_REQUIRED")
	proofRequest := fmt.Sprintf(`{"method":"password","scope":"app.device.authorize","context":{"request_id":%q},"password":"enrollment-password"}`, requestID)
	response = securityEnrollmentRequest("POST", "/api/verify", proofRequest, "", identity, UniversalVerify)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var verified struct {
		Success bool                  `json:"success"`
		Data    service.SecurityProof `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &verified))
	require.True(t, verified.Success)
	response = securityEnrollmentRequest("POST", "/api/app/device/approve", request, verified.Data.ProofToken, identity, ApproveAppDevice)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, model.DB.Model(&row).Update("next_poll_at", 0).Error)
	response = pollAppDeviceHTTP(t, identity, code.DeviceCode)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string `json:"access_token"`
			User        struct {
				ID int `json:"id"`
			} `json:"user"`
			Session service.LoginSessionView `json:"session"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success)
	require.Equal(t, user.Id, result.Data.User.ID)
	require.NotEqual(t, identity.SessionID, result.Data.Session.SID)
	require.Equal(t, "device", result.Data.Session.LoginMethod)
	deviceIdentity, err := service.ParseAccessToken(result.Data.AccessToken)
	require.NoError(t, err)
	require.Equal(t, result.Data.Session.SID, deviceIdentity.SessionID)
	var refresh *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == service.RefreshCookieName {
			refresh = cookie
		}
	}
	require.NotNil(t, refresh)
	require.True(t, refresh.HttpOnly)
	require.Equal(t, "/api/user/auth", refresh.Path)
	refreshed, _, err := service.RefreshLoginSession(refresh.Value, deviceIdentity.SessionID, "127.0.0.1", "fixture")
	require.NoError(t, err)
	require.Equal(t, deviceIdentity.SessionID, refreshed.Session.SID)
	_, _, err = service.ValidateLoginSession(identity)
	require.NoError(t, err, "device session must not rotate the browser identity")
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, code.DeviceCode), "expired_token")
	response = securityEnrollmentRequest("POST", "/api/app/device/approve", request, verified.Data.ProofToken, identity, ApproveAppDevice)
	require.NotEqual(t, http.StatusOK, response.Code)
}

func TestAppDeviceHTTPDenialExpiryAndTenantIsolation(t *testing.T) {
	_, identity := setupAppDeviceHTTP(t)
	code := createAppDeviceHTTP(t, identity)
	hash := service.AppDeviceHash(code.DeviceCode)
	result, err := model.RedeemAppDeviceAuthorization(hash, 99, time.Now().Unix(), func(*model.User) (*model.UserSession, error) {
		t.Fatal("cross-tenant grant reached session creation")
		return nil, nil
	})
	require.NoError(t, err)
	require.Equal(t, "expired_token", result.Error)
	request := fmt.Sprintf(`{"request_id":%q}`, hash)
	response := securityEnrollmentRequest("POST", "/api/app/device/deny", request, "", identity, DenyAppDevice)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, code.DeviceCode), "access_denied")
	expired := createAppDeviceHTTP(t, identity)
	require.NoError(t, model.DB.Model(&model.AppDeviceAuthorization{}).Where("device_hash = ?", service.AppDeviceHash(expired.DeviceCode)).Update("expires_at", time.Now().Unix()-1).Error)
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, expired.DeviceCode), "expired_token")
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, "invalid"), "expired_token")
}

func TestAppDeviceHTTPExactProofAndCurrentIdentityRequired(t *testing.T) {
	user, identity := setupAppDeviceHTTP(t)
	first, second := createAppDeviceHTTP(t, identity), createAppDeviceHTTP(t, identity)
	firstID, secondID := service.AppDeviceHash(first.DeviceCode), service.AppDeviceHash(second.DeviceCode)
	proof := issueSecurityEnrollmentProof(t, identity, service.AppDeviceApprovalOperation(firstID), "password")
	response := securityEnrollmentRequest("POST", "/api/app/device/approve", fmt.Sprintf(`{"request_id":%q}`, secondID), proof, identity, ApproveAppDevice)
	require.Equal(t, http.StatusForbidden, response.Code)
	require.Contains(t, response.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	response = securityEnrollmentRequest("POST", "/api/app/device/approve", fmt.Sprintf(`{"request_id":%q}`, firstID), proof, identity, ApproveAppDevice)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, model.DB.Model(user).Update("auth_version", gorm.Expr("auth_version + 1")).Error)
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, first.DeviceCode), "access_denied")
	pat := identity
	pat.SessionID = model.AccessTokenSessionID(1)
	response = securityEnrollmentRequest("POST", "/api/app/device/deny", fmt.Sprintf(`{"request_id":%q}`, secondID), "", pat, DenyAppDevice)
	require.Equal(t, http.StatusForbidden, response.Code)
	_, err := service.GetVerificationRequirements(pat, service.VerificationScopeAppDeviceAuthorize)
	require.ErrorIs(t, err, service.ErrVerificationForbidden)
}

func TestAppDeviceHTTPStorageFailureDoesNotBecomePending(t *testing.T) {
	_, identity := setupAppDeviceHTTP(t)
	code := createAppDeviceHTTP(t, identity)
	require.NoError(t, model.DB.Migrator().DropTable(&model.AppDeviceAuthorization{}))
	response := pollAppDeviceHTTP(t, identity, code.DeviceCode)
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.Contains(t, response.Body.String(), "AUTH_INTERNAL_ERROR")
	require.NotContains(t, response.Body.String(), "authorization_pending")
	require.NotContains(t, response.Body.String(), code.DeviceCode)
}

func TestAppClientAuthenticationCodesPreserveLoginAndVerificationSemantics(t *testing.T) {
	user, identity := setupAppDeviceHTTP(t)
	for _, tc := range []struct {
		name, body, code, message string
		status                    int
	}{
		{"invalid payload", `{`, "AUTH_INVALID_REQUEST", "Invalid parameters", http.StatusOK},
		{"missing credentials", `{}`, "AUTH_INVALID_REQUEST", "Invalid parameters", http.StatusOK},
		{"incorrect password", `{"username":"enrollment-user","password":"incorrect"}`, "AUTH_INVALID_CREDENTIALS", "Username or password is incorrect, or user has been banned", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := securityEnrollmentRequest("POST", "/api/user/login", tc.body, "", identity, Login)
			require.Equal(t, tc.status, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), fmt.Sprintf(`"code":%q`, tc.code))
			require.Contains(t, response.Body.String(), tc.message)
			require.NotContains(t, response.Body.String(), "access_token")
		})
	}
	common.PasswordLoginEnabled = false
	response := securityEnrollmentRequest("POST", "/api/user/login", `{}`, "", identity, Login)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "AUTH_LOGIN_DISABLED")
	common.PasswordLoginEnabled = true
	common.PasswordLoginEncryptionEnabled = true
	response = securityEnrollmentRequest("POST", "/api/user/login", `{"username":"enrollment-user","password":"enrollment-password"}`, "", identity, Login)
	require.Contains(t, response.Body.String(), "AUTH_INVALID_REQUEST")
	response = securityEnrollmentRequest("POST", "/api/user/login", `{"username":"enrollment-user","password_encrypted":"bad-ciphertext","encryption_key_id":"bad-key"}`, "", identity, Login)
	require.Equal(t, http.StatusUnauthorized, response.Code)
	require.Contains(t, response.Body.String(), "AUTH_INVALID_CREDENTIALS")
	common.PasswordLoginEncryptionEnabled = false
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	response = securityEnrollmentRequest("POST", "/api/user/login", `{"username":"enrollment-user","password":"enrollment-password"}`, "", identity, Login)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "AUTH_VERIFICATION_REQUIRED")
	var challenge struct {
		Success bool                   `json:"success"`
		Data    service.LoginChallenge `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &challenge))
	require.True(t, challenge.Success)
	require.True(t, challenge.Data.RequireVerification)
	require.NotEmpty(t, challenge.Data.FlowToken)
	require.NotContains(t, response.Body.String(), "access_token")
	response = securityEnrollmentRequest("POST", "/api/user/login/2fa", fmt.Sprintf(`{"flow_token":%q,"method":"2fa","code":"invalid"}`, challenge.Data.FlowToken), "", identity, VerifyLogin)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "SECURITY_VERIFICATION_FAILED")
	var pending model.AuthFlow
	require.NoError(t, model.DB.Where("purpose = ? AND user_id = ?", model.AuthFlowPurposeLoginVerification, user.Id).First(&pending).Error)
	require.Nil(t, pending.ConsumedAt, "invalid factor must not consume the challenge")
	_, err := service.GetVerificationRequirements(identity, service.VerificationScopeAppDeviceAuthorize)
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&pending).Update("expires_at", time.Now().Add(-time.Second)).Error)
	response = securityEnrollmentRequest("POST", "/api/user/login/2fa", fmt.Sprintf(`{"flow_token":%q,"method":"2fa","code":"invalid"}`, challenge.Data.FlowToken), "", identity, VerifyLogin)
	require.Contains(t, response.Body.String(), "AUTH_FLOW_INVALID")
	require.NoError(t, model.DB.Migrator().DropTable(&model.User{}))
	response = securityEnrollmentRequest("POST", "/api/user/login", `{"username":"enrollment-user","password":"incorrect"}`, "", identity, Login)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "AUTH_INTERNAL_ERROR")
	require.NotContains(t, response.Body.String(), "no such table")
}

func TestAppDeviceHTTPFailedSessionCreationRollsBackConsumption(t *testing.T) {
	_, identity := setupAppDeviceHTTP(t)
	code := createAppDeviceHTTP(t, identity)
	requestID := service.AppDeviceHash(code.DeviceCode)
	proof := issueSecurityEnrollmentProof(t, identity, service.AppDeviceApprovalOperation(requestID), "password")
	response := securityEnrollmentRequest("POST", "/api/app/device/approve", fmt.Sprintf(`{"request_id":%q}`, requestID), proof, identity, ApproveAppDevice)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("app-device:session-fail", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_sessions" {
			_ = tx.AddError(errors.New("private-session-storage-failure"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, model.DB.Callback().Create().Remove("app-device:session-fail")) })
	response = pollAppDeviceHTTP(t, identity, code.DeviceCode)
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.NotContains(t, response.Body.String(), "private-session-storage-failure")
	require.Empty(t, response.Result().Cookies())
	var row model.AppDeviceAuthorization
	require.NoError(t, model.DB.First(&row, "device_hash = ?", requestID).Error)
	require.Equal(t, model.AppDeviceApproved, row.Status)
	require.Zero(t, row.ConsumedAt)
	var count int64
	require.NoError(t, model.DB.Model(&model.UserSession{}).Count(&count).Error)
	require.Equal(t, int64(1), count)
	require.NoError(t, model.DB.Callback().Create().Remove("app-device:session-fail"))
	response = pollAppDeviceHTTP(t, identity, code.DeviceCode)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"success":true`)
	appDeviceProtocolError(t, pollAppDeviceHTTP(t, identity, code.DeviceCode), "expired_token")
}

func TestAppClientTokenFailuresHaveCodesWithoutChangingHTTPStatus(t *testing.T) {
	user, _ := setupAppDeviceHTTP(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}))
	router := gin.New()
	router.GET("/v1/models", middleware.TokenAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"disabled", common.TokenStatusDisabled, "token_disabled"},
		{"quota", common.TokenStatusExhausted, "insufficient_quota"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := &model.Token{UserId: user.Id, Name: tc.name, Key: "device-client-" + tc.name, Status: tc.status, ExpiredTime: -1}
			require.NoError(t, model.DB.Create(token).Error)
			request := httptest.NewRequest("GET", "/v1/models", nil)
			request.Header.Set("Authorization", "Bearer sk-"+token.Key)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			require.Equal(t, http.StatusUnauthorized, response.Code, response.Body.String())
			require.Contains(t, response.Body.String(), tc.code)
			require.NotContains(t, response.Body.String(), token.Key)
		})
	}
}
