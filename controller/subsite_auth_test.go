package controller

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/fxamacker/cbor/v2"
	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteConflictResponseIsTranslatable(t *testing.T) {
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	subsiteResult(c, nil, fmt.Errorf("save: %w", model.ErrSubsiteConflict))
	require.Equal(t, http.StatusConflict, response.Code)
	var body struct {
		MessageKey string `json:"message_key"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "Subsite changed. Reload before saving.", body.MessageKey)
}

func TestSubsiteApplicationOpeningHTTPConsentAndTenantIsolation(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	logConnection, err := model.LOG_DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, logConnection.Close()) })
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.TopUp{}, &model.SubscriptionOrder{}))
	user.Quota = 100000000
	require.NoError(t, model.DB.Model(user).Update("quota", user.Quota).Error)
	policy, err := model.GetSubsiteApplicationPolicy(t.Context())
	require.NoError(t, err)
	status, err := model.GetSubsiteApplicationStatus(t.Context(), user.Id)
	require.NoError(t, err)
	call := func(body string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
		return securityEnrollmentRequest(http.MethodPost, "/api/subsite/application", body, "", identity, func(c *gin.Context) {
			c.Set("subsite_actor_id", user.Id)
			handler(c)
		})
	}
	for _, body := range []string{`{"site_name":"Site","reason":"Plan"}`, `{"site_name":"Site","reason":"Plan","policy_revision":1}`, `{"site_name":"Site","reason":"Plan","expected_fee_quota":0}`} {
		response := call(body, SubmitSubsiteApplication)
		assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	}
	wrongFee := fmt.Sprintf(`{"site_name":"Site","reason":"Plan","policy_revision":%d,"expected_fee_quota":0}`, policy.Revision)
	response := call(wrongFee, SubmitSubsiteApplication)
	assert.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	body := fmt.Sprintf(`{"site_name":"Site","reason":"Plan","policy_revision":%d,"expected_fee_quota":%d}`, policy.Revision, status.RequiredFeeQuota)
	response = call(body, func(c *gin.Context) {
		c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 99}))
		subsiteInteractiveMain(c)
		if !c.IsAborted() {
			SubmitSubsiteApplication(c)
		}
	})
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	response = call(body, SubmitSubsiteApplication)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"status":"approved"`)
	assert.NotContains(t, response.Body.String(), "verified_event_receipt")
	site, err := model.GetSubsiteByOwner(user.Id)
	require.NoError(t, err)
	assert.Equal(t, model.SubsiteActive, site.Status)
	require.NoError(t, model.DB.First(user, user.Id).Error)
	assert.Equal(t, 100000000-status.RequiredFeeQuota, user.Quota)
}

func TestSubsiteApplicationOpeningPolicyRequiresBoundSingleUseProof(t *testing.T) {
	user, identity := setupSecurityEnrollmentTest(t)
	logConnection, err := model.LOG_DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, logConnection.Close()) })
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleAdminUser).Error)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: "fixture-only", IsEnabled: true}).Error)
	policy, err := model.GetSubsiteApplicationPolicy(t.Context())
	require.NoError(t, err)
	body := fmt.Sprintf(`{"self_apply_enabled":true,"auto_approve":false,"min_total_recharged":500,"balance_fee":188,"revision":%d}`, policy.Revision)
	call := func(body, proof string) *httptest.ResponseRecorder {
		return securityEnrollmentRequest(http.MethodPut, "/api/admin/subsites/application-policy", body, proof, identity, func(c *gin.Context) {
			c.Set("subsite_actor_id", user.Id)
			UpdateSubsiteApplicationPolicy(c)
		})
	}
	response := call(body, "")
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	digest := sha256.Sum256([]byte(body))
	context, err := common.Marshal(service.SubsiteManageContext{SubsiteID: 0, Action: "policy", TargetID: 0, Revision: policy.Revision, Digest: hex.EncodeToString(digest[:])})
	require.NoError(t, err)
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeSubsiteManage, Context: context}, service.VerificationMethodTwoFA)
	response = call(strings.Replace(body, `"balance_fee":188`, `"balance_fee":189`, 1), proof)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	response = call(body, proof)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	saved, err := model.GetSubsiteApplicationPolicy(t.Context())
	require.NoError(t, err)
	assert.False(t, saved.AutoApprove)
	assert.Equal(t, policy.Revision+1, saved.Revision)
	response = call(body, proof)
	assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
	assert.Error(t, model.UpdateOption("SubsiteApplicationPolicy", `{"revision":999,"balance_fee":0}`), "generic options must not bypass the proof-bound policy editor")
}

