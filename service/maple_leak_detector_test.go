package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMapleLeakDenylist(t *testing.T) {
	snapshot := buildMapleLeakSnapshot(
		[]string{
			"https://api.relay-a.test/v1",
			`{"proxy":"socks5://egress.proxyhost.example:1080"}`,
			"http://198.51.100.20:8080",
			"https://api.openai.com",
		},
		[]string{"SecretBrand", "ab"},
		[]string{"https://gateway.maple.example"},
	)
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{"exact host", "error from api.relay-a.test", true},
		{"sibling host", "see status.relay-a.test", true},
		{"parent domain", "visit relay-a.test today", true},
		{"brand label", "Relay-A says no", true},
		{"brand label case-insensitive", "the RELAY-A platform", true},
		{"proxy host from settings JSON", "dial egress.proxyhost.example", true},
		{"ip literal channel", "connect 198.51.100.20 refused", true},
		{"extra term", "secretbrand rejected it", true},
		{"short extra term ignored", "ab", false},
		{"preset public host not denied", "api.openai.com", false},
		{"own host not denied", "gateway.maple.example", false},
		{"word boundary", "unrelayable-attest", false},
		{"no false positive in normal text", `{"choices":[{"message":{"content":"The relay race was fun."}}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, snapshot.findDenied([]byte(tc.text)), tc.text)
		})
	}
}

func TestMapleLeakBrandLabel(t *testing.T) {
	snapshot := buildMapleLeakSnapshot([]string{"https://api.upstreamco.example/v1"}, nil, nil)
	assert.True(t, snapshot.findDenied([]byte("Upstreamco account banned")))
	assert.False(t, snapshot.findDenied([]byte("upstream service")), "generic labels never become terms")
}

func TestMapleGenericLeakRules(t *testing.T) {
	snapshot := buildMapleLeakSnapshot(nil, nil, []string{"https://gateway.maple.example"})
	for _, tc := range []struct {
		text string
		rule string
	}{
		{"failed: https://relay-b.test/v1/chat", MapleLeakRuleURL},
		{"host upstream.example timed out", MapleLeakRuleDomain},
		{"dial tcp 203.0.113.9:443", MapleLeakRuleIP},
		{"dial tcp [2001:db8::1]:443", MapleLeakRuleIP},
		{"key sk-abcdefghijklmnopqrstuvwx invalid", MapleLeakRuleSecret},
		{"authorization: Bearer abcdefghijklmnopqrstu", MapleLeakRuleSecret},
		{"contact ops@relay-b.test", MapleLeakRuleEmail},
		{"see https://gateway.maple.example/docs", ""},
		{"messages: at least one message is required", ""},
	} {
		t.Run(tc.text, func(t *testing.T) {
			assert.Equal(t, tc.rule, snapshot.genericLeakRule(tc.text))
		})
	}
	assert.Equal(t, "dial tcp ***:443 for ***", snapshot.maskGeneric("dial tcp 203.0.113.9:443 for upstream.example"))
}

// Success bodies are checked with the denylist only: model output that
// mentions a URL or a domain is not a leak.
func TestMapleDetectLeakSuccessBodyUsesDenylistOnly(t *testing.T) {
	mapleShieldTestSetup(t)
	body := []byte(`{"choices":[{"message":{"content":"Docs live at https://docs.python.org and 8.8.8.8 is a resolver."}}]}`)
	_, hit := MapleDetectLeak(body, false)
	assert.False(t, hit)
	rule, hit := MapleDetectLeak(body, true)
	assert.True(t, hit)
	assert.Equal(t, MapleLeakRuleURL, rule)
	rule, hit = MapleDetectLeak([]byte(`{"content":"served by api.relay-a.test"}`), false)
	assert.True(t, hit)
	assert.Equal(t, MapleLeakRuleDenylist, rule)
}
