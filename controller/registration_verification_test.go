package controller

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRegistrationVerificationConsumesProofBeforeWriteAndDoesNotRestoreFailedProof(t *testing.T) {
	for _, failWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "committed", true: "storage_failure"}[failWrite], func(t *testing.T) {
			setupSecurityEnrollmentTest(t)
			registerEnabled, passwordRegisterEnabled, emailVerification := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
			defaultToken, newUserQuota := constant.GenerateDefaultToken, common.QuotaForNewUser
			common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, true
			constant.GenerateDefaultToken, common.QuotaForNewUser = false, 0
			t.Cleanup(func() {
				common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = registerEnabled, passwordRegisterEnabled, emailVerification
				constant.GenerateDefaultToken, common.QuotaForNewUser = defaultToken, newUserQuota
				common.DeleteKey("register@example.com", common.EmailVerificationPurpose)
			})
			if failWrite {
				require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("registration_write_failure", func(tx *gorm.DB) {
					if tx.Statement.Table == "users" {
						tx.AddError(errors.New("storage unavailable"))
					}
				}))
			}
			common.RegisterVerificationCodeWithKey("register@example.com", "012345", common.EmailVerificationPurpose)
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(`{"username":"email-register","password":"CorrectHorse-2026!","email":"register@example.com","verification_code":"012345"}`))
			Register(ctx)
			assert.False(t, common.VerifyCodeWithKey("register@example.com", "012345", common.EmailVerificationPurpose))
			if failWrite {
				assert.Contains(t, response.Body.String(), `"success":false`)
				var count int64
				require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", "email-register").Count(&count).Error)
				assert.Zero(t, count)
			} else {
				assert.Contains(t, response.Body.String(), `"success":true`)
			}
		})
	}
}

