package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

const tokenCountResponseLimit = 1 << 20

// NativeTokenCount forwards a utility request through the selected channel's
// own authentication and transport. It never invokes generation, reserves a
// wallet charge, or substitutes a locally estimated count for an upstream result.
func NativeTokenCount(c *gin.Context, format types.RelayFormat) *types.NewAPIError {
	info := relaycommon.GenRelayInfoOpenAI(c, &dto.BaseRequest{})
	info.RelayFormat = format
	info.IsClaudeBetaQuery = c.Query("beta") == "true"
	info.InitChannelMeta(c)
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	upstreamFormat := format
	bridgeClaudeCount := format == types.RelayFormatClaude && (info.ChannelType == constant.ChannelTypeOpenAI || info.ChannelType == constant.ChannelTypeCodex)
	if bridgeClaudeCount {
		upstreamFormat = types.RelayFormatOpenAIResponses
	}
	requestURL, countField := nativeTokenCountURL(info, upstreamFormat)
	if requestURL == "" {
		return types.NewErrorWithStatusCode(errors.New("The token counting endpoint is not supported for this protocol"), types.ErrorCodeInvalidRequest, http.StatusNotFound, types.ErrOptionWithSkipRetry())
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	body, err := storage.Bytes()
	if err != nil {
		return types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
	}
	if !ojson.ValidBytes(body) {
		return types.NewErrorWithStatusCode(errors.New("invalid JSON request body"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if err := middleware.ValidateRelayRequestFields(body); err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if format == types.RelayFormatGemini {
		if envelope := ojson.GetBytes(body, "generateContentRequest"); envelope.Exists() {
			modelName := ojson.GetBytes(body, "generateContentRequest.model")
			if !envelope.IsObject() || modelName.Type != ojson.String || strings.TrimPrefix(modelName.String(), "models/") != info.OriginModelName {
				return types.NewErrorWithStatusCode(errors.New("generateContentRequest.model must match the requested model"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			body, err = ojson.SetBytes(body, "generateContentRequest.model", "models/"+info.UpstreamModelName)
			if err != nil {
				return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}
		}
	}
	if format != types.RelayFormatGemini && info.IsModelMapped {
		body, err = ojson.SetBytes(body, "model", info.UpstreamModelName)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
	}
	if bridgeClaudeCount {
		var request dto.ClaudeRequest
		if err := common.Unmarshal(body, &request); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		request.Model = info.UpstreamModelName
		converted, err := service.ConvertRequest(c, info, types.RelayFormatOpenAIResponses, &request)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeConvertRequestFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		encoded, err := common.Marshal(converted.Value)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		// The counting API accepts the input context, not generation options.
		// Reuse the existing direct protocol converter for messages and tools.
		countRequest := map[string]any{"model": info.UpstreamModelName}
		for _, key := range []string{"instructions", "input", "tools", "tool_choice"} {
			if value := ojson.GetBytes(encoded, key); value.Exists() {
				countRequest[key] = common.RawMessage(value.Raw)
			}
		}
		body, err = common.Marshal(countRequest)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
	}
	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(errors.New("invalid token counting adapter"), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Minute)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, bytes.NewReader(body))
	if err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	if err := adaptor.SetupRequestHeader(c, &request.Header, info); err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	if err := channel.ApplyHeaderOverride(info, c, request); err != nil {
		return types.NewError(err, types.ErrorCodeChannelHeaderOverrideInvalid, types.ErrOptionWithSkipRetry())
	}
	response, err := channel.DoRequest(c, request, info)
	if err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	defer service.CloseResponseBodyGracefully(response)
	responseBody, err := io.ReadAll(io.LimitReader(response.Body, tokenCountResponseLimit+1))
	if err != nil || len(responseBody) > tokenCountResponseLimit {
		return types.NewErrorWithStatusCode(errors.New("invalid token counting response"), types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
	}
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusNotFound {
			return types.NewErrorWithStatusCode(errors.New("The token counting endpoint is not supported for this protocol"), types.ErrorCodeInvalidRequest, http.StatusNotFound, types.ErrOptionWithSkipRetry())
		}
		_ = response.Body.Close()
		response.Body = io.NopCloser(bytes.NewReader(responseBody))
		return service.RelayErrorHandler(ctx, response, false)
	}
	count := ojson.GetBytes(responseBody, countField)
	if !ojson.ValidBytes(responseBody) || count.Type != ojson.Number || count.Num < 0 || math.IsInf(count.Num, 0) || math.Trunc(count.Num) != count.Num {
		return types.NewErrorWithStatusCode(errors.New("invalid token counting response"), types.ErrorCodeBadResponseBody, http.StatusBadGateway, types.ErrOptionWithSkipRetry())
	}
	switch format {
	case types.RelayFormatClaude:
		c.JSON(http.StatusOK, gin.H{"input_tokens": count.Num})
	case types.RelayFormatOpenAIResponses:
		c.JSON(http.StatusOK, gin.H{"object": "response.input_tokens", "input_tokens": count.Num})
	case types.RelayFormatGemini:
		c.JSON(http.StatusOK, gin.H{"totalTokens": count.Num})
	}
	return nil
}

func nativeTokenCountURL(info *relaycommon.RelayInfo, format types.RelayFormat) (string, string) {
	var path, countField string
	channelType := info.ChannelType
	aggregator := channelType == constant.ChannelTypeNewAPI || channelType == constant.ChannelTypeSub2API
	switch format {
	case types.RelayFormatClaude:
		if !aggregator && channelType != constant.ChannelTypeAnthropic {
			return "", ""
		}
		path, countField = "/v1/messages/count_tokens", "input_tokens"
		if info.IsClaudeBetaQuery || info.ChannelOtherSettings.ClaudeBetaQuery {
			path += "?beta=true"
		}
	case types.RelayFormatOpenAIResponses:
		if !aggregator && channelType != constant.ChannelTypeOpenAI && channelType != constant.ChannelTypeCodex {
			return "", ""
		}
		path, countField = "/v1/responses/input_tokens", "input_tokens"
		if channelType == constant.ChannelTypeCodex {
			path = "/backend-api/codex/responses/input_tokens"
		}
	case types.RelayFormatGemini:
		if !aggregator && channelType != constant.ChannelTypeGemini {
			return "", ""
		}
		version := "v1beta"
		if channelType == constant.ChannelTypeGemini {
			version = model_setting.GetGeminiVersionSetting(info.UpstreamModelName)
		} else if strings.HasPrefix(info.RequestURLPath, "/v1/models/") {
			version = "v1"
		}
		requestURL, err := relaycommon.BuildGeminiModelActionURL(info.ChannelBaseUrl, version, info.UpstreamModelName, "countTokens", false)
		if err != nil {
			return "", ""
		}
		return requestURL, "totalTokens"
	default:
		return "", ""
	}
	return relaycommon.GetFullRequestURL(strings.TrimRight(info.ChannelBaseUrl, "/"), path, channelType), countField
}
