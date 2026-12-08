package router

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// These tests drive the full relay router (with the upstream shield's
// response fuse) against a fake account-pool upstream behind a Sub2API
// channel, and assert on what the upstream receives and what the client
// gets back, for each native protocol.

type mapleRoute struct {
	name       string
	path       string
	streamPath string
	body       string
	stream     string
	// errorPath is where the protocol's error envelope keeps its code.
	errorPath string
	errorWant string
}

var mapleRoutes = []mapleRoute{
	{name: "openai chat", path: "/v1/chat/completions",
		body:      `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}],"prompt_cache_key":"pck-1","store":true,"metadata":{"user_id":"mu-1"},"max_tokens":5}`,
		stream:    `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}],"stream":true}`,
		errorPath: "error.code", errorWant: "UPSTREAM_UNAVAILABLE"},
	{name: "responses", path: "/v1/responses",
		body:      `{"model":"gpt-4o-mini","input":"hi","prompt_cache_key":"pck-1","previous_response_id":"resp_prev","store":false,"include":["reasoning.encrypted_content"]}`,
		stream:    `{"model":"gpt-4o-mini","input":"hi","stream":true}`,
		errorPath: "error.code", errorWant: "UPSTREAM_UNAVAILABLE"},
	{name: "anthropic messages", path: "/v1/messages",
		body:      `{"model":"gpt-4o-mini","max_tokens":5,"metadata":{"user_id":"user_abc_session_1"},"system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":[{"type":"text","text":"hi","cache_control":{"type":"ephemeral","ttl":"1h"}}]},{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"sig-abc"},{"type":"text","text":"ok"}]},{"role":"user","content":"go"}]}`,
		stream:    `{"model":"gpt-4o-mini","max_tokens":5,"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		errorPath: "error.type", errorWant: "api_error"},
	{name: "gemini", path: "/v1beta/models/gpt-4o-mini:generateContent", streamPath: "/v1beta/models/gpt-4o-mini:streamGenerateContent?alt=sse",
		body:      `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"cachedContent":"cachedContents/c1","generationConfig":{"maxOutputTokens":5}}`,
		stream:    `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
		errorPath: "error.status", errorWant: "UNAVAILABLE"},
}

var mapleClientHeaders = map[string]string{
	"session_id": "s-1", "conversation_id": "c-1", "originator": "codex_cli_rs", "User-Agent": "codex_cli_rs/0.50",
	"X-Stainless-Lang": "js", "X-App": "cli", "Anthropic-Beta": "prompt-caching-2024-07-31", "OpenAI-Beta": "responses=experimental",
	"X-Codex-Turn-State": "ts", "X-Goog-Api-Client": "genai-js/1",
	"X-Forwarded-For": "192.0.2.1", "Cookie": "a=b", "Cf-Connecting-Ip": "192.0.2.1", "X-Real-Ip": "192.0.2.1",
}

func mapleSub2APIHarness(t *testing.T) *relayHarness {
	t.Helper()
	harness := newRelayHarness(t)
	shield := system_setting.GetMapleShieldSetting()
	previous := *shield
	shield.Enabled = true
	shield.ExtraDenyTerms = []string{"relay-a.test"}
	service.MapleRefreshLeakDetector()
	t.Cleanup(func() {
		*shield = previous
		service.MapleRefreshLeakDetector()
	})
	return harness
}

func (h *relayHarness) mapleSend(t *testing.T, path, body string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, h.gateway.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+relayTestToken)
	request.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	received, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	h.waitIdle(t)
	return response.StatusCode, response.Header, string(received)
}

