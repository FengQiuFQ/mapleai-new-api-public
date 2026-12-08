package controller

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupEmailBlacklistTest(t *testing.T) (*model.User, service.AuthIdentity) {
	t.Helper()
	user, identity := setupSecurityEnrollmentTest(t)
	previousRegister, previousPasswordRegister, previousVerification := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
	previousDomain, previousAlias := common.EmailDomainRestrictionEnabled, common.EmailAliasRestrictionEnabled
	previousPasswordLogin := common.PasswordLoginEnabled
	previousWhitelist := common.EmailDomainWhitelist
	previousToken, previousQuota := constant.GenerateDefaultToken, common.QuotaForNewUser
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = maps.Clone(common.OptionMap)
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	delete(common.OptionMap, model.RegistrationInvitationRequiredOption)
	common.OptionMap[model.RegistrationEmailBlacklistOption] = `["a.b@gmail.com","a.b+blocked@outlook.com"]`
	common.OptionMapRWMutex.Unlock()
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, true
	common.EmailDomainRestrictionEnabled, common.EmailAliasRestrictionEnabled = false, false
	common.PasswordLoginEnabled = true
	constant.GenerateDefaultToken, common.QuotaForNewUser = false, 0
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = previousRegister, previousPasswordRegister, previousVerification
		common.EmailDomainRestrictionEnabled, common.EmailAliasRestrictionEnabled = previousDomain, previousAlias
		common.PasswordLoginEnabled = previousPasswordLogin
		common.EmailDomainWhitelist = previousWhitelist
		constant.GenerateDefaultToken, common.QuotaForNewUser = previousToken, previousQuota
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	return user, identity
}

func TestEmailBlacklistRegistrationAndMailDeliveryShareThePolicy(t *testing.T) {
	setupEmailBlacklistTest(t)
	for index, test := range []struct {
		email   string
		allowed bool
	}{{"ab+new@googlemail.com", false}, {"a.b+blocked@outlook.com", false}, {"a.b+other@outlook.com", true}} {
		t.Run(test.email, func(t *testing.T) {
			username := fmt.Sprintf("blacklist-reg-%d", index)
			const code = "8c291a"
			common.RegisterVerificationCodeWithKey(test.email, code, common.EmailVerificationPurpose)
			t.Cleanup(func() { common.DeleteKey(test.email, common.EmailVerificationPurpose) })
			body, err := common.Marshal(map[string]string{"username": username, "password": "CorrectHorse-2026!", "email": test.email, "verification_code": code})
			require.NoError(t, err)
			response := securityEnrollmentRequest(http.MethodPost, "/api/user/register", string(body), "", service.AuthIdentity{}, Register)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.Equal(t, test.allowed, result.Success, response.Body.String())
			var count int64
			require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", username).Count(&count).Error)
			if test.allowed {
				assert.EqualValues(t, 1, count)
				assert.False(t, common.VerifyCodeWithKey(test.email, code, common.EmailVerificationPurpose))
			} else {
				assert.Zero(t, count)
				assert.True(t, common.VerifyCodeWithKey(test.email, code, common.EmailVerificationPurpose), "policy rejection precedes consuming the registration proof")
				response = securityEnrollmentRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(test.email), "", "", service.AuthIdentity{}, SendEmailVerification)
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				assert.False(t, result.Success, response.Body.String())
			}
		})
	}
}

