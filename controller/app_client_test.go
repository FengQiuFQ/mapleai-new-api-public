package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/QuantumNous/new-api/service/androidattestation"
	"github.com/QuantumNous/new-api/service/humancheck"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAndroidAttestationHTTPContractAndBounds(t *testing.T) {
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ENABLED", "true")
	t.Setenv("MAPLE_ANDROID_ATTESTATION_RELEASE_SHA256", strings.Repeat("01", 32))
	t.Setenv("MAPLE_ANDROID_ATTESTATION_DEBUG_ENABLED", "false")
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ALLOWED_HOSTS", "mapleai.dev")
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedis })
	gin.SetMode(gin.TestMode)
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.POST("/challenge", StartAppAttestation)
	router.POST("/verify", VerifyAppAttestation)
	post := func(path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "https://mapleai.dev"+path, strings.NewReader(body))
		request.RemoteAddr = "192.0.2.10:4433"
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		assert.Contains(t, response.Header().Get("Cache-Control"), "no-store")
		return response
	}
	for _, scope := range []string{"email", "checkin"} {
		response := post("/challenge", `{"version":1,"scope":"`+scope+`","client_nonce":"`+strings.Repeat("A", 43)+`"}`)
		require.Equal(t, http.StatusOK, response.Code)
		var result struct {
			Success bool                                 `json:"success"`
			Data    androidattestation.ChallengeResponse `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		assert.True(t, result.Success)
		assert.Equal(t, 1, result.Data.Version)
		assert.Equal(t, scope, result.Data.Scope)
		assert.Len(t, result.Data.ChallengeID, 43)
		assert.Len(t, result.Data.Challenge, 43)
		assert.InDelta(t, time.Now().Add(time.Minute).Unix(), result.Data.ExpiresAt, 2)
	}
	for _, invalid := range []string{`{}`, `{"version":1,"scope":"login","client_nonce":"bad"}`, `{}` + `{}`, `{"padding":"` + strings.Repeat("x", 1024) + `"}`} {
		response := post("/challenge", invalid)
		assert.Equal(t, http.StatusBadRequest, response.Code)
		assert.Contains(t, response.Body.String(), "ATTESTATION_FAILED")
	}
	response := post("/verify", `{"signature":"`+strings.Repeat("x", 64<<10)+`"}`)
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.NotContains(t, response.Body.String(), strings.Repeat("x", 32))
	t.Setenv("MAPLE_ANDROID_ATTESTATION_ENABLED", "false")
	response = post("/challenge", `{"version":1,"scope":"email","client_nonce":"`+strings.Repeat("A", 43)+`"}`)
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Contains(t, response.Body.String(), "ATTESTATION_UNAVAILABLE")
}

func TestAppClientCheckinRequiresScopedVerificationAndAwardsOnce(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Checkin{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	previousCheckin := *operation_setting.GetCheckinSetting()
	*operation_setting.GetCheckinSetting() = operation_setting.CheckinSetting{Enabled: true, MinQuota: 7, MaxQuota: 7}
	previousTurnstile := common.TurnstileCheckEnabled
	common.TurnstileCheckEnabled = false
	t.Setenv("CAP_FORCE_DISABLE", "false")
	for _, name := range []string{"cap", "tencent_captcha", "aliyun_captcha"} {
		settings := config.GlobalConfig.Get(name)
		previous, err := config.ConfigToMap(settings)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, config.UpdateConfigFromMap(settings, previous)) })
		values := map[string]string{"enabled": "false"}
		if name == "cap" {
			values = map[string]string{"enabled": "true", "challenge_count": "10", "difficulty": "2", "token_ttl_seconds": "60"}
		}
		require.NoError(t, config.UpdateConfigFromMap(settings, values))
	}
	t.Cleanup(func() {
		*operation_setting.GetCheckinSetting() = previousCheckin
		common.TurnstileCheckEnabled = previousTurnstile
	})
	accessToken, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	self := router.Group("/api/user", middleware.UserAuth())
	self.GET("/checkin", GetCheckinStatus)
	self.POST("/checkin", middleware.TurnstileCheck("checkin"), middleware.CapCheck("checkin"), DoCheckin)
	request := func(method, path, token string, authenticated bool, extra map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "https://mapleai.dev"+path, nil)
		req.RemoteAddr = "192.0.2.11:4433"
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+accessToken)
		}
		if token != "" {
			req.Header.Set(middleware.CapTokenHeader, token)
		}
		for name, value := range extra {
			req.Header.Set(name, value)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	issue := func(scope string) string {
		verifier := humancheck.DefaultCap()
		body, err := verifier.Challenge(scope, time.Now())
		require.NoError(t, err)
		encoded, err := common.Marshal(body)
		require.NoError(t, err)
		var challenge struct {
			Challenge struct{ C, S, D int } `json:"challenge"`
			Token     string                `json:"token"`
		}
		require.NoError(t, common.Unmarshal(encoded, &challenge))
		solutions := make([]int, challenge.Challenge.C)
		for i := range solutions {
			salt, target := humancheck.CapPuzzle(challenge.Token, i+1, challenge.Challenge.S, challenge.Challenge.D)
			for nonce := 0; ; nonce++ {
				digest := sha256.Sum256([]byte(fmt.Sprintf("%s%d", salt, nonce)))
				if strings.HasPrefix(hex.EncodeToString(digest[:]), target) {
					solutions[i] = nonce
					break
				}
			}
		}
		encoded, err = common.Marshal(map[string]any{"token": challenge.Token, "solutions": solutions})
		require.NoError(t, err)
		proof, err := verifier.Redeem(context.Background(), scope, encoded, time.Now())
		require.NoError(t, err)
		return proof.Token
	}
	proof := issue("checkin")
	response := request(http.MethodPost, "/api/user/checkin", proof, false, nil)
	assert.Equal(t, http.StatusUnauthorized, response.Code, "human proof never authenticates an account")
	response = request(http.MethodPost, "/api/user/checkin", "", true, nil)
	assert.Contains(t, response.Body.String(), middleware.HumanCheckRequired)
	response = request(http.MethodPost, "/api/user/checkin", issue("login"), true, nil)
	assert.Contains(t, response.Body.String(), middleware.HumanCheckFailed)
	response = request(http.MethodPost, "/api/user/checkin", proof, true, map[string]string{androidattestation.TokenHeader: strings.Repeat("A", 43)})
	assert.Contains(t, response.Body.String(), middleware.HumanCheckFailed, "TEE and provider tokens are mutually exclusive")
	response = request(http.MethodPost, "/api/user/checkin", proof, true, nil)
	assert.Contains(t, response.Body.String(), `"success":true`)
	assert.Contains(t, response.Body.String(), `"quota_awarded":7`)
	response = request(http.MethodPost, "/api/user/checkin", proof, true, nil)
	assert.Contains(t, response.Body.String(), middleware.HumanCheckFailed, "a consumed proof cannot repeat the mutation")
	response = request(http.MethodPost, "/api/user/checkin", issue("checkin"), true, nil)
	assert.Contains(t, response.Body.String(), `"success":false`, "a fresh proof cannot award a second daily checkin")
	response = request(http.MethodGet, "/api/user/checkin", "", true, nil)
	assert.Contains(t, response.Body.String(), `"success":true`, "status reads do not need a human proof")
	var count int64
	require.NoError(t, model.DB.Model(&model.Checkin{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	var updated model.User
	require.NoError(t, model.DB.First(&updated, user.Id).Error)
	assert.Equal(t, user.Quota+7, updated.Quota)
}

func setupAppClientTest(t *testing.T) (*model.User, service.AuthIdentity) {
	t.Helper()
	user, identity := setupSecurityEnrollmentTest(t)
	models := []any{&model.Token{}, &model.TeamToken{}, &model.TokenSecret{}, &model.TokenCreationRequest{}, &model.TokenCreateVerificationPreference{}, &model.Channel{}, &model.Ability{}, &model.Model{}, &model.Vendor{}}
	require.NoError(t, model.DB.AutoMigrate(models...))
	ordinary := model.Token{UserId: user.Id, Name: "Existing ordinary key", Key: "ordinary-key-fixture-predating-app-binding", Status: 1, UnlimitedQuota: true, ExpiredTime: -1, Group: "default"}
	require.NoError(t, ordinary.Insert())
	require.NoError(t, model.DB.AutoMigrate(&model.AppClientToken{}))
	require.NoError(t, model.DB.AutoMigrate(&model.AppClientToken{}))
	preserved, err := model.GetTokenById(ordinary.Id)
	require.NoError(t, err)
	require.Equal(t, ordinary.KeyHash, preserved.KeyHash)
	require.Equal(t, ordinary.Name, preserved.Name)
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	previousGroups, previousAuto := setting.UserUsableGroups2JSONString(), setting.AutoGroups2JsonString()
	previousRatios, previousPassword := ratio_setting.GroupRatio2JSONString(), common.PasswordLoginEnabled
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","auto":"Auto"}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default","vip"]`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2}`))
	common.PasswordLoginEnabled = true
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(previousAuto))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		common.PasswordLoginEnabled = previousPassword
		model.InvalidatePricingCache()
	})
	return user, identity
}

func TestAppClientTokenHTTPIdempotencyPolicyAndIsolation(t *testing.T) {
	user, identity := setupAppClientTest(t)
	ensure := func(c *gin.Context) {
		c.Set("group", user.Group)
		EnsureAppClientToken(c)
	}
	body := `{"device_id":"device-one","name":"Maple_Code / fixture","group":"default"}`
	response := securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var first struct {
		Success bool                       `json:"success"`
		Data    model.AppClientTokenResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &first))
	require.True(t, first.Success, response.Body.String())
	require.True(t, first.Data.Created)
	require.True(t, strings.HasPrefix(first.Data.Key, "sk-"))
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	raw := strings.TrimPrefix(first.Data.Key, "sk-")
	stored, err := model.ValidateUserToken(raw)
	require.NoError(t, err)
	require.Equal(t, first.Data.ID, stored.Id)
	var sealed model.AppClientToken
	require.NoError(t, model.DB.First(&sealed, "token_id = ?", first.Data.ID).Error)
	require.True(t, strings.HasPrefix(sealed.SecretBox, common.AuthDataSealedPrefix))
	require.NotContains(t, sealed.SecretBox, raw)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", strings.Replace(body, "fixture", "renamed", 1), "", identity, ensure)
	var reused struct {
		Data model.AppClientTokenResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &reused))
	assert.Equal(t, first.Data.ID, reused.Data.ID)
	assert.Equal(t, first.Data.Key, reused.Data.Key)
	assert.False(t, reused.Data.Created)
	assert.Equal(t, first.Data.Name, reused.Data.Name)
	for _, badBox := range []string{raw, common.AuthDataSealedPrefix + "corrupt"} {
		require.NoError(t, model.DB.Model(&model.AppClientToken{}).Where("token_id = ?", first.Data.ID).Update("secret_box", badBox).Error)
		response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, ensure)
		var failed struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &failed))
		assert.False(t, failed.Success)
		assert.Equal(t, common.ErrAuthDataKey.Error(), failed.Message)
		assert.NotContains(t, response.Body.String(), raw)
	}
	require.NoError(t, model.DB.Model(&model.AppClientToken{}).Where("token_id = ?", first.Data.ID).Update("secret_box", sealed.SecretBox).Error)
	for _, test := range []struct {
		name    string
		updates map[string]any
		status  int
		code    string
	}{
		{"disabled", map[string]any{"status": common.TokenStatusDisabled}, common.TokenStatusDisabled, "token_disabled"},
		{"expired", map[string]any{"status": common.TokenStatusEnabled, "expired_time": common.GetTimestamp() - 1}, common.TokenStatusExpired, "token_expired"},
		{"exhausted", map[string]any{"expired_time": -1, "unlimited_quota": false, "remain_quota": 0}, common.TokenStatusExhausted, "insufficient_quota"},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", first.Data.ID).Updates(test.updates).Error)
			response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, ensure)
			require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
			var result struct {
				Success bool                       `json:"success"`
				Code    string                     `json:"code"`
				Data    model.AppClientTokenResult `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success)
			assert.Equal(t, test.status, result.Data.Status)
			assert.Equal(t, test.code, result.Code)
			assert.Equal(t, first.Data.ID, result.Data.ID)
			assert.Empty(t, result.Data.Key)
			assert.Empty(t, result.Data.RecoveryID)
		})
	}
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", first.Data.ID).Updates(map[string]any{"status": 1, "unlimited_quota": true}).Error)
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Count(&count).Error)
	require.Equal(t, int64(2), count)

	other := &model.User{Username: "app-other-user", AffCode: "app-other-aff", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1}
	require.NoError(t, model.DB.Create(other).Error)
	bundle, err := service.CreateLoginSession(other.Id, "password", "127.0.0.1", "app-fixture")
	require.NoError(t, err)
	otherIdentity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", otherIdentity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NotContains(t, response.Body.String(), raw)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, func(c *gin.Context) {
		c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 17}))
		ensure(c)
	})
	require.Equal(t, http.StatusForbidden, response.Code)
	require.NotContains(t, response.Body.String(), raw)

	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			<-start
			results <- securityEnrollmentRequest("POST", "/api/app/token/ensure", strings.Replace(body, "device-one", "concurrent-device", 1), "", identity, ensure)
		}()
	}
	close(start)
	created := 0
	var concurrentKey string
	for range 2 {
		response := <-results
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var result struct {
			Data model.AppClientTokenResult `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		if result.Data.Created {
			created++
		}
		if concurrentKey == "" {
			concurrentKey = result.Data.Key
		}
		assert.Equal(t, concurrentKey, result.Data.Key)
	}
	assert.Equal(t, 1, created)
	response = securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":0}`, "", identity, UpdateTokenCreateVerification)
	require.Equal(t, http.StatusOK, response.Code)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	require.Contains(t, response.Body.String(), "SECURITY_PROOF_REQUIRED")
	require.Equal(t, "/api/token/prepare-create", response.Header().Get("X-Security-Prepare"))
	proof := issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, 1, []byte(body)), "password")
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, proof, identity, ensure)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), first.Data.Key)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, proof, identity, ensure)
	require.Equal(t, http.StatusForbidden, response.Code)
	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Find(&audits).Error)
	require.NotEmpty(t, audits)
	for _, audit := range audits {
		if audit.Action == "app.token.ensure" {
			assert.NotZero(t, audit.UserId)
			assert.Equal(t, common.RoleCommonUser, audit.ActorRole)
		}
	}
	auditJSON, err := common.Marshal(audits)
	require.NoError(t, err)
	assert.NotContains(t, string(auditJSON), raw)
	assert.NotContains(t, string(auditJSON), concurrentKey)
	require.NoError(t, model.DB.Model(&model.TokenCreateVerificationPreference{}).Where("user_id = ?", user.Id).Update("mode", "off").Error)
	require.NoError(t, model.DB.Delete(&model.Token{}, first.Data.ID).Error)
	response = securityEnrollmentRequest("POST", "/api/app/token/ensure", body, "", identity, ensure)
	require.Equal(t, http.StatusConflict, response.Code)
	require.NotContains(t, response.Body.String(), raw)
}