func TestSubsiteApplicationOpeningFulfillmentRetryRequiresBoundSingleUseProof(t *testing.T) {
	admin, identity := setupSecurityEnrollmentTest(t)
	logConnection, err := model.LOG_DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, logConnection.Close()) })
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	require.NoError(t, model.DB.Model(admin).Update("role", common.RoleAdminUser).Error)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: admin.Id, Secret: "fixture-only", IsEnabled: true}).Error)
	owner := model.User{Username: "retry-owner", AffCode: "retry-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, model.DB.Create(&owner).Error)
	site, err := model.CreateSubsite(t.Context(), admin.Id, owner.Id, "Retry site")
	require.NoError(t, err)
	body := fmt.Sprintf(`{"revision":%d,"target":"domain"}`, site.Revision)
	call := func(body, proof string) *httptest.ResponseRecorder {
		return securityEnrollmentRequest(http.MethodPost, fmt.Sprintf("/api/admin/subsites/%d/fulfillment/retry", site.ID), body, proof, identity, func(c *gin.Context) {
			c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(site.ID)}}
			c.Set("subsite_actor_id", admin.Id)
			RetrySubsiteFulfillment(c)
		})
	}
	assert.Equal(t, http.StatusForbidden, call(body, "").Code)
	digest := sha256.Sum256([]byte(body))
	context, err := common.Marshal(service.SubsiteManageContext{SubsiteID: site.ID, Action: "fulfillment_retry", Revision: site.Revision, Digest: hex.EncodeToString(digest[:])})
	require.NoError(t, err)
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeSubsiteManage, Context: context}, service.VerificationMethodTwoFA)
	assert.Equal(t, http.StatusForbidden, call(strings.Replace(body, "domain", "email", 1), proof).Code)
	response := call(body, proof)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Contains(t, response.Body.String(), `"status":"queued"`)
	assert.NotContains(t, response.Body.String(), "lease_id")
	assert.Equal(t, http.StatusForbidden, call(body, proof).Code)
}

func subsiteAuthRequest(method, path, body string, tenantID int, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	if tenantID > 0 {
		c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: tenantID, Domain: "example.com"}))
	}
	handler(c)
	return response
}

func TestSubsiteLoginVerificationWrongSiteDoesNotConsumeChallenge(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	user.SubsiteID = 7
	require.NoError(t, model.DB.Model(user).Update("subsite_id", user.SubsiteID).Error)
	factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
	require.NoError(t, model.DB.Create(factor).Error)
	challenge, err := service.StartLoginVerification(user, "password", nil)
	require.NoError(t, err)
	require.NotNil(t, challenge)
	code, err := totp.GenerateCode(factor.Secret, time.Now())
	require.NoError(t, err)
	body, err := common.Marshal(map[string]string{"flow_token": challenge.FlowToken, "code": code})
	require.NoError(t, err)
	for _, tenantID := range []int{0, 8, 7} {
		response := subsiteAuthRequest(http.MethodPost, "/api/user/login/verify", string(body), tenantID, VerifyLogin)
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		assert.Equal(t, tenantID == 7, result.Success, response.Body.String())
		if tenantID != 7 {
			_, err := model.GetAuthFlow(challenge.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification, SubsiteID: &user.SubsiteID})
			require.NoError(t, err, "cross-site requests must not consume the challenge")
			assert.Empty(t, response.Header().Values("Set-Cookie"))
			continue
		}
		var bundle service.AuthBundle
		require.NoError(t, common.Unmarshal(result.Data, &bundle))
		identity, err := service.ParseAccessToken(bundle.AccessToken)
		require.NoError(t, err)
		assert.Equal(t, user.SubsiteID, identity.SubsiteID)
		assert.Equal(t, user.Id, identity.UserID)
	}
}