func TestEmailBlacklistAppliesToNewBuiltinAndCustomOAuthAccounts(t *testing.T) {
	for _, generic := range []bool{false, true} {
		t.Run(fmt.Sprint(generic), func(t *testing.T) {
			user, _ := setupEmailBlacklistTest(t)
			var provider oauth.Provider = &oauth.GitHubProvider{}
			if generic {
				provider = oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{Id: 987, Slug: "blacklist-fixture", Name: "Fixture"})
				require.NoError(t, model.CreateUserOAuthBinding(&model.UserOAuthBinding{UserId: user.Id, ProviderId: 987, ProviderUserId: "existing"}))
			} else {
				require.NoError(t, model.DB.Model(user).Update("github_id", "existing").Error)
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/oauth/fixture", nil)
			input := &oauth.OAuthUser{ProviderUserID: "new-blocked", Username: "blacklist-oauth-new", Email: "ab+oauth@googlemail.com"}
			_, _, err := findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", "")
			require.ErrorIs(t, err, service.ErrAccountEmailRestricted)
			var count int64
			require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", input.Username).Count(&count).Error)
			assert.Zero(t, count)
			input.ProviderUserID = "existing"
			existing, _, err := findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", "")
			require.NoError(t, err, "a registration blacklist does not disable existing OAuth sign-in")
			assert.Equal(t, user.Id, existing.Id)
			common.EmailDomainRestrictionEnabled, common.EmailDomainWhitelist = true, []string{"example.com"}
			input.ProviderUserID, input.Email = "new-domain-blocked", "new@outlook.com"
			_, _, err = findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", "")
			require.ErrorIs(t, err, service.ErrAccountEmailRestricted, "new OAuth accounts use the same domain policy as email registration")
		})
	}
}

func emailBlacklistAdminRequest(t *testing.T, identity service.AuthIdentity, method, body, proof string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	return securityEnrollmentRequest(method, "/api/registration-email-blacklist", body, proof, identity, func(c *gin.Context) {
		c.Set("role", common.RoleRootUser)
		handler(c)
	})
}

func TestEmailBlacklistManagementRequiresBoundProofAndCanClearTheList(t *testing.T) {
	user, identity := setupEmailBlacklistTest(t)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	response := emailBlacklistAdminRequest(t, identity, http.MethodPut, `{"emails":[]}`, "", UpdateRegistrationEmailBlacklist)
	assert.Equal(t, http.StatusForbidden, response.Code)
	context, err := common.Marshal(map[string]any{"action": "policy", "emails": []string{}})
	require.NoError(t, err)
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeEmailBlacklistManage, Context: context}, "password")
	response = emailBlacklistAdminRequest(t, identity, http.MethodPut, `{"emails":["different@example.com"]}`, proof, UpdateRegistrationEmailBlacklist)
	assert.Equal(t, http.StatusForbidden, response.Code)
	proof = issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeEmailBlacklistManage, Context: context}, "password")
	response = emailBlacklistAdminRequest(t, identity, http.MethodPut, `{"emails":[]}`, proof, UpdateRegistrationEmailBlacklist)
	assert.Contains(t, response.Body.String(), `"success":true`)
	blocked, err := model.IsRegistrationEmailBlacklisted("ab@gmail.com")
	require.NoError(t, err)
	assert.False(t, blocked)
	response = emailBlacklistAdminRequest(t, identity, http.MethodPut, `{"emails":[]}`, proof, UpdateRegistrationEmailBlacklist)
	assert.Equal(t, http.StatusForbidden, response.Code, "policy authorization is single-use")
}

func TestEmailBlacklistManagementIsLimitedToMainSiteAdministrators(t *testing.T) {
	_, identity := setupEmailBlacklistTest(t)
	for _, endpoint := range []struct {
		method, body string
		handler      gin.HandlerFunc
	}{
		{http.MethodGet, "", GetRegistrationEmailBlacklist},
		{http.MethodPut, `{"emails":[]}`, UpdateRegistrationEmailBlacklist},
		{http.MethodPost, `{"emails":[]}`, FindBlacklistedEmailUsers},
		{http.MethodPost, `{"user_ids":[1]}`, BatchDisableBlacklistedEmailUsers},
	} {
		for _, tenant := range []bool{false, true} {
			t.Run(endpoint.method+fmt.Sprint(tenant), func(t *testing.T) {
				response := securityEnrollmentRequest(endpoint.method, "/api/registration-email-blacklist", endpoint.body, "", identity, func(c *gin.Context) {
					c.Set("role", common.RoleCommonUser)
					if tenant {
						c.Set("role", common.RoleRootUser)
						c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 3, Domain: "tenant.example.com"}))
					}
					endpoint.handler(c)
				})
				assert.Equal(t, http.StatusForbidden, response.Code)
				assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			})
		}
	}
	response := securityEnrollmentRequest(http.MethodPut, "/api/registration-email-blacklist", `{"emails":[]}`, "", identity, func(c *gin.Context) {
		c.Set("role", common.RoleAdminUser)
		UpdateRegistrationEmailBlacklist(c)
	})
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.Contains(t, response.Body.String(), "Super administrator permission required")
	response = securityEnrollmentRequest(http.MethodGet, "/api/option", "", "", identity, GetOptions)
	assert.NotContains(t, response.Body.String(), model.RegistrationEmailBlacklistOption, "address lists are exposed only by the dedicated protected endpoint")
}