func TestAppClientTokenRecovery(t *testing.T) {
	for _, test := range []struct {
		name, group, code                    string
		rotate, moved, deleted, requireProof bool
	}{
		{"deleted auto", "auto", "token_deleted", false, false, true, false},
		{"rotated then deleted", "vip", "token_deleted", true, false, true, true},
		{"rotated", "default", "token_credential_changed", true, false, false, false},
		{"moved", "default", "token_credential_changed", false, true, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			user, identity := setupAppClientTest(t)
			ensure := func(c *gin.Context) { c.Set("group", user.Group); EnsureAppClientToken(c) }
			type responseBody struct {
				Code string                     `json:"code"`
				Data model.AppClientTokenResult `json:"data"`
			}
			post := func(body, proof string, expected int) responseBody {
				t.Helper()
				resp := securityEnrollmentRequest("POST", "/api/app/token/ensure", body, proof, identity, ensure)
				require.Equal(t, expected, resp.Code)
				var result responseBody
				require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &result))
				if expected != http.StatusOK {
					require.Empty(t, result.Data.Key)
				}
				return result
			}
			body := fmt.Sprintf(`{"device_id":"same-phone","name":"Phone","group":%q}`, test.group)
			initial := post(body, "", http.StatusOK).Data
			require.True(t, initial.Created)
			original, err := model.GetTokenById(initial.ID)
			require.NoError(t, err)
			if test.rotate {
				newRaw, err := common.GenerateKey()
				require.NoError(t, err)
				original, err = model.RotateTokenCredentialForIssuance(t.Context(), &model.TokenCreateAuthorization{Identity: identity}, initial.ID, original.CredentialVersion, newRaw)
				require.NoError(t, err)
			}
			if test.moved {
				require.NoError(t, model.DB.Model(original).Update("group", "vip").Error)
			}
			if test.deleted {
				require.NoError(t, original.Delete())
			}
			version := int64(0)
			if test.requireProof {
				resp := securityEnrollmentRequest("PUT", "/api/token/verification", `{"mode":"on","expected_version":0}`, "", identity, UpdateTokenCreateVerification)
				require.Equal(t, http.StatusOK, resp.Code)
				version++
			}
			problem := post(body, "", http.StatusConflict)
			require.Equal(t, test.code, problem.Code)
			require.Regexp(t, `^[0-9a-f]{64}$`, problem.Data.RecoveryID)
			rebuild := strings.TrimSuffix(body, "}") + `,"recovery_id":"` + problem.Data.RecoveryID + `"}`
			assert.Equal(t, "SECURITY_PROOF_REQUIRED", post(rebuild, "", http.StatusForbidden).Code)
			proofFor := func(payload string) string {
				return issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, version, []byte(payload)), "password")
			}
			post(rebuild, proofFor(body), http.StatusForbidden)
			wrongDevice := strings.Replace(rebuild, "same-phone", "other-phone", 1)
			assert.Equal(t, "token_recovery_stale", post(wrongDevice, proofFor(wrongDevice), http.StatusConflict).Code)
			if test.moved {
				prior := operation_setting.GetMaxUserTokens()
				t.Cleanup(func() { operation_setting.GetTokenSetting().MaxUserTokens = prior })
				operation_setting.GetTokenSetting().MaxUserTokens = 2
				assert.Equal(t, "token_limit_reached", post(rebuild, proofFor(rebuild), http.StatusConflict).Code)
				operation_setting.GetTokenSetting().MaxUserTokens = prior
			}
			proof := proofFor(rebuild)
			post(" "+rebuild, proof, http.StatusForbidden)
			fresh := post(rebuild, proof, http.StatusOK).Data
			require.True(t, fresh.Created)
			assert.NotEqual(t, initial.ID, fresh.ID)
			assert.Equal(t, test.group, fresh.Group)
			assert.NotEmpty(t, fresh.Key)
			assert.NotEqual(t, initial.Key, fresh.Key)
			assert.Empty(t, fresh.RecoveryID)
			post(rebuild, proof, http.StatusForbidden)
			assert.Equal(t, "token_recovery_stale", post(rebuild, proofFor(rebuild), http.StatusConflict).Code)
			reused := post(body, proofFor(body), http.StatusOK).Data
			assert.False(t, reused.Created)
			assert.Equal(t, fresh.ID, reused.ID)
			assert.Equal(t, fresh.Key, reused.Key)
			var audits []model.AuditLog
			require.NoError(t, model.LOG_DB.Where("action = ?", "app.token.ensure").Find(&audits).Error)
			auditJSON, err := common.Marshal(audits)
			require.NoError(t, err)
			assert.Contains(t, string(auditJSON), fmt.Sprintf(`"replaced_id":%d`, initial.ID))
			assert.NotContains(t, string(auditJSON), problem.Data.RecoveryID)
			assert.NotContains(t, string(auditJSON), fresh.Key)
			var old model.Token
			require.NoError(t, model.DB.Unscoped().First(&old, initial.ID).Error)
			assert.Equal(t, test.deleted, old.DeletedAt.Valid)
			assert.Equal(t, original.Group, old.Group)
			assert.Equal(t, original.KeyHash, old.KeyHash)
			var count int64
			require.NoError(t, model.DB.Model(&model.AppClientToken{}).Where("user_id = ?", user.Id).Count(&count).Error)
			assert.Equal(t, int64(1), count)
			require.NoError(t, model.DB.Unscoped().Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
			assert.Equal(t, int64(3), count, "ordinary key, old key and one replacement")
		})
	}
}

