package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	SubsiteSecurityInherit  = "inherit_platform"
	SubsiteSecurityDisabled = "disabled"
	SubsiteSecurityCustom   = "custom"
)

var ErrSubsiteSecurityInvalid = errors.New("Invalid subsite security settings")

type SubsiteCaptchaConfig struct {
	Mode                     string             `json:"mode"`
	Provider                 string             `json:"provider"`
	SiteKey                  string             `json:"site_key"`
	SecretKey                *string            `json:"secret_key,omitempty"`
	SecretConfigured         bool               `json:"secret_configured"`
	AppID                    string             `json:"app_id"`
	SceneID                  string             `json:"scene_id"`
	Prefix                   string             `json:"prefix"`
	Region                   string             `json:"region"`
	ExternalSecrets          map[string]*string `json:"external_secrets,omitempty"`
	ExternalSecretConfigured map[string]bool    `json:"external_secret_configured,omitempty"`
}

type SubsiteSMTPConfig struct {
	Mode                     string  `json:"mode"`
	Provider                 string  `json:"provider"`
	Host                     string  `json:"host"`
	Port                     int     `json:"port"`
	Username                 string  `json:"username"`
	FromEmail                string  `json:"from_email"`
	FromName                 string  `json:"from_name"`
	StartTLS                 bool    `json:"start_tls"`
	SSL                      bool    `json:"ssl"`
	EmailVerificationEnabled bool    `json:"email_verification_enabled"`
	Password                 *string `json:"password,omitempty"`
	PasswordConfigured       bool    `json:"password_configured"`
}

type SubsiteOAuthConfig struct {
	Mode                   string  `json:"mode"`
	ClientID               string  `json:"client_id"`
	ClientSecret           *string `json:"client_secret,omitempty"`
	ClientSecretConfigured bool    `json:"client_secret_configured"`
	AuthorizationEndpoint  string  `json:"authorization_endpoint"`
	TokenEndpoint          string  `json:"token_endpoint"`
	UserInfoEndpoint       string  `json:"user_info_endpoint"`
	Scopes                 string  `json:"scopes"`
	UserIDField            string  `json:"user_id_field"`
	UsernameField          string  `json:"username_field"`
	EmailField             string  `json:"email_field"`
	AuthStyle              int     `json:"auth_style"`
}

type SubsiteSecurity struct {
	Revision             int64                         `json:"revision"`
	Captcha              SubsiteCaptchaConfig          `json:"captcha"`
	SMTP                 SubsiteSMTPConfig             `json:"smtp"`
	OAuth                map[string]SubsiteOAuthConfig `json:"oauth"`
	AdminDisabledCaptcha bool                          `json:"admin_disabled_captcha"`
	AdminDisabledOAuth   bool                          `json:"admin_disabled_oauth"`
	AdminDisabledSMTP    bool                          `json:"admin_disabled_smtp"`
}

type SubsiteSecurityUpdate struct {
	Revision int64                         `json:"revision"`
	Captcha  *SubsiteCaptchaConfig         `json:"captcha,omitempty"`
	SMTP     *SubsiteSMTPConfig            `json:"smtp,omitempty"`
	OAuth    map[string]SubsiteOAuthConfig `json:"oauth,omitempty"`
}

type subsiteSecuritySecrets struct {
	Captcha         string            `json:"captcha"`
	SMTP            string            `json:"smtp"`
	OAuth           map[string]string `json:"oauth"`
	ExternalCaptcha map[string]string `json:"external_captcha,omitempty"`
}

func defaultSubsiteSecurity() *SubsiteSecurity {
	return &SubsiteSecurity{Captcha: SubsiteCaptchaConfig{Mode: SubsiteSecurityDisabled}, SMTP: SubsiteSMTPConfig{Mode: SubsiteSecurityInherit}, OAuth: map[string]SubsiteOAuthConfig{}}
}

