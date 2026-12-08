package service

import (
	"context"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSubsiteSecurityFixture(t *testing.T) (*model.User, *model.Subsite) {
	t.Helper()
	owner := setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	site := &model.Subsite{OwnerUserID: owner.Id, Status: model.SubsiteActive, SiteName: "Tenant Alpha", Revision: 1}
	require.NoError(t, model.DB.Create(site).Error)
	previousSecret := common.CryptoSecret
	common.CryptoSecret = "subsite-security-fixture-crypto-key"
	t.Cleanup(func() { common.CryptoSecret = previousSecret })
	return owner, site
}

func TestSubsiteSecuritySecretsAreWriteOnlyTenantBoundAndRevisionChecked(t *testing.T) {
	owner, site := setupSubsiteSecurityFixture(t)
	ctx := context.Background()
	secret := "fixture-private-smtp-password"
	config := SubsiteSMTPConfig{Mode: SubsiteSecurityCustom, Provider: "smtp", Host: "smtp.example.com", Port: 587,
		Username: "fixture-user", FromEmail: "mail@tenant.example.com", FromName: "Tenant Alpha", StartTLS: true, EmailVerificationEnabled: true, Password: &secret}
	saved, err := UpdateSubsiteSecurity(ctx, site.ID, owner.Id, SubsiteSecurityUpdate{SMTP: &config})
	require.NoError(t, err)
	assert.EqualValues(t, 1, saved.Revision)
	assert.True(t, saved.SMTP.PasswordConfigured)
	assert.Nil(t, saved.SMTP.Password)
	public, err := common.Marshal(saved)
	require.NoError(t, err)
	assert.NotContains(t, string(public), secret)
	row, err := model.GetSubsiteSecurity(ctx, site.ID)
	require.NoError(t, err)
	assert.NotContains(t, row.PublicJSON, secret)
	assert.NotContains(t, row.SecretBox, secret)
	assert.NotEmpty(t, row.SecretBox)
	_, err = UpdateSubsiteSecurity(ctx, site.ID, owner.Id, SubsiteSecurityUpdate{Revision: 0, SMTP: &config})
	require.ErrorIs(t, err, model.ErrSubsiteConflict)
	_, storedSecrets, err := loadSubsiteSecurity(ctx, site.ID)
	require.NoError(t, err)
	assert.Equal(t, secret, storedSecrets.SMTP)

	// Copying an encrypted row to a different tenant never reuses its secret.
	require.NoError(t, model.DB.Create(&model.SubsiteSecurityConfig{SubsiteID: site.ID + 100, Revision: 1, PublicJSON: row.PublicJSON, SecretBox: row.SecretBox}).Error)
	_, _, err = loadSubsiteSecurity(ctx, site.ID+100)
	require.ErrorIs(t, err, ErrSubsiteSecurityInvalid)
}

func TestSubsiteSMTPDestinationChangesRequireExplicitReplacementSecret(t *testing.T) {
	for _, field := range []string{"provider", "host", "port", "username"} {
		t.Run(field, func(t *testing.T) {
			owner, site := setupSubsiteSecurityFixture(t)
			ctx := context.Background()
			secret := "original-private-smtp-secret"
			config := SubsiteSMTPConfig{Mode: SubsiteSecurityCustom, Provider: "smtp", Host: "smtp.example.com", Port: 587,
				Username: "fixture-user", FromEmail: "mail@tenant.example.com", FromName: "Tenant Alpha", StartTLS: true, EmailVerificationEnabled: true, Password: &secret}
			saved, err := UpdateSubsiteSecurity(ctx, site.ID, owner.Id, SubsiteSecurityUpdate{SMTP: &config})
			require.NoError(t, err)
			changed := saved.SMTP
			switch field {
			case "provider":
				changed.Provider = "resend"
			case "host":
				changed.Host = "other.example.com"
			case "port":
				changed.Port, changed.SSL, changed.StartTLS = 465, true, false
			case "username":
				changed.Username = "other-user"
			}
			_, err = UpdateSubsiteSecurity(ctx, site.ID, owner.Id, SubsiteSecurityUpdate{Revision: saved.Revision, SMTP: &changed})
			require.Error(t, err)
			current, secrets, err := loadSubsiteSecurity(ctx, site.ID)
			require.NoError(t, err)
			assert.Equal(t, saved.Revision, current.Revision)
			assert.Equal(t, secret, secrets.SMTP)
			replacement := "replacement-private-secret"
			changed.Password = &replacement
			next, err := UpdateSubsiteSecurity(ctx, site.ID, owner.Id, SubsiteSecurityUpdate{Revision: saved.Revision, SMTP: &changed})
			require.NoError(t, err)
			assert.Equal(t, saved.Revision+1, next.Revision)
			_, secrets, err = loadSubsiteSecurity(ctx, site.ID)
			require.NoError(t, err)
			assert.Equal(t, replacement, secrets.SMTP)
		})
	}
}

func TestSubsiteSMTPDisableKeepsRegistrationEmailProofRequired(t *testing.T) {
	owner, site := setupSubsiteSecurityFixture(t)
	previousVerification := common.EmailVerificationEnabled
	common.EmailVerificationEnabled = true
	t.Cleanup(func() { common.EmailVerificationEnabled = previousVerification })
	tenantCtx := WithSubsiteTenant(context.Background(), &SubsiteTenant{ID: site.ID, Domain: "tenant.example.com"})
	for _, disabled := range []bool{false, true} {
		settings := defaultSubsiteSecurity()
		settings.SMTP.Mode = SubsiteSecurityDisabled
		settings.SMTP.EmailVerificationEnabled = true
		settings.AdminDisabledSMTP = disabled
		public, err := common.Marshal(settings)
		require.NoError(t, err)
		row, err := model.GetSubsiteSecurity(context.Background(), site.ID)
		require.NoError(t, err)
		_, err = model.SaveSubsiteSecurity(context.Background(), site.ID, owner.Id, row.Revision, string(public), "", false, "fixture")
		require.NoError(t, err)
		enabled, err := AccountEmailVerificationEnabled(tenantCtx)
		require.NoError(t, err)
		assert.True(t, enabled, "transport availability must not turn email proof off")
		common.EmailVerificationEnabled = false
		enabled, err = AccountEmailVerificationEnabled(tenantCtx)
		require.NoError(t, err)
		assert.True(t, enabled, "a tenant proof requirement remains active when platform proof is off")
		err = SendAccountEmail(tenantCtx, "fixture", "recipient@example.com", "fixture body")
		require.Error(t, err, "disabled SMTP must not fall back to platform delivery")
	}
}

func TestSubsiteSecurityDefaultsDisableCaptchaAndOAuthUntilExplicitInheritance(t *testing.T) {
	owner, site := setupSubsiteSecurityFixture(t)
	const slug = "subsite-default-fixture"
	oauth.Register(slug, oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{Id: 79, Slug: slug, Name: "Fixture", Enabled: true}))
	t.Cleanup(func() { oauth.Unregister(slug) })
	ctx := WithSubsiteTenant(context.Background(), &SubsiteTenant{ID: site.ID, Domain: "tenant.example.com"})
	settings, err := GetSubsiteSecurity(ctx, site.ID)
	require.NoError(t, err)
	assert.Equal(t, SubsiteSecurityDisabled, settings.Captcha.Mode)
	assert.Equal(t, SubsiteSecurityDisabled, settings.OAuth[slug].Mode)
	runtime, err := ResolveSubsiteOAuthProvider(ctx, slug)
	require.NoError(t, err)
	assert.False(t, runtime.Enabled)
	assert.False(t, runtime.Inherited)
	_, err = UpdateSubsiteSecurity(ctx, site.ID, owner.Id, SubsiteSecurityUpdate{OAuth: map[string]SubsiteOAuthConfig{slug: {Mode: SubsiteSecurityInherit}}})
	require.NoError(t, err)
	runtime, err = ResolveSubsiteOAuthProvider(ctx, slug)
	require.NoError(t, err)
	assert.True(t, runtime.Enabled)
	assert.True(t, runtime.Inherited)
}

