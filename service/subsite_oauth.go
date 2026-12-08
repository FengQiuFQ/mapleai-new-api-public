package service

import (
	"context"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

type SubsiteOAuthRuntime struct {
	Provider  oauth.Provider
	Config    SubsiteOAuthConfig
	Enabled   bool
	Inherited bool
	Revision  int64
}

func platformOAuthConfig(slug string, provider oauth.Provider) SubsiteOAuthConfig {
	config := SubsiteOAuthConfig{Mode: SubsiteSecurityInherit, UserIDField: "id", UsernameField: "username", EmailField: "email"}
	if custom, ok := provider.(*oauth.GenericOAuthProvider); ok {
		p := custom.GetConfig()
		config.ClientID, config.AuthorizationEndpoint, config.TokenEndpoint, config.UserInfoEndpoint = p.ClientId, p.AuthorizationEndpoint, p.TokenEndpoint, p.UserInfoEndpoint
		config.Scopes, config.UserIDField, config.UsernameField, config.EmailField, config.AuthStyle = p.Scopes, p.UserIdField, p.UsernameField, p.EmailField, p.AuthStyle
		return config
	}
	switch slug {
	case "github":
		config.ClientID, config.AuthorizationEndpoint, config.TokenEndpoint, config.UserInfoEndpoint = common.GitHubClientId, "https://github.com/login/oauth/authorize", "https://github.com/login/oauth/access_token", "https://api.github.com/user"
		config.Scopes, config.UsernameField = "user:email", "login"
	case "discord":
		config.ClientID, config.AuthorizationEndpoint, config.TokenEndpoint, config.UserInfoEndpoint = system_setting.GetDiscordSettings().ClientId, "https://discord.com/oauth2/authorize", "https://discord.com/api/v10/oauth2/token", "https://discord.com/api/users/@me"
		config.Scopes = "identify openid"
	case "linuxdo":
		config.ClientID, config.AuthorizationEndpoint = common.LinuxDOClientId, "https://connect.linux.do/oauth2/authorize"
		config.TokenEndpoint = common.GetEnvOrDefaultString("LINUX_DO_TOKEN_ENDPOINT", "https://connect.linux.do/oauth2/token")
		config.UserInfoEndpoint = common.GetEnvOrDefaultString("LINUX_DO_USER_ENDPOINT", "https://connect.linux.do/api/user")
		config.AuthStyle = oauth.AuthStyleInHeader
	case "oidc":
		p := system_setting.GetOIDCSettings()
		config.ClientID, config.AuthorizationEndpoint, config.TokenEndpoint, config.UserInfoEndpoint = p.ClientId, p.AuthorizationEndpoint, p.TokenEndpoint, p.UserInfoEndpoint
		config.Scopes, config.UserIDField, config.UsernameField = "openid profile email", "sub", "preferred_username"
	}
	return config
}

// A configured built-in keeps its existing identity column and provider-specific
// user checks. Generic providers keep their provider ID and access policy.
type configuredSubsiteOAuthProvider struct {
	oauth.Provider
	transport *oauth.GenericOAuthProvider
	slug      string
}

func (p *configuredSubsiteOAuthProvider) IsEnabled() bool { return true }
func (p *configuredSubsiteOAuthProvider) ExchangeToken(ctx context.Context, code string, c *gin.Context) (*oauth.OAuthToken, error) {
	return p.transport.ExchangeToken(ctx, code, c)
}
func (p *configuredSubsiteOAuthProvider) GetUserInfo(ctx context.Context, token *oauth.OAuthToken) (*oauth.OAuthUser, error) {
	if p.slug == "oidc" {
		return p.transport.GetUserInfo(ctx, token)
	}
	return p.Provider.GetUserInfo(ctx, token)
}
func (p *configuredSubsiteOAuthProvider) GetVerifiedEmails(ctx context.Context, token *oauth.OAuthToken) ([]string, error) {
	if provider, ok := p.Provider.(oauth.VerifiedEmailProvider); ok {
		return provider.GetVerifiedEmails(ctx, token)
	}
	return nil, nil
}

func ResolveSubsiteOAuthProvider(ctx context.Context, slug string) (*SubsiteOAuthRuntime, error) {
	base := oauth.GetProvider(slug)
	if base == nil {
		return nil, model.ErrAuthFlowInvalid
	}
	runtime := &SubsiteOAuthRuntime{Provider: base, Config: platformOAuthConfig(slug, base), Enabled: base.IsEnabled()}
	tenant, ok := SubsiteTenantFromContext(ctx)
	if !ok {
		return runtime, nil
	}
	settings, secrets, err := loadSubsiteSecurity(ctx, tenant.ID)
	if err != nil {
		return nil, err
	}
	runtime.Revision, runtime.Inherited = settings.Revision, true
	config, configured := settings.OAuth[slug]
	if !configured {
		config = runtime.Config
		config.Mode = SubsiteSecurityDisabled
	}
	runtime.Config = config
	runtime.Inherited = config.Mode == SubsiteSecurityInherit
	if settings.AdminDisabledOAuth || config.Mode == SubsiteSecurityDisabled {
		runtime.Enabled = false
		return runtime, nil
	}
	if config.Mode != SubsiteSecurityCustom {
		return runtime, nil
	}
	if slug == "telegram" || secrets.OAuth[slug] == "" {
		return nil, ErrSubsiteSecurityInvalid
	}
	transport := model.CustomOAuthProvider{Name: base.GetName(), Slug: slug, Enabled: true, DisplayNameField: "name"}
	if generic, ok := base.(*oauth.GenericOAuthProvider); ok {
		transport = *generic.GetConfig()
	}
	transport.ClientId, transport.ClientSecret = config.ClientID, secrets.OAuth[slug]
	transport.AuthorizationEndpoint, transport.TokenEndpoint, transport.UserInfoEndpoint = config.AuthorizationEndpoint, config.TokenEndpoint, config.UserInfoEndpoint
	transport.Scopes, transport.UserIdField, transport.UsernameField, transport.EmailField, transport.AuthStyle = config.Scopes, config.UserIDField, config.UsernameField, config.EmailField, config.AuthStyle
	transport.Enabled = true
	configuredProvider := oauth.NewTenantGenericOAuthProvider(&transport)
	if _, generic := base.(*oauth.GenericOAuthProvider); generic {
		runtime.Provider = configuredProvider
	} else {
		runtime.Provider = &configuredSubsiteOAuthProvider{Provider: base, transport: configuredProvider, slug: slug}
	}
	runtime.Config, runtime.Enabled, runtime.Inherited = config, true, false
	return runtime, nil
}

func OAuthRedirectURI(ctx context.Context, slug string, platform bool) (string, error) {
	if !platform {
		if tenant, ok := SubsiteTenantFromContext(ctx); ok {
			if _, err := NormalizeSubsiteDomain(tenant.Domain); err != nil {
				return "", err
			}
			return "https://" + tenant.Domain + "/oauth/" + url.PathEscape(slug), nil
		}
	}
	u, err := url.Parse(strings.TrimRight(system_setting.ServerAddress, "/"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", model.ErrAuthFlowInvalid
	}
	return u.String() + "/oauth/" + url.PathEscape(slug), nil
}

func OAuthAuthorizationURL(config SubsiteOAuthConfig, state, redirectURI string) (string, error) {
	u, err := url.Parse(config.AuthorizationEndpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || config.ClientID == "" {
		return "", ErrSubsiteSecurityInvalid
	}
	query := u.Query()
	query.Set("client_id", config.ClientID)
	query.Set("redirect_uri", redirectURI)
	query.Set("response_type", "code")
	query.Set("state", state)
	if config.Scopes != "" {
		query.Set("scope", config.Scopes)
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
}