func TestMapleSub2APIForwardsAffinitySignals(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	channel := harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "sk-upstream-key"))
	for _, route := range mapleRoutes {
		t.Run(route.name, func(t *testing.T) {
			harness.upstream.reset()
			harness.mapleSend(t, route.path, route.body, mapleClientHeaders)
			captured := harness.upstream.captured()
			require.Len(t, captured, 1)
			header := captured[0].Header
			for name, want := range map[string]string{"Session_id": "s-1", "Conversation_id": "c-1", "Originator": "codex_cli_rs", "X-Stainless-Lang": "js",
				"X-App": "cli", "Openai-Beta": "responses=experimental", "X-Codex-Turn-State": "ts", "X-Goog-Api-Client": "genai-js/1"} {
				assert.Equal(t, want, header.Get(name), name)
			}
			assert.Equal(t, "codex_cli_rs/0.50", header.Get("User-Agent"))
			assert.Equal(t, "prompt-caching-2024-07-31", header.Get("Anthropic-Beta"))
			for _, name := range []string{"X-Forwarded-For", "Cookie", "Cf-Connecting-Ip", "X-Real-Ip"} {
				assert.Empty(t, header.Get(name), name)
			}
			assert.Equal(t, "Bearer sk-upstream-key", header.Get("Authorization"), "the client's key never reaches the upstream")
			body := gjson.Parse(captured[0].Body)
			for _, field := range []string{"prompt_cache_key", "metadata.user_id", "previous_response_id", "store", "include", "cachedContent",
				"system.0.cache_control.type", "messages.0.content.0.cache_control.ttl", "messages.1.content.0.signature"} {
				if want := gjson.Get(route.body, field); want.Exists() {
					assert.Equal(t, want.Raw, body.Get(field).Raw, field)
				}
			}
		})
	}

	t.Run("no invented session and the switch", func(t *testing.T) {
		harness.upstream.reset()
		harness.mapleSend(t, "/v1/chat/completions", mapleRoutes[0].body, nil)
		upstream := system_setting.GetMapleUpstreamSetting()
		upstream.AffinityPassthrough = false
		t.Cleanup(func() { upstream.AffinityPassthrough = true })
		harness.mapleSend(t, "/v1/chat/completions", mapleRoutes[0].body, mapleClientHeaders)
		captured := harness.upstream.captured()
		require.Len(t, captured, 2)
		assert.Empty(t, captured[0].Header.Get("Session_id"))
		assert.Empty(t, captured[1].Header.Get("Session_id"))
		assert.Empty(t, captured[1].Header.Get("Originator"))
	})

	t.Run("operator header override wins", func(t *testing.T) {
		override := `{"User-Agent":"operator-agent","Session_id":"{client_header:X-Missing}"}`
		channel.HeaderOverride = &override
		harness.install(t, channel)
		harness.upstream.reset()
		harness.mapleSend(t, "/v1/chat/completions", mapleRoutes[0].body, mapleClientHeaders)
		captured := harness.upstream.captured()
		require.Len(t, captured, 1)
		assert.Equal(t, "operator-agent", captured[0].Header.Get("User-Agent"))
		assert.Empty(t, captured[0].Header.Get("Session_id"), "a header the operator configured is left to the operator")
		assert.Equal(t, "codex_cli_rs", captured[0].Header.Get("Originator"))
	})
}

