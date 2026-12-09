package sub2api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGPTChatReasoningRequestAndStreamContract(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	for _, provider := range []struct {
		name    string
		typeID  int
		adaptor func() channel.Adaptor
	}{
		{"compatible", constant.ChannelTypeSub2API, func() channel.Adaptor { return &Adaptor{} }},
		{"openai", constant.ChannelTypeOpenAI, func() channel.Adaptor { return &openai.Adaptor{} }},
	} {
		for _, effort := range []string{"", "none", "minimal", "low", "medium", "high", "xhigh", "max"} {
			name := effort
			if name == "" {
				name = "omitted"
			}
			t.Run(provider.name+"/"+name, func(t *testing.T) {
				reasoningTokens := 24
				if effort == "none" {
					reasoningTokens = 0
				}
				captured := make(chan []byte, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						http.Error(w, "request read failed", http.StatusBadRequest)
						return
					}
					captured <- body
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}

data: {"id":"chatcmpl-test","model":"gpt-test","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"id":"chatcmpl-test","model":"gpt-test","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":40,"total_tokens":50,"completion_tokens_details":{"reasoning_tokens":%d}}}

data: [DONE]

`, reasoningTokens)
				}))
				t.Cleanup(server.Close)

				input := map[string]any{
					"model": "gpt-public", "stream": true,
					"messages":       []map[string]string{{"role": "user", "content": "hello"}},
					"stream_options": map[string]bool{"include_usage": true},
				}
				if effort != "" {
					input["reasoning_effort"] = effort
				}
				body, err := common.Marshal(input)
				require.NoError(t, err)
				var parsed dto.GeneralOpenAIRequest
				require.NoError(t, common.Unmarshal(body, &parsed))
				request, err := common.DeepCopy(&parsed)
				require.NoError(t, err)
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
				c.Request.Header.Set("Content-Type", "application/json")
				c.Set("model_mapping", `{"gpt-public":"gpt-test"}`)
				info := &relaycommon.RelayInfo{
					OriginModelName: "gpt-public", RequestURLPath: "/v1/chat/completions",
					RelayMode: relayconstant.RelayModeChatCompletions, RelayFormat: types.RelayFormatOpenAI,
					IsStream: true, ShouldIncludeUsage: true, DisablePing: true,
					ChannelMeta: &relaycommon.ChannelMeta{
						ChannelType: provider.typeID, ChannelBaseUrl: server.URL,
						UpstreamModelName: "gpt-public", SupportStreamOptions: true,
						ChannelSetting: dto.ChannelSettings{ForceFormat: effort == "high"},
					},
				}
				require.NoError(t, helper.ModelMappedHelper(c, info, request))
				require.NoError(t, helper.ApplyReasoningModelSuffix(c, info, request))
				adaptor := provider.adaptor()
				adaptor.Init(info)
				converted, err := adaptor.ConvertOpenAIRequest(c, info, request)
				require.NoError(t, err)
				wire, err := common.Marshal(converted)
				require.NoError(t, err)
				response, err := adaptor.DoRequest(c, info, bytes.NewReader(wire))
				require.NoError(t, err)
				httpResponse, ok := response.(*http.Response)
				require.True(t, ok)
				reported, relayErr := adaptor.DoResponse(c, httpResponse, info)
				require.Nil(t, relayErr)
				usage, ok := reported.(*dto.Usage)
				require.True(t, ok)
				assert.Equal(t, reasoningTokens, usage.CompletionTokenDetails.ReasoningTokens)
				assert.Equal(t, 40, usage.CompletionTokens, "reasoning is a subset, not an additional charge")
				var sent map[string]any
				require.NoError(t, common.Unmarshal(<-captured, &sent))
				assert.Equal(t, "gpt-test", sent["model"])
				if effort == "" {
					assert.NotContains(t, sent, "reasoning_effort")
				} else {
					assert.Equal(t, effort, sent["reasoning_effort"])
				}
				assert.Equal(t, map[string]any{"include_usage": true}, sent["stream_options"])

				var clientUsage *dto.Usage
				for frame := range strings.SplitSeq(recorder.Body.String(), "\n\n") {
					data, hasData := strings.CutPrefix(frame, "data: ")
					if !hasData || data == "[DONE]" {
						continue
					}
					var chunk dto.ChatCompletionsStreamResponse
					require.NoError(t, common.UnmarshalJsonStr(data, &chunk))
					if chunk.Usage != nil {
						clientUsage = chunk.Usage
					}
				}
				require.NotNil(t, clientUsage)
				assert.Equal(t, reasoningTokens, clientUsage.CompletionTokenDetails.ReasoningTokens)
				assert.Equal(t, 40, clientUsage.CompletionTokens)
				assert.Equal(t, 50, clientUsage.TotalTokens)
				assert.Contains(t, recorder.Body.String(), `data: [DONE]`)
			})
		}
	}
}

func TestGetRequestURLAlphaSearch(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeSub2API,
			ChannelBaseUrl: "https://sub2api.example",
		},
		RequestURLPath: "/v1/alpha/search",
		RelayMode:      relayconstant.RelayModeAlphaSearch,
	}

	url, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://sub2api.example/v1/alpha/search", url)
}

func TestAdaptorInheritsNewAPIResponsesCompactSupport(t *testing.T) {
	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeSub2API,
			ChannelBaseUrl: "https://sub2api.example",
		},
		RequestURLPath: "/v1/responses/compact",
		RelayMode:      relayconstant.RelayModeResponsesCompact,
	}

	url, err := adaptor.GetRequestURL(info)

	require.NoError(t, err)
	assert.Equal(t, "https://sub2api.example/v1/responses/compact", url)
	assert.Equal(t, "sub2api", adaptor.GetChannelName())
	assert.Empty(t, adaptor.GetModelList())
}

func TestConvertClaudeRequestPreservesAdaptiveThinkingForCompatibleModel(t *testing.T) {
	adaptor := &Adaptor{}
	maxTokens := uint(8192)
	temperature := 0.2
	topP := 0.99
	request := &dto.ClaudeRequest{
		Model:        "gpt-5.6-sol",
		MaxTokens:    &maxTokens,
		Temperature:  &temperature,
		TopP:         &topP,
		Thinking:     &dto.Thinking{Type: "adaptive", Display: "summarized"},
		OutputConfig: json.RawMessage(`{"effort":"xhigh","provider_option":true}`),
		Messages: []dto.ClaudeMessage{
			{Role: "user", Content: "hello"},
		},
	}
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.6-sol",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeSub2API,
		},
	}

	converted, err := adaptor.ConvertClaudeRequest(nil, info, request)

	require.NoError(t, err)
	assert.Same(t, request, converted)
	require.NotNil(t, request.Thinking)
	assert.Equal(t, "adaptive", request.Thinking.Type)
	assert.Equal(t, "summarized", request.Thinking.Display)
	assert.JSONEq(t, `{"effort":"xhigh","provider_option":true}`, string(request.OutputConfig))
	assert.Same(t, &temperature, request.Temperature)
	assert.Same(t, &topP, request.TopP)
	assert.Equal(t, "xhigh", info.ReasoningEffort)
	assert.Equal(t, "gpt-5.6-sol", info.UpstreamModelName)
}