func TestEmailBlacklistBatchDisableRevokesSessionsAndSkipsAdministrators(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		t.Run(fmt.Sprint(failWrite), func(t *testing.T) {
			administrator, identity := setupEmailBlacklistTest(t)
			require.NoError(t, model.DB.Model(administrator).Update("role", common.RoleRootUser).Error)
			target := model.User{Username: "batch-disable-target", AffCode: "batch-disable", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
			require.NoError(t, model.DB.Create(&target).Error)
			session := model.UserSession{SID: "batch-disable-session", UserID: target.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, ExpiresAt: time.Now().Add(time.Hour).Unix()}
			require.NoError(t, model.DB.Create(&session).Error)
			pat := model.UserAccessToken{UserId: target.Id, TokenHash: strings.Repeat("b", 64), Name: "fixture"}
			require.NoError(t, model.DB.Create(&pat).Error)
			if failWrite {
				require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register("email_blacklist_session_failure", func(tx *gorm.DB) {
					if tx.Statement.Table == "user_sessions" {
						tx.AddError(errors.New("session storage failed"))
					}
				}))
			}
			body, err := common.Marshal(map[string]any{"user_ids": []int{target.Id, administrator.Id, target.Id}})
			require.NoError(t, err)
			response := emailBlacklistAdminRequest(t, identity, http.MethodPost, string(body), "", BatchDisableBlacklistedEmailUsers)
			assert.Equal(t, http.StatusForbidden, response.Code)
			wrongContext, err := common.Marshal(map[string]any{"action": "disable", "user_ids": []int{target.Id}})
			require.NoError(t, err)
			wrongProof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeEmailBlacklistManage, Context: wrongContext}, "password")
			response = emailBlacklistAdminRequest(t, identity, http.MethodPost, string(body), wrongProof, BatchDisableBlacklistedEmailUsers)
			assert.Equal(t, http.StatusForbidden, response.Code, "the proof must cover the exact selected ID set")
			context, err := common.Marshal(map[string]any{"action": "disable", "user_ids": []int{target.Id, administrator.Id}})
			require.NoError(t, err)
			proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeEmailBlacklistManage, Context: context}, "password")
			response = emailBlacklistAdminRequest(t, identity, http.MethodPost, string(body), proof, BatchDisableBlacklistedEmailUsers)
			require.NoError(t, model.DB.First(&target, target.Id).Error)
			require.NoError(t, model.DB.Where("sid = ?", session.SID).First(&session).Error)
			require.NoError(t, model.DB.First(administrator, administrator.Id).Error)
			assert.Equal(t, common.UserStatusEnabled, administrator.Status)
			if failWrite {
				assert.Equal(t, http.StatusInternalServerError, response.Code)
				assert.Equal(t, common.UserStatusEnabled, target.Status)
				assert.EqualValues(t, 1, target.AuthVersion)
				assert.Equal(t, model.UserSessionStatusActive, session.Status)
				require.NoError(t, model.DB.First(&pat, pat.Id).Error)
			} else {
				assert.Contains(t, response.Body.String(), `"affected":1`)
				assert.Equal(t, common.UserStatusDisabled, target.Status)
				assert.EqualValues(t, 2, target.AuthVersion)
				assert.Equal(t, model.UserSessionStatusRevoked, session.Status)
				assert.ErrorIs(t, model.DB.First(&pat, pat.Id).Error, gorm.ErrRecordNotFound)
				require.NoError(t, model.DB.Model(&target).Update("status", common.UserStatusEnabled).Error)
				_, _, err := service.ValidateLoginSession(service.AuthIdentity{UserID: target.Id, SessionID: session.SID, SessionVersion: 1, UserAuthVersion: 1})
				assert.Error(t, err, "re-enabling a user must not restore the revoked session")
			}
		})
	}
}