func TestMapleSub2APIShieldsUpstreamErrors(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	channel := harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "sk-upstream-key"))
	t.Cleanup(func() { service.MapleResetChannelCircuit(channel.Id) })
	fingerprints := func(w http.ResponseWriter) {
		for name, value := range map[string]string{"Server": "relay-edge", "X-Request-Id": "up-1", "Set-Cookie": "sid=1", "Cf-Ray": "r", "Via": "1.1 relay-a.test", "X-Ratelimit-Remaining-Requests": "7"} {
			w.Header().Set(name, value)
		}
	}
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		wantStatus int
		operator   bool
		hidden     []string
	}{
		{name: "flat invalid key", status: 401, body: `{"code":"INVALID_API_KEY","message":"API key is invalid on relay-a.test"}`, wantStatus: 503, operator: true, hidden: []string{"relay-a", "INVALID_API_KEY"}},
		{name: "model catalogue", status: 404, body: `{"error":{"message":"model gpt-4o-mini not found (available: claude-x, gemini-y)","type":"invalid_request_error","code":"model_not_found"}}`, wantStatus: 503, operator: true, hidden: []string{"claude-x", "(available"}},
		{name: "group platform", status: 400, body: `{"error":{"message":"API key group platform is not openai","type":"invalid_request_error"}}`, wantStatus: 503, operator: true, hidden: []string{"platform"}},
		{name: "go internals", status: 400, body: `{"error":{"message":"json: cannot unmarshal number into Go struct field Request.input of type string","type":"invalid_request_error"}}`, wantStatus: 400, hidden: []string{"unmarshal", "Go struct"}},
	} {
		for _, route := range mapleRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
					fingerprints(w)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				}
				status, header, body := harness.mapleSend(t, route.path, route.body, nil)
				assert.Equal(t, tc.wantStatus, status, body)
				if tc.operator {
					assert.Equal(t, route.errorWant, gjson.Get(body, route.errorPath).String(), body)
				}
				for _, hidden := range tc.hidden {
					assert.NotContains(t, body, hidden)
				}
				for _, name := range []string{"Server", "Set-Cookie", "Cf-Ray", "Via"} {
					assert.Empty(t, header.Get(name), name)
				}
				assert.NotEqual(t, "up-1", header.Get("X-Request-Id"))
				service.MapleResetChannelCircuit(channel.Id)
			})
		}
	}

	t.Run("operator errors feed the breaker", func(t *testing.T) {
		harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"INVALID_API_KEY","message":"bad"}`)
		}
		for range 5 {
			harness.mapleSend(t, "/v1/chat/completions", mapleRoutes[0].body, nil)
		}
		assert.Equal(t, "open", service.MapleChannelCircuitStates()[channel.Id])
	})
}

func TestMapleSub2APIStreams(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "sk-upstream-key"))
	relayFailure := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"relay_stream_error\",\"message\":\"stream relay failure: read tcp 192.0.2.9:443: connection reset by relay-a.test\"}}\n\n"
	firstEvent := map[string]string{
		"openai chat":        "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n",
		"responses":          "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n",
		"anthropic messages": "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"gpt-4o-mini\",\"content\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":0}}}\n\n",
		"gemini":             "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"hi\"}]}}]}\n\n",
	}
	for _, route := range mapleRoutes {
		t.Run(route.name, func(t *testing.T) {
			harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Server", "relay-edge")
				_, _ = io.WriteString(w, firstEvent[route.name])
				w.(http.Flusher).Flush()
				_, _ = io.WriteString(w, relayFailure)
			}
			path := route.path
			if route.streamPath != "" {
				path = route.streamPath
			}
			status, header, body := harness.mapleSend(t, path, route.stream, nil)
			assert.Equal(t, http.StatusOK, status)
			assert.Empty(t, header.Get("Server"))
			assert.NotContains(t, body, "relay")
			assert.NotContains(t, body, "192.0.2.9")
			marker := map[string]string{"openai chat": `"content":"hi"`, "responses": `"id":"resp_1"`, "anthropic messages": `"id":"msg_1"`, "gemini": `"text":"hi"`}[route.name]
			assert.Contains(t, body, marker, "events before the failure arrive")
			assert.Contains(t, body, "error", "the stream ends with the protocol's error event")
		})
	}
}

// With nothing to hide, the shield is transparent: the same upstream answer
// reaches the client byte for byte and is billed the same.
func TestMapleSub2APISuccessIsUnchanged(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "sk-upstream-key"))
	shield := system_setting.GetMapleShieldSetting()
	for _, body := range []string{relayTestBody, strings.Replace(relayTestBody, `"max_tokens":32`, `"max_tokens":32,"stream":true`, 1)} {
		shield.Enabled = false
		off := harness.post(t, "/v1/chat/completions", body)
		shield.Enabled = true
		on := harness.post(t, "/v1/chat/completions", body)
		assert.Equal(t, http.StatusOK, on.status)
		assert.Equal(t, normalizedReply(off.body), normalizedReply(on.body))
		assert.Equal(t, off.quota, on.quota)
		assert.Equal(t, off.log.PromptTokens, on.log.PromptTokens)
		assert.Equal(t, off.log.CompletionTokens, on.log.CompletionTokens)
	}
}