func TestSubsiteOAuthDestinationChangesRequireExplicitReplacementSecret(t *testing.T) {
	for _, field := range []string{"client_id", "authorization_endpoint", "token_endpoint", "user_info_endpoint"} {
		t.Run(field, func(t *testing.T) {
			owner, site := setupSubsiteSecurityFixture(t)
			const slug = "subsite-security-fixture"
			oauth.Register(slug, oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{Id: 71, Slug: slug, Name: "Fixture"}))
			t.Cleanup(func() { oauth.Unregister(slug) })
			secret := "original-private-oauth-secret"
			config := SubsiteOAuthConfig{Mode: SubsiteSecurityCustom, ClientID: "original-client", ClientSecret: &secret,
				AuthorizationEndpoint: "https://provider.example.com/authorize", TokenEndpoint: "https://provider.example.com/token",
				UserInfoEndpoint: "https://provider.example.com/user", Scopes: "openid", UserIDField: "sub", UsernameField: "name", EmailField: "email"}
			saved, err := UpdateSubsiteSecurity(context.Background(), site.ID, owner.Id, SubsiteSecurityUpdate{OAuth: map[string]SubsiteOAuthConfig{slug: config}})
			require.NoError(t, err)
			changed := saved.OAuth[slug]
			switch field {
			case "client_id":
				changed.ClientID = "other-client"
			case "authorization_endpoint":
				changed.AuthorizationEndpoint = "https://other.example.com/authorize"
			case "token_endpoint":
				changed.TokenEndpoint = "https://other.example.com/token"
			case "user_info_endpoint":
				changed.UserInfoEndpoint = "https://other.example.com/user"
			}
			_, err = UpdateSubsiteSecurity(context.Background(), site.ID, owner.Id, SubsiteSecurityUpdate{Revision: saved.Revision, OAuth: map[string]SubsiteOAuthConfig{slug: changed}})
			require.Error(t, err)
			current, secrets, err := loadSubsiteSecurity(context.Background(), site.ID)
			require.NoError(t, err)
			assert.Equal(t, saved.Revision, current.Revision)
			assert.Equal(t, secret, secrets.OAuth[slug])
			replacement := "replacement-private-oauth-secret"
			changed.ClientSecret = &replacement
			next, err := UpdateSubsiteSecurity(context.Background(), site.ID, owner.Id, SubsiteSecurityUpdate{Revision: saved.Revision, OAuth: map[string]SubsiteOAuthConfig{slug: changed}})
			require.NoError(t, err)
			assert.Nil(t, next.OAuth[slug].ClientSecret)
			public, err := common.Marshal(next)
			require.NoError(t, err)
			assert.False(t, strings.Contains(string(public), replacement))
		})
	}
}