func TestRegistrationVerificationRejectsNonSixASCIIDigitProofs(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	previousRegister, previousPassword, previousEmail := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, true
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = previousRegister, previousPassword, previousEmail
	})
	for _, test := range []struct {
		name string
		code string
	}{{"hex-code", "8c291a"}, {"short-code", "12345"}, {"long-code", "1234567"}, {"signed-code", "+12345"}, {"wide-code", "１２３４５６"}} {
		t.Run(test.name, func(t *testing.T) {
			email := test.name + "@example.com"
			require.NoError(t, common.RegisterVerificationCodeWithKey(email, test.code, common.EmailVerificationPurpose))
			t.Cleanup(func() { common.DeleteKey(email, common.EmailVerificationPurpose) })
			body, err := common.Marshal(map[string]string{"username": test.name, "password": "CorrectHorse-2026!", "email": email, "verification_code": test.code})
			require.NoError(t, err)
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(string(body)))
			Register(ctx)
			assert.Contains(t, response.Body.String(), `"success":false`)
			var count int64
			require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", test.name).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestRegistrationVerificationDeliveryFailureOnlyRevokesMatchingCode(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	configureEmailDelivery(t, map[string]string{"EmailProvider": "resend", "ResendApiKey": "test-key", "ResendFrom": "sender@example.com"})
	const email = "new-registration@example.com"
	t.Cleanup(func() { common.DeleteKey(email, common.EmailVerificationPurpose) })
	for _, replacement := range []string{"", "654321"} {
		capturedCode := ""
		http.DefaultTransport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
			var payload struct {
				HTML string `json:"html"`
			}
			require.NoError(t, common.DecodeJson(request.Body, &payload))
			match := regexp.MustCompile(`(?s)class="mail-digits"[^>]*>([0-9]{6})</div>`).FindStringSubmatch(payload.HTML)
			require.Len(t, match, 2)
			capturedCode = match[1]
			assert.Contains(t, payload.HTML, "max-width:560px")
			if replacement != "" {
				if replacement == capturedCode {
					replacement = "123456"
				}
				common.RegisterVerificationCodeWithKey(email, replacement, common.EmailVerificationPurpose)
			}
			return &http.Response{StatusCode: 500, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"message":"Resend fixture-token at mail-provider.example.com"}`))}, nil
		})
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+email, nil)
		SendEmailVerification(ctx)
		assert.JSONEq(t, `{"success":true,"message":""}`, response.Body.String())
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
		assert.NotContains(t, response.Body.String(), "Resend")
		assert.NotContains(t, response.Body.String(), "mail-provider.example.com")
		assert.NotContains(t, response.Body.String(), "fixture-token")
		assert.NotEmpty(t, capturedCode)
		assert.False(t, common.VerifyCodeWithKey(email, capturedCode, common.EmailVerificationPurpose))
		if replacement != "" {
			assert.True(t, common.VerifyCodeWithKey(email, replacement, common.EmailVerificationPurpose))
		}
	}
}

func TestRegistrationVerificationDoesNotDiscloseExistingMailbox(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	user.Email = "existing@example.com"
	require.NoError(t, model.DB.Model(user).Update("email", user.Email).Error)
	configureEmailDelivery(t, map[string]string{"EmailProvider": "resend", "ResendApiKey": "test-key", "ResendFrom": "sender@example.com"})
	calls := 0
	capturedCode := ""
	http.DefaultTransport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		calls++
		var payload struct {
			HTML string `json:"html"`
		}
		require.NoError(t, common.DecodeJson(request.Body, &payload))
		match := regexp.MustCompile(`(?s)class="mail-digits"[^>]*>([0-9]{6})</div>`).FindStringSubmatch(payload.HTML)
		require.Len(t, match, 2)
		capturedCode = match[1]
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"local-mail"}`))}, nil
	})
	send := func(email string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+email, nil)
		SendEmailVerification(ctx)
		return response
	}
	existing := send(user.Email)
	assert.Zero(t, calls)
	newMailbox := send("new@example.com")
	assert.Equal(t, 1, calls)
	assert.Equal(t, http.StatusOK, existing.Code)
	assert.Equal(t, existing.Code, newMailbox.Code)
	assert.Equal(t, existing.Body.String(), newMailbox.Body.String())
	assert.True(t, common.ConsumeCodeWithKey("new@example.com", capturedCode, common.EmailVerificationPurpose))
	assert.False(t, common.ConsumeCodeWithKey("new@example.com", capturedCode, common.EmailVerificationPurpose))
	common.DeleteKey("new@example.com", common.EmailVerificationPurpose)
}

func requireRegistrationInvitations(t *testing.T) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.RegistrationInvitation{}))
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = maps.Clone(previousOptions)
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, existed := common.OptionMap[model.RegistrationInvitationRequiredOption]
	common.OptionMap[model.RegistrationInvitationRequiredOption] = "true"
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		defer func() { common.OptionMap = previousOptions }()
		if existed {
			common.OptionMap[model.RegistrationInvitationRequiredOption] = previous
		} else {
			delete(common.OptionMap, model.RegistrationInvitationRequiredOption)
		}
	})
}

func TestRegistrationInvitationIsIndependentAndCheckedBeforeEmailProofConsumption(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	requireRegistrationInvitations(t)
	previousRegister, previousPasswordRegister, previousEmail := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled
	previousToken, previousQuota := constant.GenerateDefaultToken, common.QuotaForNewUser
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = true, true, true
	constant.GenerateDefaultToken, common.QuotaForNewUser = false, 0
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled = previousRegister, previousPasswordRegister, previousEmail
		constant.GenerateDefaultToken, common.QuotaForNewUser = previousToken, previousQuota
		common.DeleteKey("invited@example.com", common.EmailVerificationPurpose)
	})
	generated, err := model.GenerateRegistrationInvitations("registration fixture", 1, 0, user.Id)
	require.NoError(t, err)
	common.RegisterVerificationCodeWithKey("invited@example.com", "012345", common.EmailVerificationPurpose)
	register := func(code string) *httptest.ResponseRecorder {
		body, err := common.Marshal(map[string]string{"username": "invited-user", "password": "ChosenPassword-2026!", "email": "invited@example.com", "verification_code": "012345", "aff_code": "unrelated-referral", "invitation_code": code})
		require.NoError(t, err)
		response := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(response)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(string(body)))
		Register(ctx)
		return response
	}
	assert.Contains(t, register("").Body.String(), `"success":false`)
	assert.True(t, common.VerifyCodeWithKey("invited@example.com", "012345", common.EmailVerificationPurpose))
	assert.Contains(t, register(generated[0].Code).Body.String(), `"success":true`)
	var invitation model.RegistrationInvitation
	require.NoError(t, model.DB.First(&invitation, generated[0].Invitation.Id).Error)
	assert.Equal(t, model.RegistrationInvitationClaimed, invitation.Status)
	var registered model.User
	require.NoError(t, model.DB.Where("username = ?", "invited-user").First(&registered).Error)
	assert.Equal(t, registered.Id, invitation.ClaimedUserId)
}