func TestSubsiteOAuthCreatesItsOwnIdentityInsteadOfUsingMainSiteBinding(t *testing.T) {
	mainUser, _ := setupSecurityEnrollmentTest(t)
	previousRegister, previousQuota := common.RegisterEnabled, common.QuotaForNewUser
	common.RegisterEnabled, common.QuotaForNewUser = true, 0
	t.Cleanup(func() { common.RegisterEnabled, common.QuotaForNewUser = previousRegister, previousQuota })
	require.NoError(t, model.DB.Model(mainUser).Update("github_id", "shared-provider-account").Error)
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/github", nil)
	c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7, Domain: "example.com"}))
	provider := &oauth.GitHubProvider{}
	providerUser := &oauth.OAuthUser{ProviderUserID: "shared-provider-account", Username: "tenant-github-user"}
	created, migration, err := findOrCreateOAuthUser(c, provider, providerUser, &oauth.OAuthToken{}, "", "")
	require.NoError(t, err)
	assert.Nil(t, migration)
	assert.NotEqual(t, mainUser.Id, created.Id)
	assert.Equal(t, 7, created.SubsiteID)
	assert.Equal(t, providerUser.ProviderUserID, created.GitHubId)
	assert.Equal(t, 7, buildSelfUserData(created)["subsite_id"])
	existing, _, err := findOrCreateOAuthUser(c, provider, providerUser, &oauth.OAuthToken{}, "", "")
	require.NoError(t, err)
	assert.Equal(t, created.Id, existing.Id)
	mainBinding, err := findOAuthUserInSubsite(provider, providerUser.ProviderUserID, 0)
	require.NoError(t, err)
	assert.Equal(t, mainUser.Id, mainBinding.Id)
}

func TestSubsiteWeChatLoginSelectsOnlyCurrentSiteAccount(t *testing.T) {
	mainUser, _ := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.Model(mainUser).Update("wechat_id", "shared-wechat-account").Error)
	tenantUser := model.User{Username: "tenant-wechat-user", AffCode: "tenant-wechat-aff", WeChatId: "shared-wechat-account", SubsiteID: 7, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1, Group: "default"}
	require.NoError(t, model.DB.Create(&tenantUser).Error)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":"shared-wechat-account"}`))
	}))
	t.Cleanup(upstream.Close)
	previousEnabled, previousAddress, previousRegister := common.WeChatAuthEnabled, common.WeChatServerAddress, common.RegisterEnabled
	common.WeChatAuthEnabled, common.WeChatServerAddress, common.RegisterEnabled = true, upstream.URL, false
	t.Cleanup(func() {
		common.WeChatAuthEnabled, common.WeChatServerAddress, common.RegisterEnabled = previousEnabled, previousAddress, previousRegister
	})
	for _, test := range []struct{ tenantID, userID int }{{0, mainUser.Id}, {7, tenantUser.Id}, {8, 0}} {
		response := subsiteAuthRequest(http.MethodGet, "/api/oauth/wechat?code=fixture-code", "", test.tenantID, WeChatAuth)
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		assert.Equal(t, test.userID > 0, result.Success, response.Body.String())
		if test.userID == 0 {
			assert.Empty(t, response.Header().Values("Set-Cookie"))
			continue
		}
		var bundle service.AuthBundle
		require.NoError(t, common.Unmarshal(result.Data, &bundle))
		identity, err := service.ParseAccessToken(bundle.AccessToken)
		require.NoError(t, err)
		assert.Equal(t, test.userID, identity.UserID)
		assert.Equal(t, test.tenantID, identity.SubsiteID)
	}
}

