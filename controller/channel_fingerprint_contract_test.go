package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func TestChannelProbeFingerprintDoesNotInheritShortHealthCheckLimits(t *testing.T) {
	for _, endpoint := range []constant.EndpointType{constant.EndpointTypeOpenAI, constant.EndpointTypeOpenAIResponse} {
		t.Run(string(endpoint), func(t *testing.T) {
			request := buildTestRequest("gpt-6.2-sol", string(endpoint), &model.Channel{}, true)
			applyChannelProbeRequest(request, &channelProbeRequest{Prompt: "numeric fingerprint fixture"})
			switch request := request.(type) {
			case *dto.GeneralOpenAIRequest:
				require.Nil(t, request.MaxTokens)
				require.Nil(t, request.MaxCompletionTokens)
				require.Equal(t, "numeric fingerprint fixture", request.Messages[0].Content)
			case *dto.OpenAIResponsesRequest:
				require.Nil(t, request.MaxOutputTokens)
				var input []map[string]string
				require.NoError(t, common.Unmarshal(request.Input, &input))
				require.Equal(t, "numeric fingerprint fixture", input[0]["content"])
				require.JSONEq(t, "false", string(request.Store))
			}
		})
	}
}

func TestChannelProbeFingerprintMatchesReferenceWireContract(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	service.InitHttpClient()
	previous := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-6.2-sol":0.1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previous)) })
	challenges, err := lmfpd.GenerateChallenges(1)
	require.NoError(t, err)
	challenge := challenges[0]
	raw, err := os.ReadFile("../pkg/modelfingerprint/testdata/dubias-gpt-samples.json")
	require.NoError(t, err)
	var samples map[string][]lmfpd.Output
	require.NoError(t, common.Unmarshal(raw, &samples))
	answer := samples["gpt-6.2-sol"][0].Text
	for _, tc := range []struct {
		endpoint constant.EndpointType
		api      lmfpd.API
		mapped   bool
	}{
		{constant.EndpointTypeOpenAI, lmfpd.APIChatCompletions, false},
		{constant.EndpointTypeOpenAIResponse, lmfpd.APIResponses, false},
		{constant.EndpointTypeOpenAI, lmfpd.APIChatCompletions, true},
		{constant.EndpointTypeOpenAIResponse, lmfpd.APIResponses, true},
	} {
		t.Run(fmt.Sprintf("%s/mapped=%t", tc.endpoint, tc.mapped), func(t *testing.T) {
			type requestCapture struct {
				body                        map[string]any
				method, path, authorization string
			}
			captured := make(chan requestCapture, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if common.DecodeJson(r.Body, &body) != nil {
					w.WriteHeader(400)
					return
				}
				captured <- requestCapture{body: body, method: r.Method, path: r.URL.Path, authorization: r.Header.Get("Authorization")}
				w.Header().Set("Content-Type", "text/event-stream")
				if tc.api == lmfpd.APIChatCompletions {
					frame, _ := common.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": answer}}}})
					fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":350,\"completion_tokens\":650,\"total_tokens\":1000}}\n\ndata: [DONE]\n\n", frame)
				} else {
					frame, _ := common.Marshal(map[string]any{"type": "response.completed", "response": map[string]any{"id": "resp_fixture", "object": "response", "status": "completed", "output": []any{map[string]any{"id": "msg_fixture", "type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": answer}}}}, "usage": map[string]int{"input_tokens": 350, "output_tokens": 650, "total_tokens": 1000}}})
					fmt.Fprintf(w, "event: response.completed\ndata: %s\n\n", frame)
				}
			}))
			defer server.Close()
			channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "Fingerprint fixture", Key: "wire-fixture", BaseURL: &server.URL, Group: "default", Models: "gpt-6.2-sol"}
			mappedModel := channel.Models
			if tc.mapped {
				mappedModel = "gpt-6.2-sol-route"
				mapping := `{"gpt-6.2-sol":"gpt-6.2-sol-route"}`
				channel.ModelMapping = &mapping
			}
			require.NoError(t, model.DB.Create(channel).Error)
			got, err := (channelFingerprintCaller{channel: channel, userID: user.Id, endpoint: string(tc.endpoint)}).Call(context.Background(), channel.Models, challenge.Prompt, 0)
			require.NoError(t, err)
			require.Equal(t, answer, got)
			expected, err := lmfpd.BuildRequest(lmfpd.DetectConfig{BaseURL: server.URL, APIKey: channel.Key, Model: mappedModel, API: tc.api}, challenge.Prompt)
			require.NoError(t, err)
			select {
			case request := <-captured:
				want, _ := common.Marshal(expected.Body)
				actual, _ := common.Marshal(request.body)
				require.JSONEq(t, string(want), string(actual))
				require.Equal(t, http.MethodPost, request.method)
				require.Equal(t, strings.TrimPrefix(expected.URL, server.URL), request.path)
				require.Equal(t, "Bearer "+channel.Key, request.authorization)
			default:
				t.Fatal("fingerprint did not reach HTTP transport")
			}
		})
	}
}
