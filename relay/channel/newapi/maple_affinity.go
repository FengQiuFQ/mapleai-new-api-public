package newapi

import (
	"net/http"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// mapleAffinityHeaders are the client headers an account-pool upstream uses
// to keep a conversation on one account (and so on one prompt cache).
var mapleAffinityHeaders = []string{
	"Session_id", "Session-Id", "Conversation_id", "Conversation-Id", "Originator", "User-Agent",
	"X-App", "Anthropic-Beta", "Anthropic-Version", "Openai-Beta", "X-Goog-Api-Client",
}

var mapleAffinityHeaderPrefixes = []string{"X-Stainless-", "X-Codex-"}

// mapleNeverForwardHeader names credentials, cookies, framing and the
// client's network identity: none of them may reach an upstream from the
// client, whatever the configuration.
func mapleNeverForwardHeader(name string) bool {
	switch strings.ToLower(name) {
	case "authorization", "proxy-authorization", "x-api-key", "x-goog-api-key", "cookie", "set-cookie", "host",
		"content-length", "transfer-encoding", "connection", "x-real-ip", "forwarded", "via", "true-client-ip", "x-client-ip":
		return true
	}
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "cf-") || strings.HasPrefix(lower, "x-forwarded-")
}

// mapleForwardAffinityHeaders copies the client's affinity headers to the
// upstream request. A header the adaptor already set, or that the channel's
// header override names, is left to them: operator settings always win. A
// header the client did not send is never invented.
func mapleForwardAffinityHeaders(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) {
	setting := system_setting.GetMapleUpstreamSetting()
	if !setting.AffinityPassthrough || c == nil || c.Request == nil || info == nil || info.IsChannelTest {
		return
	}
	configured := map[string]struct{}{}
	for name := range relaycommon.GetEffectiveHeaderOverride(info) {
		configured[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	forward := func(name string) {
		if mapleNeverForwardHeader(name) || req.Get(name) != "" {
			return
		}
		if _, ok := configured[strings.ToLower(name)]; ok {
			return
		}
		if value := strings.TrimSpace(c.Request.Header.Get(name)); value != "" {
			req.Set(name, value)
		}
	}
	for _, name := range mapleAffinityHeaders {
		forward(name)
	}
	for _, name := range setting.AffinityExtraHeaders {
		if name = strings.TrimSpace(name); name != "" {
			forward(name)
		}
	}
	for name := range c.Request.Header {
		for _, prefix := range mapleAffinityHeaderPrefixes {
			if strings.HasPrefix(http.CanonicalHeaderKey(name), prefix) {
				forward(name)
			}
		}
	}
}
