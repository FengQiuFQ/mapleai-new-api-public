package system_setting

import "github.com/QuantumNous/new-api/setting/config"

// MapleUpstreamSetting tunes what the gateway forwards to account-pool relay
// upstreams (channel types Sub2API and NewAPI) so their sticky scheduling and
// prompt caches keep working.
type MapleUpstreamSetting struct {
	// AffinityPassthrough forwards the client's session and client-identity
	// headers (session_id, conversation_id, originator, user-agent,
	// x-stainless-*, x-app, anthropic-beta, anthropic-version, openai-beta,
	// x-codex-*, x-goog-api-client) when the channel's header override does
	// not set them. Credentials and network identity are never forwarded.
	AffinityPassthrough bool `json:"affinity_passthrough"`
	// AffinityExtraHeaders are further client header names to forward the
	// same way; credential and network-identity names are still refused.
	AffinityExtraHeaders []string `json:"affinity_extra_headers"`
}

var mapleUpstreamSetting = MapleUpstreamSetting{
	AffinityPassthrough:  true,
	AffinityExtraHeaders: []string{},
}

func init() {
	config.GlobalConfig.Register("maple_upstream", &mapleUpstreamSetting)
}

func GetMapleUpstreamSetting() *MapleUpstreamSetting {
	return &mapleUpstreamSetting
}