func subsiteSecretCipher() (cipher.AEAD, error) {
	if common.CryptoSecret == "" {
		return nil, ErrSubsiteSecurityInvalid
	}
	key := sha256.Sum256([]byte("subsite-security-v1:" + common.CryptoSecret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func sealSubsiteSecrets(siteID int, secrets subsiteSecuritySecrets) (string, error) {
	aead, err := subsiteSecretCipher()
	if err != nil {
		return "", err
	}
	plain, err := common.Marshal(secrets)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, plain, []byte("subsite-security:"+strconv.Itoa(siteID)))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func loadSubsiteSecurity(ctx context.Context, siteID int) (*SubsiteSecurity, *subsiteSecuritySecrets, error) {
	row, err := model.GetSubsiteSecurity(ctx, siteID)
	if err != nil {
		return nil, nil, err
	}
	settings := defaultSubsiteSecurity()
	if row.PublicJSON != "" {
		if err := common.UnmarshalJsonStr(row.PublicJSON, settings); err != nil {
			return nil, nil, ErrSubsiteSecurityInvalid
		}
	}
	settings.Revision = row.Revision
	secrets := &subsiteSecuritySecrets{OAuth: map[string]string{}}
	if row.SecretBox != "" {
		aead, err := subsiteSecretCipher()
		if err != nil {
			return nil, nil, err
		}
		sealed, err := base64.RawURLEncoding.DecodeString(row.SecretBox)
		if err != nil || len(sealed) < aead.NonceSize() {
			return nil, nil, ErrSubsiteSecurityInvalid
		}
		plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte("subsite-security:"+strconv.Itoa(siteID)))
		if err != nil || common.Unmarshal(plain, secrets) != nil {
			return nil, nil, ErrSubsiteSecurityInvalid
		}
	}
	if settings.OAuth == nil {
		settings.OAuth = map[string]SubsiteOAuthConfig{}
	}
	if secrets.OAuth == nil {
		secrets.OAuth = map[string]string{}
	}
	if secrets.ExternalCaptcha == nil {
		secrets.ExternalCaptcha = map[string]string{}
	}
	settings.Captcha.SecretKey, settings.SMTP.Password = nil, nil
	settings.Captcha.ExternalSecrets = nil
	settings.Captcha.ExternalSecretConfigured = map[string]bool{}
	for key, value := range secrets.ExternalCaptcha {
		settings.Captcha.ExternalSecretConfigured[key] = value != ""
	}
	settings.Captcha.SecretConfigured, settings.SMTP.PasswordConfigured = secrets.Captcha != "", secrets.SMTP != ""
	for provider, config := range settings.OAuth {
		config.ClientSecret = nil
		config.ClientSecretConfigured = secrets.OAuth[provider] != ""
		settings.OAuth[provider] = config
	}
	return settings, secrets, nil
}

func GetSubsiteSecurity(ctx context.Context, siteID int) (*SubsiteSecurity, error) {
	settings, _, err := loadSubsiteSecurity(ctx, siteID)
	if err == nil {
		for slug, provider := range oauth.GetAllProviders() {
			if _, exists := settings.OAuth[slug]; !exists {
				config := platformOAuthConfig(slug, provider)
				config.Mode = SubsiteSecurityDisabled
				settings.OAuth[slug] = config
			}
		}
	}
	return settings, err
}

func validSecurityMode(mode string) bool {
	return mode == SubsiteSecurityInherit || mode == SubsiteSecurityDisabled || mode == SubsiteSecurityCustom
}

func validateSubsiteOAuthEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" && !strings.ContainsFunc(raw, unicode.IsControl)
}

func UpdateSubsiteSecurity(ctx context.Context, siteID, actorID int, input SubsiteSecurityUpdate) (*SubsiteSecurity, error) {
	settings, secrets, err := loadSubsiteSecurity(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if input.Revision != settings.Revision {
		return nil, model.ErrSubsiteConflict
	}
	if input.Captcha != nil {
		if settings.AdminDisabledCaptcha {
			return nil, model.ErrSubsiteForbidden
		}
		config := *input.Captcha
		if !validSecurityMode(config.Mode) {
			return nil, ErrSubsiteSecurityInvalid
		}
		if config.SecretKey != nil {
			secrets.Captcha = *config.SecretKey
		}
		for key, value := range config.ExternalSecrets {
			if !validExternalCaptchaSecret(key) || value == nil || len(*value) > 4096 || strings.ContainsAny(*value, "\r\n\x00") {
				return nil, ErrSubsiteSecurityInvalid
			}
			secrets.ExternalCaptcha[key] = *value
		}
		if config.Mode == SubsiteSecurityCustom {
			switch config.Provider {
			case "turnstile":
				if strings.TrimSpace(config.SiteKey) == "" || secrets.Captcha == "" {
					return nil, ErrSubsiteSecurityInvalid
				}
			case "cap":
			case "tencent", "aliyun":
				external := subsiteExternalCaptcha(config, secrets)
				if external.Provider == "tencent" && !system_setting.TencentCaptchaConfigured(external.Tencent) || external.Provider == "aliyun" && !system_setting.AliyunCaptchaConfigured(external.Aliyun) {
					return nil, ErrSubsiteSecurityInvalid
				}
			default:
				return nil, ErrSubsiteSecurityInvalid
			}
		}
		config.SecretKey = nil
		config.ExternalSecrets = nil
		settings.Captcha = config
	}
	if input.SMTP != nil {
		if settings.AdminDisabledSMTP {
			return nil, model.ErrSubsiteForbidden
		}
		config := *input.SMTP
		if !validSecurityMode(config.Mode) {
			return nil, ErrSubsiteSecurityInvalid
		}
		if config.Mode == SubsiteSecurityCustom && secrets.SMTP != "" && (config.Provider != settings.SMTP.Provider || config.Host != settings.SMTP.Host || config.Port != settings.SMTP.Port || config.Username != settings.SMTP.Username) && (config.Password == nil || *config.Password == "") {
			return nil, common.NewMessage("A new secret is required when the email destination changes")
		}
		if config.Password != nil {
			secrets.SMTP = *config.Password
		}
		if strings.ContainsFunc(config.Host+config.Username+config.FromEmail+config.FromName, unicode.IsControl) {
			return nil, ErrSubsiteSecurityInvalid
		}
		if config.Mode == SubsiteSecurityCustom {
			address, err := mail.ParseAddress(config.FromEmail)
			if err != nil || address.Address != config.FromEmail || secrets.SMTP == "" {
				return nil, ErrSubsiteSecurityInvalid
			}
			if config.Provider == "smtp" {
				if config.Host == "" || strings.ContainsAny(config.Host, "/:@?#\\") || config.Port != 465 && config.Port != 587 || !config.SSL && !config.StartTLS || config.SSL && config.StartTLS {
					return nil, ErrSubsiteSecurityInvalid
				}
			} else if config.Provider != "resend" {
				return nil, ErrSubsiteSecurityInvalid
			}
		}
		config.Password = nil
		settings.SMTP = config
	}
	if input.OAuth != nil {
		if settings.AdminDisabledOAuth {
			return nil, model.ErrSubsiteForbidden
		}
		for provider, config := range input.OAuth {
			if oauth.GetProvider(provider) == nil || !validSecurityMode(config.Mode) {
				return nil, ErrSubsiteSecurityInvalid
			}
			old := settings.OAuth[provider]
			if config.Mode == SubsiteSecurityCustom && secrets.OAuth[provider] != "" && (config.ClientID != old.ClientID || config.AuthorizationEndpoint != old.AuthorizationEndpoint || config.TokenEndpoint != old.TokenEndpoint || config.UserInfoEndpoint != old.UserInfoEndpoint) && (config.ClientSecret == nil || *config.ClientSecret == "") {
				return nil, common.NewMessage("A new secret is required when the OAuth destination changes")
			}
			if config.ClientSecret != nil {
				secrets.OAuth[provider] = *config.ClientSecret
			}
			if config.Mode == SubsiteSecurityCustom {
				if provider == "telegram" {
					return nil, ErrSubsiteSecurityInvalid
				}
				if provider == "github" || provider == "discord" || provider == "linuxdo" {
					platform := platformOAuthConfig(provider, oauth.GetProvider(provider))
					if config.AuthorizationEndpoint != platform.AuthorizationEndpoint || config.TokenEndpoint != platform.TokenEndpoint || config.UserInfoEndpoint != platform.UserInfoEndpoint {
						return nil, ErrSubsiteSecurityInvalid
					}
				}
				if strings.TrimSpace(config.ClientID) == "" || secrets.OAuth[provider] == "" || !validateSubsiteOAuthEndpoint(config.AuthorizationEndpoint) || !validateSubsiteOAuthEndpoint(config.TokenEndpoint) || !validateSubsiteOAuthEndpoint(config.UserInfoEndpoint) || config.UserIDField == "" || config.AuthStyle < 0 || config.AuthStyle > 2 {
					return nil, ErrSubsiteSecurityInvalid
				}
			}
			config.ClientSecret = nil
			settings.OAuth[provider] = config
		}
	}
	return saveSubsiteSecurity(ctx, siteID, actorID, settings, secrets, false, "Security settings updated")
}

func saveSubsiteSecurity(ctx context.Context, siteID, actorID int, settings *SubsiteSecurity, secrets *subsiteSecuritySecrets, platform bool, reason string) (*SubsiteSecurity, error) {
	public, err := common.Marshal(settings)
	if err != nil {
		return nil, err
	}
	box, err := sealSubsiteSecrets(siteID, *secrets)
	if err != nil {
		return nil, err
	}
	row, err := model.SaveSubsiteSecurity(ctx, siteID, actorID, settings.Revision, string(public), box, platform, reason)
	if err != nil {
		return nil, err
	}
	settings.Revision = row.Revision
	return GetSubsiteSecurity(ctx, siteID)
}

func AdminSubsiteSecurity(ctx context.Context, siteID, actorID int, revision int64, scope, action, reason string) (*SubsiteSecurity, error) {
	if strings.TrimSpace(reason) == "" || len([]rune(reason)) > 500 || strings.ContainsFunc(reason, unicode.IsControl) || (scope != "captcha" && scope != "smtp" && scope != "oauth" && scope != "all") || (action != "disable" && action != "enable" && action != "reset") {
		return nil, ErrSubsiteSecurityInvalid
	}
	settings, secrets, err := loadSubsiteSecurity(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if revision != settings.Revision {
		return nil, model.ErrSubsiteConflict
	}
	disabled := action == "disable"
	if scope == "captcha" || scope == "all" {
		settings.AdminDisabledCaptcha = disabled
		if action == "reset" {
			settings.Captcha = defaultSubsiteSecurity().Captcha
			secrets.Captcha = ""
			secrets.ExternalCaptcha = map[string]string{}
		}
	}
	if scope == "smtp" || scope == "all" {
		settings.AdminDisabledSMTP = disabled
		if action == "reset" {
			settings.SMTP = defaultSubsiteSecurity().SMTP
			secrets.SMTP = ""
		}
	}
	if scope == "oauth" || scope == "all" {
		settings.AdminDisabledOAuth = disabled
		if action == "reset" {
			settings.OAuth = map[string]SubsiteOAuthConfig{}
			secrets.OAuth = map[string]string{}
		}
	}
	return saveSubsiteSecurity(ctx, siteID, actorID, settings, secrets, true, reason)
}

type HumanVerificationConfig struct {
	TurnstileEnabled bool
	SiteKey          string
	SecretKey        string
	CapEnabled       bool
	Hostname         string
	ExternalCaptcha  *ExternalCaptchaConfig
}

func ResolveHumanVerification(ctx context.Context) (*HumanVerificationConfig, error) {
	result := &HumanVerificationConfig{TurnstileEnabled: common.TurnstileCheckEnabled, SiteKey: common.TurnstileSiteKey, SecretKey: common.TurnstileSecretKey, CapEnabled: system_setting.CapEnabled(), ExternalCaptcha: ResolveExternalCaptchaSettings()}
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		settings, secrets, err := loadSubsiteSecurity(ctx, tenant.ID)
		if err != nil {
			return nil, err
		}
		result.Hostname = tenant.Domain
		if settings.AdminDisabledCaptcha || settings.Captcha.Mode == SubsiteSecurityDisabled {
			result.TurnstileEnabled, result.CapEnabled = false, false
			result.ExternalCaptcha = nil
		} else if settings.Captcha.Mode == SubsiteSecurityCustom {
			result.TurnstileEnabled, result.CapEnabled = settings.Captcha.Provider == "turnstile", settings.Captcha.Provider == "cap" && !system_setting.CapForceDisabled()
			result.SiteKey, result.SecretKey = settings.Captcha.SiteKey, secrets.Captcha
			result.ExternalCaptcha = nil
			if settings.Captcha.Provider == "tencent" || settings.Captcha.Provider == "aliyun" {
				result.ExternalCaptcha = subsiteExternalCaptcha(settings.Captcha, secrets)
			}
		}
	}
	if result.TurnstileEnabled {
		result.CapEnabled = false
		result.ExternalCaptcha = nil
	} else if result.ExternalCaptcha != nil {
		result.CapEnabled = false
	}
	return result, nil
}

func validExternalCaptchaSecret(key string) bool {
	switch key {
	case "tencent_app_secret_key", "tencent_cloud_secret_id", "tencent_cloud_secret_key", "aliyun_access_key_id", "aliyun_access_key_secret":
		return true
	}
	return false
}

func subsiteExternalCaptcha(config SubsiteCaptchaConfig, secrets *subsiteSecuritySecrets) *ExternalCaptchaConfig {
	return &ExternalCaptchaConfig{Provider: config.Provider,
		Tencent: system_setting.TencentCaptchaSettings{Enabled: true, AppID: config.AppID, Region: config.Region,
			AppSecretKey: secrets.ExternalCaptcha["tencent_app_secret_key"], CloudSecretID: secrets.ExternalCaptcha["tencent_cloud_secret_id"], CloudSecretKey: secrets.ExternalCaptcha["tencent_cloud_secret_key"]},
		Aliyun: system_setting.AliyunCaptchaSettings{Enabled: true, SceneID: config.SceneID, Prefix: config.Prefix, Region: config.Region,
			AccessKeyID: secrets.ExternalCaptcha["aliyun_access_key_id"], AccessKeySecret: secrets.ExternalCaptcha["aliyun_access_key_secret"]}}
}

func AccountEmailVerificationEnabled(ctx context.Context) (bool, error) {
	if tenant, ok := SubsiteTenantFromContext(ctx); ok {
		settings, _, err := loadSubsiteSecurity(ctx, tenant.ID)
		if err != nil {
			return false, err
		}
		if settings.SMTP.Mode == SubsiteSecurityCustom || settings.SMTP.Mode == SubsiteSecurityDisabled && settings.SMTP.EmailVerificationEnabled {
			return settings.SMTP.EmailVerificationEnabled, nil
		}
	}
	return common.EmailVerificationEnabled, nil
}

// Keep SMTP endpoint validation independent of the site's optional relay SSRF
// switches: a subsite owner's transport always uses public pinned addresses.
func subsiteSMTPProtection() (*common.SSRFProtection, bool, error) {
	p, err := common.NewSSRFProtectionFromFetchSetting(false, false, false, nil, nil, []string{"465", "587"}, true)
	return p, true, err
}

var subsiteSMTPDial = (&protectedFetchDialer{resolver: net.DefaultResolver, dialContext: (&net.Dialer{}).DialContext, getProtection: subsiteSMTPProtection}).DialContext

func subsiteSMTPAddress(config SubsiteSMTPConfig) string {
	return net.JoinHostPort(config.Host, strconv.Itoa(config.Port))
}
