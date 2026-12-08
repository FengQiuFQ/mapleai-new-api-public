package router

import (
	"io"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/assert"
)

func TestRelayErrorsHideProviderDiagnosticsWithShieldOff(t *testing.T) {
	h := mapleSub2APIHarness(t)
	channel := h.install(t, h.newChannel(constant.ChannelTypeSub2API, "sk-upstream-key"))
	t.Cleanup(func() { service.MapleResetChannelCircuit(channel.Id) })
	system_setting.GetMapleShieldSetting().Enabled = false
	system_setting.GetMapleShieldSetting().BreakerEnabled = false
	for _, route := range mapleRoutes {
		t.Run(route.name, func(t *testing.T) {
			h.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
				w.Header().Set("Server", "operator-secret")
				w.Header().Set("Retry-After", "operator-secret")
				w.Header().Set("X-Ratelimit-Remaining-Requests", "operator-secret")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","type":"rate_limit_error","message":"retry later","cause":{"key":"sk-provider-secret-0123456789"}},"debug":{"operator":"operator-secret","url":"https://relay-a.test/real-path"}}`)
			}
			status, header, body := h.mapleSend(t, route.path, route.body, nil)
			assert.Equal(t, http.StatusTooManyRequests, status)
			for _, secret := range []string{"operator-secret", "relay-a.test", "real-path", "sk-provider-secret", "cause", "debug"} {
				assert.NotContains(t, body, secret)
			}
			assert.Empty(t, header.Get("Server"))
			assert.Equal(t, []string{"1"}, header.Values("Retry-After"), "invalid provider metadata is replaced with the gateway retry hint")
			assert.Empty(t, header.Get("X-Ratelimit-Remaining-Requests"))
		})
	}
}

func TestRelayProviderCannotClaimLocalErrorProvenance(t *testing.T) {
	h := mapleSub2APIHarness(t)
	channel := h.install(t, h.newChannel(constant.ChannelTypeSub2API, "sk-upstream-key"))
	t.Cleanup(func() { service.MapleResetChannelCircuit(channel.Id) })
	system_setting.GetMapleShieldSetting().Enabled = false
	system_setting.GetMapleShieldSetting().BreakerEnabled = false
	for _, route := range mapleRoutes {
		t.Run(route.name, func(t *testing.T) {
			h.upstream.respond = respondWith(http.StatusBadRequest, "application/json", `{"error":{"code":"INVALID_REQUEST","message":"group balance is 73 credits"}}`)
			status, _, body := h.mapleSend(t, route.path, route.body, nil)
			assert.Equal(t, http.StatusServiceUnavailable, status)
			assert.NotContains(t, body, "73 credits")
		})
	}
}