func TestSubsiteExternalCaptchaCredentialsStayTenantBoundAndOverridePlatformSelection(t *testing.T) {
	for _, provider := range []string{"tencent", "aliyun"} {
		t.Run(provider, func(t *testing.T) {
			owner, site := setupSubsiteSecurityFixture(t)
			previousTurnstile, previousSiteKey, previousSecret := common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey
			common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey = true, "platform-sitekey", "platform-secret"
			t.Cleanup(func() {
				common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey = previousTurnstile, previousSiteKey, previousSecret
			})
			tenantCtx := WithSubsiteTenant(context.Background(), &SubsiteTenant{ID: site.ID, Domain: "tenant.example.com"})
			inherited, err := ResolveHumanVerification(tenantCtx)
			require.NoError(t, err)
			assert.False(t, inherited.TurnstileEnabled, "new tenants default to captcha disabled")
			assert.Nil(t, inherited.ExternalCaptcha)
			secret := "tenant-private-captcha-credential"
			config := SubsiteCaptchaConfig{Mode: SubsiteSecurityCustom, Provider: provider, Region: "cn", AppID: "123456789", SceneID: "fixture-scene", Prefix: "fixture-prefix", ExternalSecrets: map[string]*string{}}
			keys := []string{"tencent_app_secret_key", "tencent_cloud_secret_id", "tencent_cloud_secret_key"}
			if provider == "aliyun" {
				keys = []string{"aliyun_access_key_id", "aliyun_access_key_secret"}
			}
			for _, key := range keys {
				config.ExternalSecrets[key] = &secret
			}
			saved, err := UpdateSubsiteSecurity(context.Background(), site.ID, owner.Id, SubsiteSecurityUpdate{Captcha: &config})
			require.NoError(t, err)
			assert.Nil(t, saved.Captcha.ExternalSecrets)
			for _, key := range keys {
				assert.True(t, saved.Captcha.ExternalSecretConfigured[key])
			}
			public, err := common.Marshal(saved)
			require.NoError(t, err)
			assert.NotContains(t, string(public), secret)
			resolved, err := ResolveHumanVerification(tenantCtx)
			require.NoError(t, err)
			assert.False(t, resolved.TurnstileEnabled)
			assert.False(t, resolved.CapEnabled)
			require.NotNil(t, resolved.ExternalCaptcha)
			assert.Equal(t, provider, resolved.ExternalCaptcha.Provider)
			if provider == "tencent" {
				assert.Equal(t, secret, resolved.ExternalCaptcha.Tencent.AppSecretKey)
			} else {
				assert.Equal(t, secret, resolved.ExternalCaptcha.Aliyun.AccessKeySecret)
			}
			config = saved.Captcha
			config.ExternalSecrets = map[string]*string{"unexpected_secret": &secret}
			_, err = UpdateSubsiteSecurity(context.Background(), site.ID, owner.Id, SubsiteSecurityUpdate{Revision: saved.Revision, Captcha: &config})
			require.ErrorIs(t, err, ErrSubsiteSecurityInvalid)
		})
	}
}
