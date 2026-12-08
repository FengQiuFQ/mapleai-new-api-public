package router

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestKedayaGeminiOpaqueCachePassThroughKeepsUpstreamKeyAndGroup(t *testing.T) {
	h := mapleSub2APIHarness(t)
	ch := h.install(t, h.newChannel(constant.ChannelTypeSub2API, "selected-kedaya-key"))
	service.MapleResetChannelCircuit(ch.Id)
	t.Cleanup(func() { service.MapleResetChannelCircuit(ch.Id) })
	other := h.newChannel(constant.ChannelTypeSub2API, "other-group-kedaya-key")
	other.Group = "other-group"
	require.NoError(t, other.Insert())
	model.InitChannelCache()
	const publicCache = "cachedContents/kedayaopaque123"
	h.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
		assert.Equal(t, "Bearer selected-kedaya-key", request.Header.Get("Authorization"))
		assert.NotContains(t, request.Header.Get("Authorization"), relayTestToken)
		assert.Equal(t, publicCache, gjson.Get(request.Body, "cachedContent").String())
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(request.URL, ":countTokens") {
			_, _ = io.WriteString(w, `{"totalTokens":101}`)
			return
		}
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":90,"candidatesTokenCount":10,"totalTokenCount":110}}`)
	}
	for _, prefix := range []string{"/v1beta", "/v1"} {
		h.upstream.reset()
		body := `{"cachedContent":"` + publicCache + `","contents":[{"parts":[{"text":"hello"}]}],"generationConfig":{"maxOutputTokens":16}}`
		count := h.post(t, prefix+"/models/"+relayTestModel+":countTokens", body)
		require.Equal(t, http.StatusOK, count.status, count.body)
		assert.JSONEq(t, `{"totalTokens":101}`, count.body)
		assert.Zero(t, count.quota)
		generated := h.post(t, prefix+"/models/"+relayTestModel+":generateContent", body)
		require.Equal(t, http.StatusOK, generated.status, generated.body)
		assert.Contains(t, generated.body, "hello")
		assert.Equal(t, 100, generated.log.PromptTokens)
		assert.Equal(t, 10, generated.log.CompletionTokens)
		assert.Equal(t, "default", generated.log.Group)
		assert.Positive(t, generated.quota)
		require.Len(t, h.upstream.captured(), 2)
	}
}

func TestKedayaGeminiOpaqueCacheUpstreamErrorKeepsPublicPrivacy(t *testing.T) {
	h := mapleSub2APIHarness(t)
	ch := h.install(t, h.newChannel(constant.ChannelTypeSub2API, "selected-kedaya-key"))
	service.MapleResetChannelCircuit(ch.Id)
	t.Cleanup(func() { service.MapleResetChannelCircuit(ch.Id) })
	h.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
		assert.Equal(t, "Bearer selected-kedaya-key", request.Header.Get("Authorization"))
		assert.Equal(t, "cachedContents/kedayaopaque123", gjson.Get(request.Body, "cachedContent").String())
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Server", "private-kedaya-edge")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"code":503,"message":"provider.internal.test rejected selected-kedaya-key at private-kedaya-edge","status":"UNAVAILABLE"}}`)
	}
	status, headers, reply := h.mapleSend(t, "/v1beta/models/"+relayTestModel+":generateContent", `{"cachedContent":"cachedContents/kedayaopaque123","contents":[{"parts":[{"text":"hello"}]}]}`, nil)
	assert.Equal(t, http.StatusServiceUnavailable, status, reply)
	assert.Empty(t, headers.Get("Server"))
	for _, private := range []string{"provider.internal.test", "selected-kedaya-key", "private-kedaya-edge", h.upstream.URL} {
		assert.NotContains(t, reply, private)
	}
	require.NotEmpty(t, h.upstream.captured())
}
