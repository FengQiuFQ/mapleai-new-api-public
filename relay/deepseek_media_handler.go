package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/requestplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func PrepareDeepSeekMediaBilling(c *gin.Context, info *relaycommon.RelayInfo, request *dto.DeepSeekToolsRequest) *types.NewAPIError {
	price, err := helper.DeepSeekMediaPriceHelper(c, info, request)
	if err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if apiErr := service.PreConsumeBilling(c, price.QuotaToPreConsume, info); apiErr != nil {
		return apiErr
	}
	info.FinalPreConsumedQuota = info.Billing.GetPreConsumedQuota()
	return nil
}

// DeepSeekMediaHelper forwards the native media endpoints with the selected
// channel's credentials and settles only validated, provider-confirmed units.
func DeepSeekMediaHelper(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	info.InitChannelMeta(c)
	if info.ChannelType != constant.ChannelTypeDeepSeek && info.ChannelType != constant.ChannelTypeNewAPI && info.ChannelType != constant.ChannelTypeSub2API {
		return types.NewErrorWithStatusCode(errors.New("channel does not support this media endpoint"), types.ErrorCodeInvalidRequest, http.StatusNotFound)
	}
	request, ok := info.Request.(*dto.DeepSeekToolsRequest)
	if !ok || request.MediaKind == "" {
		return types.NewError(errors.New("invalid media request"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}
	var body io.Reader
	var closer io.Closer
	bodySize := int64(-1)
	if request.MediaKind == "tts" {
		data, apiErr := requestplugin.Outbound(c, info, request.RawBody)
		if apiErr != nil {
			return apiErr
		}
		if len(info.ParamOverride) > 0 {
			var err error
			data, err = relaycommon.ApplyParamOverrideWithRelayInfo(data, info)
			if err != nil {
				return newAPIErrorFromParamOverride(err)
			}
		}
		characters, err := helper.DeepSeekTTSCharacters(data)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		request.EstimatedUnits = float64(characters)
		if apiErr := requestplugin.Egress(c, info, data); apiErr != nil {
			return apiErr
		}
		if info.BillingRequestInput == nil {
			info.BillingRequestInput = &billingexpr.RequestInput{}
		}
		info.BillingRequestInput.Body = append([]byte(nil), data...)
		body = bytes.NewReader(data)
		bodySize = int64(len(data))
	} else {
		if len(info.ParamOverride) != 0 {
			return types.NewErrorWithStatusCode(errors.New("JSON parameter overrides do not apply to multipart media uploads"), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
		}
		reader, err := storage.NewReader()
		if err != nil {
			return types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
		}
		body, closer = reader, reader
		bodySize = storage.Size()
	}
	if closer != nil {
		defer closer.Close()
	}
	// A retry may select a different group's expression. A TTS override may
	// change the actual text. Both changes must be reserved before submission.
	if apiErr := PrepareDeepSeekMediaBilling(c, info, request); apiErr != nil {
		return apiErr
	}
	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(errors.New("invalid media adapter"), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)
	requestURL := relaycommon.GetFullRequestURL(strings.TrimRight(info.ChannelBaseUrl, "/"), c.Request.URL.Path, info.ChannelType)
	timeout := 12 * time.Minute
	ctx := c.Request.Context()
	if request.MediaKind == "tts" {
		timeout = 32 * time.Minute
	} else {
		if err := ctx.Err(); err != nil {
			return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
		}
		ctx = context.WithoutCancel(ctx)
		if request.MediaKind == "ocr" {
			timeout = 200 * time.Second
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, body)
	if err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	upstream.ContentLength = bodySize
	if err = adaptor.SetupRequestHeader(c, &upstream.Header, info); err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	upstream.Header.Set("Content-Type", c.GetHeader("Content-Type"))
	upstream.Header.Set("Accept", "application/json, audio/*")
	if err = channel.ApplyHeaderOverride(info, c, upstream); err != nil {
		return types.NewError(err, types.ErrorCodeChannelHeaderOverrideInvalid, types.ErrOptionWithSkipRetry())
	}
	response, err := channel.DoRequestWithTimeout(c, upstream, info, timeout)
	if err != nil {
		// Transport failures may follow accepted paid work. Never replay an
		// ambiguous submission onto another channel.
		return types.NewError(err, types.ErrorCodeDoRequestFailed, types.ErrOptionWithSkipRetry())
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return service.RelayErrorHandler(ctx, response, false)
	}
	if request.MediaKind == "tts" && strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "audio/") {
		info.IsStream = true
		buffer := make([]byte, 32<<10)
		var writeBudget helper.StreamWriteBudget
		hasAudio := false
		for {
			n, readErr := response.Body.Read(buffer)
			if n > 0 {
				if !hasAudio {
					c.Header("Content-Type", response.Header.Get("Content-Type"))
					if response.ContentLength >= 0 {
						c.Header("Content-Length", strconv.FormatInt(response.ContentLength, 10))
					}
				}
				hasAudio = true
				_ = http.NewResponseController(c.Writer).SetWriteDeadline(writeBudget.Deadline(time.Now(), n))
				if _, writeErr := c.Writer.Write(buffer[:n]); writeErr != nil {
					cancel()
					break
				}
				c.Writer.Flush()
			}
			if readErr == io.EOF {
				break
			}
			if c.Request.Context().Err() != nil {
				break
			}
			if readErr != nil {
				return types.NewError(readErr, types.ErrorCodeReadResponseBodyFailed, types.ErrOptionWithSkipRetry())
			}
		}
		if !hasAudio {
			return types.NewError(errors.New("upstream returned no audio"), types.ErrorCodeBadResponseBody, types.ErrOptionWithSkipRetry())
		}
	} else {
		limit := int64(64 << 20)
		if request.MediaKind == "asr" {
			limit = 4 << 20
		}
		data, err := readDeepSeekMediaJSON(c, info, response.Body, limit, request.MediaKind == "ocr")
		if err != nil || int64(len(data)) > limit || !ojson.ValidBytes(data) {
			return types.NewError(errors.New("invalid upstream media response"), types.ErrorCodeBadResponseBody, types.ErrOptionWithSkipRetry())
		}
		if value := ojson.GetBytes(data, "error"); value.Exists() && value.Raw != "null" {
			response.Body = io.NopCloser(bytes.NewReader(data))
			response.StatusCode = http.StatusBadGateway
			apiErr := service.RelayErrorHandler(ctx, response, false)
			types.ErrOptionWithSkipRetry()(apiErr)
			return apiErr
		}
		switch request.MediaKind {
		case "asr":
			milliseconds := ojson.GetBytes(data, "duration_ms")
			if ojson.GetBytes(data, "text").Type != ojson.String || milliseconds.Type != ojson.Number || milliseconds.Num <= 0 || math.IsNaN(milliseconds.Num) || math.IsInf(milliseconds.Num, 0) {
				return types.NewError(errors.New("invalid measured ASR duration"), types.ErrorCodeBadResponseBody, types.ErrOptionWithSkipRetry())
			}
			request.EstimatedUnits = math.Ceil(milliseconds.Num / 1000)
		case "ocr":
			pages := ojson.GetBytes(data, "page_count")
			if pages.Type != ojson.Number || pages.Num < 1 || pages.Num > 1<<53 || math.Trunc(pages.Num) != pages.Num {
				return types.NewError(errors.New("invalid measured OCR page count"), types.ErrorCodeBadResponseBody, types.ErrOptionWithSkipRetry())
			}
			request.EstimatedUnits = pages.Num
		default:
			return types.NewError(errors.New("upstream returned no audio"), types.ErrorCodeBadResponseBody, types.ErrOptionWithSkipRetry())
		}
		service.IOCopyBytesGracefully(c, response, data)
	}
	if err := service.SettleMediaUsage(c, info, request.MediaUsageKey, request.EstimatedUnits); err != nil {
		// Work was delivered. A pending settlement must retain its reservation
		// and must not trigger another paid upstream submission or a refund.
		logger.LogError(c, common.LogText("error settling billing: %s", err.Error()))
	}
	return nil
}

// OCR emits JSON whitespace as a keepalive while processing. Flush that
// prefix immediately, then validate the bounded result before delivering it.
// Recognition continues after a downstream disconnect so paid work settles.
func readDeepSeekMediaJSON(c *gin.Context, info *relaycommon.RelayInfo, reader io.Reader, limit int64, whitespaceKeepalive bool) ([]byte, error) {
	if !whitespaceKeepalive {
		return io.ReadAll(io.LimitReader(reader, limit+1))
	}
	var result bytes.Buffer
	buffer := make([]byte, 32<<10)
	started, clientGone := false, false
	var writeBudget helper.StreamWriteBudget
	for {
		n, readErr := reader.Read(buffer)
		data := buffer[:n]
		if !started {
			prefix := 0
			for prefix < n && strings.ContainsRune(" \t\r\n", rune(data[prefix])) {
				prefix++
			}
			if prefix > 0 && !clientGone {
				info.IsStream = true
				c.Header("Content-Type", "application/json")
				c.Header("X-Accel-Buffering", "no")
				_ = http.NewResponseController(c.Writer).SetWriteDeadline(writeBudget.Deadline(time.Now(), prefix))
				if _, err := c.Writer.Write(data[:prefix]); err != nil {
					clientGone = true
				} else {
					c.Writer.Flush()
				}
			}
			data = data[prefix:]
			started = len(data) > 0
		}
		if int64(result.Len()+len(data)) > limit {
			return nil, errors.New("upstream media response exceeds size limit")
		}
		_, _ = result.Write(data)
		if readErr == io.EOF {
			return result.Bytes(), nil
		}
		if readErr != nil {
			return nil, readErr
		}
	}
}
