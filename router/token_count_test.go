package router

import (
	"io"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestNativeTokenCountUsesSelectedUpstreamWithoutBilling(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", harness.userID).Update("quota", 0).Error)
	channel := harness.newChannel(constant.ChannelTypeSub2API, "upstream-count-key")
	headerOverride := `{"X-Count-Route":"selected-channel"}`
	channel.HeaderOverride = &headerOverride
	harness.install(t, channel)
	for _, tc := range []struct {
		name, path, body, reply string
	}{
		{"messages", "/v1/messages/count_tokens", `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`, `{"input_tokens":4242}`},
		{"responses", "/v1/responses/input_tokens", `{"model":"gpt-4o-mini","input":"hello"}`, `{"object":"response.input_tokens","input_tokens":31337}`},
		{"gemini", "/v1beta/models/gpt-4o-mini:countTokens", `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`, `{"totalTokens":2468}`},
		{"gemini v1", "/v1/models/gpt-4o-mini:countTokens", `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`, `{"totalTokens":2468}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			harness.upstream.reset()
			harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
				assert.Equal(t, tc.path, request.URL)
				assert.Equal(t, "Bearer upstream-count-key", request.Header.Get("Authorization"))
				assert.Equal(t, "selected-channel", request.Header.Get("X-Count-Route"))
				assert.JSONEq(t, tc.body, request.Body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.reply)
			}
			var before, after model.Token
			require.NoError(t, model.DB.First(&before, harness.tokenID).Error)
			status, _, body := harness.mapleSend(t, tc.path, tc.body, nil)
			require.Equal(t, http.StatusOK, status, body)
			assert.JSONEq(t, tc.reply, body)
			require.Len(t, harness.upstream.captured(), 1)
			require.NoError(t, model.DB.First(&after, harness.tokenID).Error)
			assert.Equal(t, before.RemainQuota, after.RemainQuota)
			var user model.User
			require.NoError(t, model.DB.First(&user, harness.userID).Error)
			assert.Zero(t, user.Quota, "native counting remains reachable with no wallet balance")
		})
	}
}

func TestNativeTokenCountDoesNotCallWrongProtocolOrGenerate(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	harness.install(t, harness.newChannel(constant.ChannelTypeDeepSeek, "deepseek-count-key"))
	status, _, body := harness.mapleSend(t, "/v1/messages/count_tokens", `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`, nil)
	assert.Equal(t, http.StatusNotFound, status, body)
	assert.Empty(t, harness.upstream.captured())

	harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "upstream-count-key"))
	harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
		assert.Equal(t, "/v1/responses/input_tokens", request.URL)
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"message":"not supported"}}`)
	}
	status, _, body = harness.mapleSend(t, "/v1/responses/input_tokens", `{"model":"gpt-4o-mini","input":"hello"}`, nil)
	assert.Equal(t, http.StatusNotFound, status, body)
	require.Len(t, harness.upstream.captured(), 1)
}

func TestClaudeTokenCountBridgesToActualResponsesCountWithoutGeneration(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	for _, channelType := range []int{constant.ChannelTypeOpenAI, constant.ChannelTypeCodex} {
		key := "upstream-count-key"
		if channelType == constant.ChannelTypeCodex {
			key = `{"access_token":"upstream-count-key","account_id":"count-account"}`
		}
		channel := harness.newChannel(channelType, key)
		mapping := `{"gpt-4o-mini":"count-mapped-model"}`
		channel.ModelMapping = &mapping
		harness.install(t, channel)
		harness.upstream.reset()
		harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
			path := "/v1/responses/input_tokens"
			if channelType == constant.ChannelTypeCodex {
				path = "/backend-api/codex/responses/input_tokens"
			}
			assert.Equal(t, path, request.URL)
			assert.Equal(t, "Bearer upstream-count-key", request.Header.Get("Authorization"))
			assert.Contains(t, request.Body, `"model":"count-mapped-model"`)
			assert.Contains(t, request.Body, `"instructions":"count this system"`)
			assert.Equal(t, "hello", gjson.Get(request.Body, "input.0.content").String())
			assert.Equal(t, "user", gjson.Get(request.Body, "input.0.role").String())
			assert.Equal(t, "function_call", gjson.Get(request.Body, "input.1.type").String())
			assert.Equal(t, "count-call", gjson.Get(request.Body, "input.1.call_id").String())
			assert.Equal(t, "lookup", gjson.Get(request.Body, "input.1.name").String())
			assert.JSONEq(t, `{"topic":"tokens"}`, gjson.Get(request.Body, "input.1.arguments").String())
			assert.Equal(t, "function_call_output", gjson.Get(request.Body, "input.2.type").String())
			assert.Equal(t, "count-call", gjson.Get(request.Body, "input.2.call_id").String())
			assert.Equal(t, "two", gjson.Get(request.Body, "input.2.output").String())
			assert.Equal(t, "input_text", gjson.Get(request.Body, "input.3.content.0.type").String())
			assert.Equal(t, "finish", gjson.Get(request.Body, "input.3.content.0.text").String())
			assert.Equal(t, "function", gjson.Get(request.Body, "tools.0.type").String())
			assert.Equal(t, "lookup", gjson.Get(request.Body, "tools.0.name").String())
			assert.Equal(t, "string", gjson.Get(request.Body, "tools.0.parameters.properties.topic.type").String())
			assert.NotContains(t, request.Body, `"max_output_tokens"`)
			assert.NotContains(t, request.Body, `"stream"`)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"response.input_tokens","input_tokens":281}`)
		}
		var before, after model.Token
		require.NoError(t, model.DB.First(&before, harness.tokenID).Error)
		status, _, body := harness.mapleSend(t, "/v1/messages/count_tokens", `{"model":"gpt-4o-mini","system":"count this system","max_tokens":100,"tools":[{"name":"lookup","description":"look up a count","input_schema":{"type":"object","properties":{"topic":{"type":"string"}}}}],"messages":[{"role":"user","content":"hello"},{"role":"assistant","content":[{"type":"tool_use","id":"count-call","name":"lookup","input":{"topic":"tokens"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"count-call","content":"two"},{"type":"text","text":"finish"}]}]}`, nil)
		require.Equal(t, http.StatusOK, status, body)
		assert.JSONEq(t, `{"input_tokens":281}`, body)
		require.Len(t, harness.upstream.captured(), 1)
		require.NoError(t, model.DB.First(&after, harness.tokenID).Error)
		assert.Equal(t, before.RemainQuota, after.RemainQuota)
	}
}

func TestNativeTokenCountRejectsInvalidResponse(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "upstream-count-key"))
	for _, reply := range []string{`{"input_tokens":-1}`, `{"input_tokens":1.5}`, `{"input_tokens":1e309}`, `{"choices":[]}`, `not-json`} {
		harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, reply)
		}
		status, _, body := harness.mapleSend(t, "/v1/responses/input_tokens", `{"model":"gpt-4o-mini","input":"hello"}`, nil)
		assert.GreaterOrEqual(t, status, 500, body)
	}
}

func TestNativeTokenCountDoesNotExposeUnknownUpstreamMetadata(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "upstream-count-key"))
	harness.upstream.respond = func(w http.ResponseWriter, _ int, _ capturedRequest) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"input_tokens":17,"provider":"upstream-private-label","channel":{"secret":"upstream-private-metadata"}}`)
	}
	status, _, body := harness.mapleSend(t, "/v1/responses/input_tokens", `{"model":"gpt-4o-mini","input":"hello"}`, nil)
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"object":"response.input_tokens","input_tokens":17}`, body)
	assert.NotContains(t, body, "upstream-private")
}

func TestNativeGeminiRejectsAmbiguousControlsBeforeCallingUpstream(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	harness.install(t, harness.newChannel(constant.ChannelTypeSub2API, "upstream-key"))
	for _, prefix := range []string{"/v1beta", "/v1"} {
		for _, body := range []string{
			`{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":8,"maxOutputTokens":8000}}`,
			`{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"MaxOutputTokens":8000}}`,
			`{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":8,"thinkingBudget":8000}}}`,
			`{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"candidateCount":1,"candidateCount":2}}`,
		} {
			status, _, reply := harness.mapleSend(t, prefix+"/models/gpt-4o-mini:generateContent", body, nil)
			assert.Equal(t, http.StatusBadRequest, status, reply)
			assert.Empty(t, harness.upstream.captured())
		}
	}
}

