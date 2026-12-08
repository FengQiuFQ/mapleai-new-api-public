package model

import "encoding/json"

// MaskProviderSubject preserves binding presence without publishing a durable
// cross-service identity in dashboard responses or browser persistence.
func MaskProviderSubject(value string) string {
	if value == "" {
		return ""
	}
	return "***"
}
func (user User) MarshalJSON() ([]byte, error) {
	type userJSON User
	value := userJSON(user)
	value.GitHubId = MaskProviderSubject(value.GitHubId)
	value.DiscordId = MaskProviderSubject(value.DiscordId)
	value.OidcId = MaskProviderSubject(value.OidcId)
	value.WeChatId = MaskProviderSubject(value.WeChatId)
	value.TelegramId = MaskProviderSubject(value.TelegramId)
	value.LinuxDOId = MaskProviderSubject(value.LinuxDOId)
	return json.Marshal(value)
}