func TestSubsiteTwoPasskeysCanIssueTenantSessions(t *testing.T) {
	owner, _ := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Subsite{}, &model.SubsiteDomain{}))
	user := &model.User{Username: "tenant-passkey-user", AffCode: "tenant-passkey-aff", Password: owner.Password, SubsiteID: 7, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, model.DB.Create(user).Error)
	site := model.Subsite{ID: 7, OwnerUserID: owner.Id, Status: model.SubsiteActive, SiteName: "Tenant", Revision: 1}
	require.NoError(t, model.DB.Create(&site).Error)
	now := time.Now()
	domain := model.SubsiteDomain{SubsiteID: 7, Domain: "tenant.example.com", Status: model.SubsiteActive, DNSVerifiedAt: &now, CNAMEVerifiedAt: &now, CertStatus: "valid"}
	require.NoError(t, model.DB.Create(&domain).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "tenant-registration")
	require.NoError(t, err)
	identity, err := service.ParseAccessToken(bundle.AccessToken)
	require.NoError(t, err)
	inTenant := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7, Domain: domain.Domain}))
			c.Request.Header.Set("Origin", "https://"+domain.Domain)
			c.Set("user_subsite_id", 7)
			handler(c)
		}
	}
	keys := []*ecdsa.PrivateKey{}
	for _, name := range []string{"Tenant phone", "Tenant laptop"} {
		method := service.VerificationMethodPassword
		if len(keys) > 0 {
			method = service.VerificationMethodPasskey
		}
		proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopePasskeyRegister}, method)
		begin := decodePasskeyDomainBegin(t, securityEnrollmentRequest(http.MethodPost, "/api/user/passkey/register/begin", "", proof, identity, inTenant(PasskeyRegisterBegin)))
		assert.Equal(t, domain.Domain, begin.Options.PublicKey.RP.ID)
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)
		keys = append(keys, key)
		var credential map[string]any
		require.NoError(t, common.Unmarshal(securityPasskeyResponse(t, key, begin.Options.PublicKey.Challenge, true, 0), &credential))
		response := credential["response"].(map[string]any)
		clientData, err := common.Marshal(map[string]string{"type": "webauthn.create", "challenge": begin.Options.PublicKey.Challenge, "origin": "https://" + domain.Domain})
		require.NoError(t, err)
		response["clientDataJSON"] = base64.RawURLEncoding.EncodeToString(clientData)
		encodedAttestation, err := base64.RawURLEncoding.DecodeString(response["attestationObject"].(string))
		require.NoError(t, err)
		var attestation map[string]any
		require.NoError(t, cbor.Unmarshal(encodedAttestation, &attestation))
		authData := attestation["authData"].([]byte)
		rpHash := sha256.Sum256([]byte(domain.Domain))
		copy(authData[:32], rpHash[:])
		encodedAttestation, err = cbor.Marshal(attestation)
		require.NoError(t, err)
		response["attestationObject"] = base64.RawURLEncoding.EncodeToString(encodedAttestation)
		body, err := common.Marshal(map[string]any{"flow_token": begin.FlowToken, "credential": credential, "name": name})
		require.NoError(t, err)
		finished := securityEnrollmentRequest(http.MethodPost, "/api/user/passkey/register/finish", string(body), "", identity, inTenant(PasskeyRegisterFinish))
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(finished.Body.Bytes(), &result))
		require.True(t, result.Success, finished.Body.String())
		var rotation struct {
			AccessToken string `json:"access_token"`
		}
		require.NoError(t, common.Unmarshal(result.Data, &rotation))
		identity, err = service.ParseAccessToken(rotation.AccessToken)
		require.NoError(t, err)
		assert.Equal(t, 7, identity.SubsiteID)
	}
	for _, key := range keys {
		begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, "/api/user/passkey/login/begin", map[string]any{}, service.AuthIdentity{}, "https://"+domain.Domain, inTenant(PasskeyLoginBegin)))
		assert.Equal(t, domain.Domain, begin.Options.PublicKey.RPID)
		body := map[string]any{"flow_token": begin.FlowToken, "credential": passkeyDomainAssertion(t, key, begin.Options.PublicKey.Challenge, domain.Domain, "https://"+domain.Domain, user.Id, true)}
		response := passkeyDomainRequest(t, "/api/user/passkey/login/finish", body, service.AuthIdentity{}, "https://"+domain.Domain, inTenant(PasskeyLoginFinish))
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.True(t, result.Success, response.Body.String())
		var bundle service.AuthBundle
		require.NoError(t, common.Unmarshal(result.Data, &bundle))
		identity, err := service.ParseAccessToken(bundle.AccessToken)
		require.NoError(t, err)
		assert.Equal(t, 7, identity.SubsiteID)
		assert.Equal(t, user.Id, identity.UserID)
	}
	credentials, err := model.GetPasskeysByUserID(user.Id)
	require.NoError(t, err)
	require.Len(t, credentials, 2)
	for _, credential := range credentials {
		require.NotNil(t, credential.RPID)
		assert.Equal(t, domain.Domain, *credential.RPID)
	}
	begin := decodePasskeyDomainBegin(t, passkeyDomainRequest(t, "/api/user/passkey/login/begin", map[string]any{}, service.AuthIdentity{}, "https://"+domain.Domain, inTenant(PasskeyLoginBegin)))
	require.NoError(t, model.DB.Model(&domain).Update("status", model.SubsiteSuspended).Error)
	before, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
	require.NoError(t, err)
	response := passkeyDomainRequest(t, "/api/user/passkey/login/finish", map[string]any{"flow_token": begin.FlowToken, "credential": passkeyDomainAssertion(t, keys[0], begin.Options.PublicKey.Challenge, domain.Domain, "https://"+domain.Domain, user.Id, true)}, service.AuthIdentity{}, "https://"+domain.Domain, inTenant(PasskeyLoginFinish))
	var result securityEnrollmentResponse
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.False(t, result.Success, response.Body.String())
	after, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
	require.NoError(t, err)
	assert.Equal(t, before, after, "a domain removed during the ceremony must not issue a session")
}
func TestSubsiteGenericOAuthCanBindTheSameSubjectInDifferentSites(t *testing.T) {
	mainUser, _ := setupSecurityEnrollmentTest(t)
	previousRegister, previousQuota := common.RegisterEnabled, common.QuotaForNewUser
	common.RegisterEnabled, common.QuotaForNewUser = true, 0
	t.Cleanup(func() { common.RegisterEnabled, common.QuotaForNewUser = previousRegister, previousQuota })
	provider := oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{Id: 42, Slug: "tenant-fixture", Name: "Tenant fixture"})
	require.NoError(t, model.CreateUserOAuthBinding(&model.UserOAuthBinding{UserId: mainUser.Id, ProviderId: 42, ProviderUserId: "shared-generic-subject"}))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/tenant-fixture", nil)
	c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7, Domain: "example.com"}))
	providerUser := &oauth.OAuthUser{ProviderUserID: "shared-generic-subject", Username: "tenant-generic-user"}
	created, _, err := findOrCreateOAuthUser(c, provider, providerUser, &oauth.OAuthToken{}, "", "")
	require.NoError(t, err)
	assert.NotEqual(t, mainUser.Id, created.Id)
	assert.Equal(t, 7, created.SubsiteID)
	existing, _, err := findOrCreateOAuthUser(c, provider, providerUser, &oauth.OAuthToken{}, "", "")
	require.NoError(t, err)
	assert.Equal(t, created.Id, existing.Id)
	for _, test := range []struct{ tenantID, userID int }{{0, mainUser.Id}, {7, created.Id}} {
		resolved, err := model.GetUserByOAuthBindingInSubsite(42, providerUser.ProviderUserID, test.tenantID)
		require.NoError(t, err)
		assert.Equal(t, test.userID, resolved.Id)
	}
}