func TestNativeGeminiCountUsesConfiguredVersionAndOwnAuthentication(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	channel := harness.newChannel(constant.ChannelTypeGemini, "gemini-count-key")
	mapping := `{"gpt-4o-mini":"gemini-native-count"}`
	channel.ModelMapping = &mapping
	harness.install(t, channel)
	settings := model_setting.GetGeminiSettings()
	previous := settings.VersionSettings
	t.Cleanup(func() { settings.VersionSettings = previous })
	for _, test := range []struct {
		name, version string
		settings      map[string]string
	}{
		{"explicit native version", "v1", map[string]string{"default": "v1beta", "gemini-native-count": "v1"}},
		{"default native version", "v1beta", map[string]string{"default": "v1beta"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings.VersionSettings = test.settings
			harness.upstream.reset()
			harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
				assert.Equal(t, "/"+test.version+"/models/gemini-native-count:countTokens", request.URL)
				assert.Equal(t, "gemini-count-key", request.Header.Get("x-goog-api-key"))
				assert.Empty(t, request.Header.Get("Authorization"))
				assert.JSONEq(t, `{"generateContentRequest":{"model":"models/gemini-native-count","contents":[{"parts":[{"text":"hi"}]}]}}`, request.Body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"totalTokens":37}`)
			}
			status, _, body := harness.mapleSend(t, "/v1beta/models/gpt-4o-mini:countTokens", `{"generateContentRequest":{"model":"models/gpt-4o-mini","contents":[{"parts":[{"text":"hi"}]}]}}`, nil)
			require.Equal(t, http.StatusOK, status, body)
			require.Len(t, harness.upstream.captured(), 1)
		})
	}
}

func TestNativeGeminiCountMapsEnvelopeModelAndRejectsAmbiguity(t *testing.T) {
	harness := mapleSub2APIHarness(t)
	channel := harness.newChannel(constant.ChannelTypeSub2API, "upstream-count-key")
	mapping := `{"gpt-4o-mini":"gemini-2.5-flash"}`
	channel.ModelMapping = &mapping
	harness.install(t, channel)
	for _, prefix := range []string{"/v1beta", "/v1"} {
		harness.upstream.reset()
		harness.upstream.respond = func(w http.ResponseWriter, _ int, request capturedRequest) {
			assert.Equal(t, prefix+"/models/gemini-2.5-flash:countTokens", request.URL)
			assert.JSONEq(t, `{"generateContentRequest":{"model":"models/gemini-2.5-flash","contents":[{"parts":[{"text":"hi"}]}],"systemInstruction":{"parts":[{"text":"system"}]}}}`, request.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"totalTokens":42}`)
		}
		status, _, body := harness.mapleSend(t, prefix+"/models/gpt-4o-mini:countTokens", `{"generateContentRequest":{"model":"models/gpt-4o-mini","contents":[{"parts":[{"text":"hi"}]}],"systemInstruction":{"parts":[{"text":"system"}]}}}`, nil)
		require.Equal(t, http.StatusOK, status, body)
		require.Len(t, harness.upstream.captured(), 1)
	}
	harness.upstream.reset()
	for _, body := range []string{
		`{"generateContentRequest":{"model":"models/other","contents":[]}}`,
		`{"generateContentRequest":{"contents":[]}}`,
		`{"generateContentRequest":{"model":"models/gpt-4o-mini","model":"models/other","contents":[]}}`,
		`{"generateContentRequest":{"Model":"models/gpt-4o-mini","contents":[]}}`,
		`{"generateContentRequest":{"model":"models/gpt-4o-mini","generationConfig":{"maxOutputTokens":8,"maxOutputTokens":8000}}}`,
	} {
		status, _, reply := harness.mapleSend(t, "/v1beta/models/gpt-4o-mini:countTokens", body, nil)
		assert.Equal(t, http.StatusBadRequest, status, reply)
		assert.Empty(t, harness.upstream.captured())
	}
}
