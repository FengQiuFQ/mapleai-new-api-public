package service

import (
	"context"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"strings"
)

func UnbindAccountOAuth(identity AuthIdentity, providerID int) error {
	enabled, err := AccountLoginMethodsForTenant(identity.SubsiteID)
	if err != nil {
		return err
	}
	return model.UnbindUserOAuthForSession(identity, providerID, enabled)
}

func AccountLoginMethodsForTenant(siteID int) (model.AccountLoginMethods, error) {
	enabled := model.AccountLoginMethods{
		Password: common.PasswordLoginEnabled,
		Passkey:  system_setting.PasskeySettingsSnapshot().Enabled,
		WeChat:   common.WeChatAuthEnabled,
	}
	ctx := context.Background()
	if siteID > 0 {
		ctx = WithSubsiteTenant(ctx, &SubsiteTenant{ID: siteID})
	}
	for slug := range oauth.GetAllProviders() {
		runtime, err := ResolveSubsiteOAuthProvider(ctx, slug)
		if err != nil {
			return enabled, err
		}
		if !runtime.Enabled {
			continue
		}
		provider := runtime.Provider
		if custom, ok := provider.(*oauth.GenericOAuthProvider); ok {
			enabled.CustomProviderIDs = append(enabled.CustomProviderIDs, custom.GetProviderId())
		} else {
			enabled.OAuthColumns = append(enabled.OAuthColumns, provider.ProviderUserIDColumn())
		}
	}
	return enabled, nil
}

// AccountMailLanguage is the language of mail about a user's account: the
// language the user saved, else the one the request stated.
func AccountMailLanguage(c *gin.Context, userId int) string {
	if lang := model.GetUserLanguage(userId); lang != "" {
		return lang
	}
	return i18n.StatedLang(c)
}

// NotifyAccountSecurityChange never includes credentials or tokens. The caller
// records delivery failure independently from the already-committed change.
// eventKey names the change; the notice is written in lang (see
// AccountMailLanguage).
func NotifyAccountSecurityChange(lang, email, eventKey string, eventArgs ...map[string]any) error {
	return notifyAccountSecurityChangeForTenant(0, lang, email, eventKey, eventArgs...)
}

func NotifyAccountSecurityChangeForUser(userID int, lang, email, eventKey string, eventArgs ...map[string]any) error {
	if email == "" {
		return nil
	}
	var user model.User
	if err := model.DB.Select("subsite_id").First(&user, userID).Error; err != nil {
		return err
	}
	return notifyAccountSecurityChangeForTenant(user.SubsiteID, lang, email, eventKey, eventArgs...)
}

func accountMailBrand(siteID int) (string, error) {
	if siteID == 0 {
		return common.SystemName, nil
	}
	var site model.Subsite
	if err := model.DB.Select("site_name").First(&site, siteID).Error; err != nil {
		return "", err
	}
	return site.SiteName, nil
}

func notifyAccountSecurityChangeForTenant(siteID int, lang, email, eventKey string, eventArgs ...map[string]any) error {
	if email == "" {
		return nil
	}
	brand, err := accountMailBrand(siteID)
	if err != nil {
		return err
	}
	event := i18n.Translate(lang, eventKey, eventArgs...)
	subject := i18n.Translate(lang, i18n.MsgEmailSecurityNoticeSubject, map[string]any{"SystemName": brand})
	content, err := RenderAccountEmail(lang, common.EmailTemplate{Title: subject, Paragraphs: []string{
		i18n.Translate(lang, i18n.MsgEmailSecurityNoticeChanged, map[string]any{"Event": event}),
		i18n.Translate(lang, i18n.MsgEmailSecurityNoticeAdvice),
	}}, siteID)
	if err != nil {
		return err
	}
	return SendEmailForTenant(siteID, subject, email, content)
}

// RenderAccountEmail applies the same brand and recipient language to account
// verification, recovery and notification messages without changing delivery.
func RenderAccountEmail(lang string, message common.EmailTemplate, subsiteIDs ...int) (string, error) {
	siteID := 0
	if len(subsiteIDs) != 0 {
		siteID = subsiteIDs[0]
	}
	brand, err := accountMailBrand(siteID)
	if err != nil {
		return "", err
	}
	message.Language = lang
	message.Brand = brand
	message.BannerURL = ""
	if address := strings.TrimRight(system_setting.ServerAddress, "/"); address != "" {
		message.BannerURL = address + "/maple-mail-banner.png"
	}
	message.CodeLabel = i18n.Translate(lang, i18n.MsgEmailCodeLabel)
	if message.Footer == "" {
		message.Footer = i18n.Translate(lang, i18n.MsgEmailAutomatedFooter, map[string]any{"SystemName": brand})
	}
	return common.RenderEmailTemplate(message)
}