func TestSubsiteRegistrationDefaultTokenUsesCreatedUserIdentity(t *testing.T) {
	for _, tenantID := range []int{0, 7} {
		t.Run(stringInt(tenantID), func(t *testing.T) {
			setupSecurityEnrollmentTest(t)
			require.NoError(t, model.DB.AutoMigrate(&model.Token{}, &model.TokenSecret{}, &model.TeamToken{}, &model.SubsiteSecurityConfig{}))
			previousRegister, previousPassword, previousVerification := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
			previousToken, previousQuota := constant.GenerateDefaultToken, common.QuotaForNewUser
			common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, false
			constant.GenerateDefaultToken, common.QuotaForNewUser = true, 0
			t.Cleanup(func() {
				common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = previousRegister, previousPassword, previousVerification
				constant.GenerateDefaultToken, common.QuotaForNewUser = previousToken, previousQuota
			})
			response := subsiteAuthRequest(http.MethodPost, "/api/user/register", `{"username":"tenant-default-key","password":"CorrectHorse-2026!","subsite_id":999}`, tenantID, Register)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			var user model.User
			require.NoError(t, model.DB.Where("username = ?", "tenant-default-key").First(&user).Error)
			require.Equal(t, tenantID, user.SubsiteID)
			var token model.Token
			require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&token).Error)
			require.Equal(t, user.SubsiteID, token.SubsiteID)
			require.True(t, strings.HasPrefix(token.Key, "h:"))
			require.Empty(t, token.GetFullKey(), "registration does not disclose a one-time credential")
			raw, err := common.GenerateKey()
			require.NoError(t, err)
			fixtureToken := model.Token{UserId: user.Id, SubsiteID: user.SubsiteID, Key: raw, Name: "tenant-auth-fixture", Status: common.TokenStatusEnabled, UnlimitedQuota: true, ExpiredTime: -1}
			require.NoError(t, fixtureToken.Insert())
			for _, requestTenantID := range []int{0, 7, 8} {
				requestResult := subsiteAuthRequest(http.MethodGet, "/api/usage/token", "", requestTenantID, func(c *gin.Context) {
					c.Request.Header.Set("Authorization", "Bearer sk-"+raw)
					middleware.TokenAuthReadOnly()(c)
					if !c.IsAborted() {
						c.Status(http.StatusNoContent)
						c.Writer.WriteHeaderNow()
					}
				})
				if requestTenantID == tenantID {
					assert.Equal(t, http.StatusNoContent, requestResult.Code, requestResult.Body.String())
				} else {
					assert.Equal(t, http.StatusUnauthorized, requestResult.Code, requestResult.Body.String())
				}
			}
		})
	}
}