func TestAppClientTokenRecoveryConcurrentAndRestricted(t *testing.T) {
	user, identity := setupAppClientTest(t)
	ensure := func(c *gin.Context) { c.Set("group", user.Group); EnsureAppClientToken(c) }
	const path = "/api/app/token/ensure"
	const body = `{"device_id":"phone","name":"Phone","group":"default"}`
	response := securityEnrollmentRequest("POST", path, body, "", identity, ensure)
	require.Equal(t, http.StatusOK, response.Code)
	var envelope struct {
		Data model.AppClientTokenResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	id := envelope.Data.ID
	require.NotZero(t, id)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", id).Update("group", "vip").Error)
	response = securityEnrollmentRequest("POST", path, body, "", identity, ensure)
	require.Equal(t, http.StatusConflict, response.Code)
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &envelope))
	require.NotEmpty(t, envelope.Data.RecoveryID)
	recovery := strings.TrimSuffix(body, "}") + `,"recovery_id":"` + envelope.Data.RecoveryID + `"}`
	proof := func() string {
		return issueSecurityEnrollmentProof(t, identity, service.TokenCreateOperation("create", nil, 0, []byte(recovery)), "password")
	}
	for _, state := range []int{common.TokenStatusDisabled, common.TokenStatusExpired, common.TokenStatusExhausted} {
		authorized := proof()
		require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", id).Update("status", state).Error)
		response = securityEnrollmentRequest("POST", path, recovery, authorized, identity, ensure)
		require.Equal(t, http.StatusConflict, response.Code)
		assert.NotContains(t, response.Body.String(), "recovery_id")
		response = securityEnrollmentRequest("POST", path, body, "", identity, ensure)
		require.Equal(t, http.StatusConflict, response.Code)
		assert.NotContains(t, response.Body.String(), "recovery_id")
	}
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", id).Update("status", common.TokenStatusEnabled).Error)
	start := make(chan struct{})
	statuses := make(chan int, 2)
	for range 2 {
		authorized := proof()
		go func() {
			<-start
			statuses <- securityEnrollmentRequest("POST", path, recovery, authorized, identity, ensure).Code
		}()
	}
	close(start)
	assert.ElementsMatch(t, []int{http.StatusOK, http.StatusConflict}, []int{<-statuses, <-statuses})
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.Equal(t, int64(3), count)
}