func TestOAuthRegistrationInvitationAppliesOnlyToNewUsersAndRollsBackInvalidClaims(t *testing.T) {
	for _, generic := range []bool{false, true} {
		t.Run(map[bool]string{false: "builtin", true: "custom"}[generic], func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			requireRegistrationInvitations(t)
			previousRegister, previousQuota := common.RegisterEnabled, common.QuotaForNewUser
			common.RegisterEnabled, common.QuotaForNewUser = true, 0
			t.Cleanup(func() { common.RegisterEnabled, common.QuotaForNewUser = previousRegister, previousQuota })
			var provider oauth.Provider = &oauth.GitHubProvider{}
			if generic {
				provider = oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{Id: 987, Slug: "invitation-fixture", Name: "Fixture"})
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/oauth/fixture", nil)
			input := &oauth.OAuthUser{ProviderUserID: "invitation-new-user", Username: "oauth-invited"}
			_, _, err := findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", "")
			require.ErrorIs(t, err, model.ErrRegistrationInvitationRequired)
			var count int64
			require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", input.Username).Count(&count).Error)
			assert.Zero(t, count, "a rejected claim must roll back account creation")
			generated, err := model.GenerateRegistrationInvitations("oauth fixture", 1, 0, user.Id)
			require.NoError(t, err)
			created, _, err := findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", model.RegistrationInvitationDigest(generated[0].Code))
			require.NoError(t, err)
			assert.Positive(t, created.Id)
			existing, _, err := findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", "")
			require.NoError(t, err, "existing logins never require a new admission code")
			assert.Equal(t, created.Id, existing.Id)
			input.ProviderUserID, input.Username = "another-invited-user", "oauth-replayed-invite"
			_, _, err = findOrCreateOAuthUser(ctx, provider, input, &oauth.OAuthToken{}, "", model.RegistrationInvitationDigest(generated[0].Code))
			require.ErrorIs(t, err, model.ErrRegistrationInvitationInvalid)
			require.NoError(t, model.DB.Model(&model.User{}).Where("username = ?", input.Username).Count(&count).Error)
			assert.Zero(t, count)
		})
	}
}

func TestVerificationCodeConsumptionIsAtomicAndPurposeBound(t *testing.T) {
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedis })
	const email, code = "proof@example.com", "8c291a"
	common.RegisterVerificationCodeWithKey(email, code, common.EmailVerificationPurpose)
	common.RegisterVerificationCodeWithKey(email, code, common.PasswordResetPurpose)
	t.Cleanup(func() {
		common.DeleteKey(email, common.EmailVerificationPurpose)
		common.DeleteKey(email, common.PasswordResetPurpose)
	})
	var winners atomic.Int32
	var requests sync.WaitGroup
	for range 16 {
		requests.Go(func() {
			if common.ConsumeCodeWithKey(email, code, common.EmailVerificationPurpose) {
				winners.Add(1)
			}
		})
	}
	requests.Wait()
	assert.Equal(t, int32(1), winners.Load())
	assert.False(t, common.VerifyCodeWithKey(email, code, common.EmailVerificationPurpose))
	assert.True(t, common.ConsumeCodeWithKey(email, code, common.PasswordResetPurpose))
}