func TestAppClientUsageHTTPDatesDSTAndLogIsolation(t *testing.T) {
	user, identity := setupAppClientTest(t)
	zone, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	for _, test := range []struct {
		day   string
		hours int
	}{
		{"2026-03-08", 23},
		{"2026-11-01", 25},
	} {
		t.Run(test.day, func(t *testing.T) {
			start, err := time.ParseInLocation("2006-01-02", test.day, zone)
			require.NoError(t, err)
			end := start.AddDate(0, 0, 1)
			require.Equal(t, time.Duration(test.hours)*time.Hour, end.Sub(start))
			logs := []model.Log{
				{UserId: user.Id, CreatedAt: start.Unix() - 1, Type: model.LogTypeConsume, ModelName: "before", Quota: 99},
				{UserId: user.Id, CreatedAt: start.Unix(), Type: model.LogTypeConsume, ModelName: "first", Quota: 7, PromptTokens: 100, CompletionTokens: 10},
				{UserId: user.Id, CreatedAt: end.Unix() - 1, Type: model.LogTypeConsume, ModelName: "second", Quota: 11, PromptTokens: 200, CompletionTokens: 20},
				{UserId: user.Id, CreatedAt: end.Unix(), Type: model.LogTypeConsume, ModelName: "after", Quota: 99},
				{UserId: user.Id + 1, CreatedAt: start.Unix(), Type: model.LogTypeConsume, ModelName: "other-user", Quota: 99},
				{UserId: user.Id, SubsiteID: 3, CreatedAt: start.Unix(), Type: model.LogTypeConsume, ModelName: "other-tenant", Quota: 99},
				{UserId: user.Id, CreatedAt: start.Unix(), Type: model.LogTypeTopup, ModelName: "not-consumption", Quota: 99},
			}
			require.NoError(t, model.LOG_DB.Create(&logs).Error)
			for _, groupBy := range []string{"day", "model"} {
				path := fmt.Sprintf("/api/app/usage/summary?start=%s&end=%s&tz=America/New_York&group_by=%s", test.day, test.day, groupBy)
				response := securityEnrollmentRequest("GET", path, "", "", identity, GetAppClientUsageSummary)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				var result struct {
					Success bool                        `json:"success"`
					Data    model.AppClientUsageSummary `json:"data"`
				}
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				require.True(t, result.Success)
				assert.Equal(t, model.AppClientUsageTotals{Quota: 18, Requests: 2, PromptTokens: 300, CompletionTokens: 30}, result.Data.AppClientUsageTotals)
				if groupBy == "day" {
					require.Len(t, result.Data.Buckets, 1)
					assert.Equal(t, test.day, result.Data.Buckets[0].Key)
				} else {
					require.Len(t, result.Data.Buckets, 2)
					assert.Equal(t, "first", result.Data.Buckets[0].Key)
					assert.Equal(t, "second", result.Data.Buckets[1].Key)
				}
			}
		})
	}
	for _, query := range []string{"start=invalid&end=2026-11-01", "start=2026-11-02&end=2026-11-01", "start=2026-11-01&end=2026-11-01&tz=Invalid/Zone", "start=2026-11-01&end=2026-11-01&group_by=channel"} {
		response := securityEnrollmentRequest("GET", "/api/app/usage/summary?"+query, "", "", identity, GetAppClientUsageSummary)
		assert.Equal(t, http.StatusBadRequest, response.Code)
	}
	response := securityEnrollmentRequest("GET", "/api/app/usage/summary?start=2026-12-01&end=2026-12-01", "", "", identity, GetAppClientUsageSummary)
	require.Equal(t, http.StatusOK, response.Code)
	var empty struct {
		Data model.AppClientUsageSummary `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &empty))
	assert.Zero(t, empty.Data.AppClientUsageTotals)
	assert.Empty(t, empty.Data.Buckets)
}

func TestAppClientModelsHTTPRoutesPricesAndUnknownCapabilities(t *testing.T) {
	_, identity := setupAppClientTest(t)
	previousModelRatio, previousCompletion := ratio_setting.ModelRatio2JSONString(), ratio_setting.CompletionRatio2JSONString()
	previousConfig := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousModelRatio))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(previousCompletion))
		config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": previousConfig["billing_setting.billing_mode"], "billing_expr": previousConfig["billing_setting.billing_expr"], "group_billing_expr": previousConfig[billing_setting.GroupBillingExprOption]})
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"app-known":0.5,"app-dynamic":1,"app-scoped":1}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"app-known":3}`))
	expression := `tier("base", p * 2 + c * 8) * (hour("UTC") < 6 ? 0.5 : 1)`
	encodedExpressions, err := common.Marshal(map[string]string{"app-dynamic": expression})
	require.NoError(t, err)
	groupExpression := `tier("group", p * 5 + c * 9)`
	encodedGroupExpressions, err := common.Marshal(map[string]map[string]string{"default": {"app-group-only": groupExpression}, "vip": {"app-scoped": `tier("foreign", p * 99)`}})
	require.NoError(t, err)
	config.UpdateConfigFromMap(config.GlobalConfig.Get("billing_setting"), map[string]string{"billing_mode": `{"app-dynamic":"tiered_expr"}`, "billing_expr": string(encodedExpressions), "group_billing_expr": string(encodedGroupExpressions)})
	vendor := model.Vendor{Name: "fixture-vendor", Status: 1}
	require.NoError(t, model.DB.Create(&vendor).Error)
	require.NoError(t, model.DB.Create(&model.Model{ModelName: "app-known", Status: 1, VendorID: vendor.Id, Description: "Configured description"}).Error)
	for _, channel := range []model.Channel{
		{Id: 101, Status: 1, Type: 1, Name: "fixture", Key: "fixture", Models: "app-known,app-dynamic,app-group-only,app-scoped,app-unpriced", Group: "default"},
		{Id: 102, Status: 1, Type: 1, Name: "other-tenant", Key: "fixture", Models: "private-model,app-scoped", Group: "default", SubsiteID: 4},
	} {
		require.NoError(t, model.DB.Create(&channel).Error)
	}
	for _, ability := range []model.Ability{
		{Group: "default", Model: "app-known", ChannelId: 101, Enabled: true},
		{Group: "vip", Model: "app-known", ChannelId: 101, Enabled: true},
		{Group: "default", Model: "app-dynamic", ChannelId: 101, Enabled: true},
		{Group: "default", Model: "app-group-only", ChannelId: 101, Enabled: true},
		{Group: "default", Model: "app-scoped", ChannelId: 101, Enabled: true},
		{Group: "vip", Model: "app-scoped", ChannelId: 102, Enabled: true},
		{Group: "default", Model: "app-unpriced", ChannelId: 101, Enabled: true},
		{Group: "default", Model: "private-model", ChannelId: 102, Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&ability).Error)
	}
	model.InvalidatePricingCache()
	for _, group := range []string{"default", "auto"} {
		response := securityEnrollmentRequest("GET", "/api/app/models?group="+group, "", "", identity, GetAppClientModels)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var result struct {
			Success bool             `json:"success"`
			Data    []appClientModel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.Len(t, result.Data, 4)
		dynamic, groupOnly, known, scoped := result.Data[0], result.Data[1], result.Data[2], result.Data[3]
		assert.Equal(t, expression, dynamic.Pricing.BillingExpr)
		assert.True(t, dynamic.Pricing.Dynamic)
		assert.Nil(t, dynamic.Pricing.Input)
		assert.Equal(t, "app-group-only", groupOnly.ID)
		assert.Equal(t, map[string]string{"default": groupExpression}, groupOnly.Pricing.GroupBillingExpr)
		assert.True(t, groupOnly.Pricing.Dynamic)
		assert.Nil(t, groupOnly.Pricing.Input)
		assert.Equal(t, "app-scoped", scoped.ID)
		assert.Equal(t, []string{"default"}, scoped.Pricing.EnableGroup)
		assert.Equal(t, map[string]float64{"default": 1}, scoped.GroupRatios)
		assert.Empty(t, scoped.Pricing.GroupBillingExpr)
		assert.Equal(t, "fixture-vendor", known.Vendor)
		assert.Equal(t, "Configured description", known.Pricing.Description)
		if group == "auto" {
			assert.True(t, known.Pricing.Dynamic)
			assert.Nil(t, known.Pricing.Input)
			assert.Equal(t, map[string]float64{"default": 1, "vip": 2}, known.GroupRatios)
		} else {
			assert.False(t, scoped.Pricing.Dynamic)
			require.NotNil(t, known.Pricing.Input)
			assert.Equal(t, 0.5*1000000/common.QuotaPerUnit, *known.Pricing.Input)
			require.NotNil(t, known.Pricing.Output)
			assert.Equal(t, *known.Pricing.Input*3, *known.Pricing.Output)
		}
		for _, unknown := range []string{"context_window", "max_output_tokens", "vision", "reasoning", "tool_call", "structured_output"} {
			assert.NotContains(t, response.Body.String(), `"`+unknown+`"`)
		}
	}
	response := securityEnrollmentRequest("GET", "/api/app/models?group=unavailable", "", "", identity, GetAppClientModels)
	assert.Equal(t, http.StatusForbidden, response.Code)
}
