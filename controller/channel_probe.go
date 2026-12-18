package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/modelfingerprint"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/samber/lo"
)

type channelProbeRequest struct {
	Prompt        string
	MaxTokens     uint
	RecoveryCycle int64
}

type channelProbeResponseRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	limit  int
}

func (w *channelProbeResponseRecorder) Write(data []byte) (int, error) {
	limit := w.limit
	if limit <= 0 {
		limit = 128 << 10
	}
	if w.Body.Len()+len(data) > limit {
		w.cancel()
		return 0, errors.New("probe response exceeded limit")
	}
	return w.ResponseRecorder.Write(data)
}

func (w *channelProbeResponseRecorder) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

func applyChannelProbeRequest(request dto.Request, probe *channelProbeRequest) {
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		req.Messages = []dto.Message{{Role: "user", Content: probe.Prompt}}
		if probe.MaxTokens == 0 {
			req.MaxTokens, req.MaxCompletionTokens = nil, nil
		} else if req.MaxCompletionTokens != nil || strings.HasPrefix(req.Model, "gpt-5") {
			req.MaxTokens, req.MaxCompletionTokens = nil, lo.ToPtr(probe.MaxTokens)
		} else {
			req.MaxTokens = lo.ToPtr(probe.MaxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		input, _ := common.Marshal([]map[string]string{{"role": "user", "content": probe.Prompt}})
		req.Input = input
		req.MaxOutputTokens = lo.ToPtr(probe.MaxTokens)
		if probe.MaxTokens == 0 {
			req.MaxOutputTokens = nil
			req.Store = []byte("false")
		}
	case *dto.ClaudeRequest:
		req.Messages = []dto.ClaudeMessage{{Role: "user", Content: probe.Prompt}}
		req.MaxTokens = lo.ToPtr(probe.MaxTokens)
		if probe.MaxTokens == 0 {
			req.MaxTokens = lo.ToPtr(uint(8192))
		}
	case *dto.GeminiChatRequest:
		req.Contents = []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: probe.Prompt}}}}
		req.GenerationConfig.MaxOutputTokens = lo.ToPtr(probe.MaxTokens)
		if probe.MaxTokens == 0 {
			req.GenerationConfig.MaxOutputTokens = nil
		}
	}
}

// Use the channel's configured test model and protocol/conversion rules. A
// Responses-only route must not be marked down by a Chat Completions probe.
func channelProbeTarget(channel *model.Channel, kind string) (string, string, bool) {
	name := model.ChannelProbeModel(channel, kind)
	if name == "" {
		return "", "", false
	}
	endpoint := ""
	settings := channel.GetOtherSettings()
	if settings.AdvancedCustom != nil {
		endpoints := settings.AdvancedCustom.SupportedEndpointTypesForModel(name)
		if len(endpoints) > 0 {
			endpoint = string(endpoints[0])
		}
	}
	if endpoint == "" {
		lower := strings.ToLower(name)
		if strings.Contains(lower, "rerank") {
			endpoint = string(constant.EndpointTypeJinaRerank)
		} else if strings.Contains(lower, "embedding") || strings.HasPrefix(name, "m3e") || strings.Contains(lower, "bge-") || strings.Contains(lower, "embed") || channel.Type == constant.ChannelTypeMokaAI {
			endpoint = string(constant.EndpointTypeEmbeddings)
		}
		if plugin, bound := service.PluginOfChannel(channel); bound && plugin.Meta.HasProviderPart() {
			path := "/v1/chat/completions"
			if endpoint != "" {
				if info, ok := common.GetDefaultEndpointInfo(constant.EndpointType(endpoint)); ok {
					path = info.Path
				}
			}
			if native, ok := providerTestEndpoint(plugin.Meta, settings.PluginRoutes, path, name); ok {
				endpoint = string(native)
			} else if endpoint == "" {
				endpoint = string(constant.EndpointTypeOpenAI)
			}
		}
	}
	if endpoint == "" {
		endpoints := common.GetEndpointTypesByChannelType(channel.Type, name)
		if len(endpoints) > 0 {
			endpoint = string(endpoints[0])
		}
		if strings.Contains(strings.ToLower(name), "codex") || strings.HasPrefix(name, "gpt-5") || channel.Type == constant.ChannelTypeCodex {
			endpoint = string(constant.EndpointTypeOpenAIResponse)
		}
	}
	request := buildTestRequest(name, endpoint, channel, true)
	switch request.(type) {
	case *dto.GeneralOpenAIRequest, *dto.OpenAIResponsesRequest, *dto.ClaudeRequest, *dto.GeminiChatRequest:
		return name, endpoint, true
	default:
		return name, endpoint, false
	}
}

type channelProbeHandler struct{ kind string }

func (h channelProbeHandler) Type() string { return "channel_probe_" + h.kind }
func (h channelProbeHandler) Enabled() bool {
	settings := operation_setting.GetMonitorSetting()
	return settings.ActiveMonitorEnabled && (h.kind == model.ChannelProbeAvailability || settings.IntelligenceEnabled)
}

// Cadence is measured from dispatch, not completion. Durable per-channel slots
// deduplicate restarts while the task lease prevents overlapping cycles.
func (h channelProbeHandler) Interval() time.Duration {
	if h.kind == model.ChannelProbeIntelligence {
		return time.Minute
	}
	return time.Duration(operation_setting.GetChannelProbeIntervalSeconds()) * time.Second
}
func (h channelProbeHandler) ScheduleFromStart() bool { return true }
func (h channelProbeHandler) ScheduleAligned() bool   { return h.kind == model.ChannelProbeIntelligence }
func (h channelProbeHandler) NewPayload() any         { return nil }
func (h channelProbeHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	userID, err := resolveChannelTestUserID(nil)
	if err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	var channels []*model.Channel
	if err := model.DB.WithContext(ctx).Order("id").Find(&channels).Error; err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	availabilityInterval := operation_setting.GetChannelProbeIntervalSeconds()
	concurrency := operation_setting.GetMonitorSetting().ChannelTestConcurrency
	if h.kind == model.ChannelProbeAvailability {
		// Keep availability network fan-out bounded independently of cadence.
		concurrency = min(max(concurrency, len(channels)), 128)
	}
	if h.kind == model.ChannelProbeIntelligence {
		concurrency = min(concurrency, 4)
	}
	now := common.GetTimestamp()
	var storageErr error
	var storageErrors = make(chan error, len(channels))
	summary := runChannelTestWorkers(ctx, channels, concurrency, func(ctx context.Context, channel *model.Channel) channelTestSummary {
		if !model.ChannelProbeEnabled(channel, h.kind) {
			return channelTestSummary{}
		}
		now := common.GetTimestamp()
		interval := availabilityInterval
		if h.kind == model.ChannelProbeIntelligence {
			interval = model.ChannelIntelligenceIntervalSeconds(channel)
		}
		slot := now - now%interval
		if h.kind == model.ChannelProbeIntelligence {
			slot = model.ChannelIntelligenceProbeSlot(channel, now)
		}
		if h.kind == model.ChannelProbeAvailability {
			needed, err := channelNeedsAvailabilityProbe(ctx, channel, now, interval)
			if err != nil {
				storageErrors <- err
				return channelTestSummary{}
			} else if !needed {
				return channelTestSummary{}
			}
		}
		name, endpoint, textModel := channelProbeTarget(channel, h.kind)
		run, claimed, err := model.ClaimChannelProbe(ctx, channel, h.kind, slot, now, name)
		if err != nil {
			storageErrors <- err
			return channelTestSummary{}
		}
		if !claimed {
			return channelTestSummary{}
		}
		probeChannel(ctx, channel, userID, endpoint, textModel, run)
		// Persist the final outcome even when a cancelled task stops probing.
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := model.FinishChannelProbe(finishCtx, run); err != nil {
			storageErrors <- err
		} else if h.kind == model.ChannelProbeAvailability && run.Status == "unavailable" {
			if err := service.ApplyChannelProbeFailure(ctx, channel, run.FinishedAt); err != nil {
				storageErrors <- err
			}
		}
		if h.kind == model.ChannelProbeIntelligence && run.Status == "inconclusive" && run.Reason != "partial_ranking" {
			common.SysLog(fmt.Sprintf("model identification unfinished: channel_id=%d reason=%s samples=%d requests=%d", channel.Id, run.Reason, run.UsedSamples, run.ProbeRequests))
		}
		return summarizeChannelProbe(run)
	}, nil)
	close(storageErrors)
	for err := range storageErrors {
		storageErr = errors.Join(storageErr, err)
	}
	if storageErr == nil && ctx.Err() != nil {
		storageErr = ctx.Err()
	}
	if storageErr == nil {
		storageErr = model.CleanupChannelProbes(ctx, now-31*24*3600)
	}
	if storageErr == nil && h.kind == model.ChannelProbeAvailability {
		storageErr = service.RefreshGroupVisibility(ctx, common.GetTimestamp())
	}
	status := model.SystemTaskStatusSucceeded
	if storageErr != nil {
		status = model.SystemTaskStatusFailed
	}
	finishSystemTaskHandler(task, runnerID, status, summary, storageErr)
}

func summarizeChannelProbe(run *model.ChannelProbeRun) channelTestSummary {
	if run.Reason == "probe_cancelled" {
		return channelTestSummary{}
	}
	result := channelTestSummary{Tested: 1}
	succeeded := run.Status == "available" || run.Status == "healthy"
	if run.Kind == model.ChannelProbeIntelligence && run.Reason == "partial_ranking" && run.UsedSamples > 0 {
		succeeded = modelfingerprint.ModelMeetsRequest(run.ModelName, run.CandidateModel)
	}
	if succeeded {
		result.Succeeded = 1
	} else {
		result.Failed = 1
	}
	return result
}

// Recent eligible traffic supplies the public group's health. Idle groups and
// auto-disabled routes still need probes, including recovery checks.
func channelNeedsAvailabilityProbe(ctx context.Context, channel *model.Channel, now, interval int64) (bool, error) {
	if channel.Status != common.ChannelStatusEnabled {
		return true, nil
	}
	for _, group := range model.ChannelProbeGroups(channel, model.ChannelProbeAvailability) {
		requests, successes, err := perfmetrics.QueryGroupNotificationTenantHealthWindow(ctx, channel.SubsiteID, group, now, interval)
		if err != nil || requests == 0 || successes == 0 {
			return true, err
		}
	}
	return false, nil
}

func probeChannel(ctx context.Context, channel *model.Channel, userID int, endpoint string, textModel bool, run *model.ChannelProbeRun) {
	run.Status, run.Reason = "inconclusive", "probe_failed"
	defer func() { run.FinishedAt = common.GetTimestamp() }()
	if !textModel && run.Kind == model.ChannelProbeIntelligence {
		run.Status, run.Reason = "unsupported", "text_model_required"
		return
	}
	if run.Kind == model.ChannelProbeIntelligence {
		probeChannelFingerprint(ctx, channel, userID, endpoint, run)
		return
	}
	attempt, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	started := time.Now()
	candidates := model.ChannelAvailabilityProbeModels(channel)
	if len(candidates) == 0 {
		run.Status, run.Reason = "unsupported", "probe_not_supported"
		return
	}
	// The healthy path still makes one request. After a model-specific failure,
	// try bounded alternatives, rotating them between scheduled cycles.
	if len(candidates) > 2 {
		start := int(run.Slot / operation_setting.GetChannelProbeIntervalSeconds() % int64(len(candidates)-1))
		alternatives := append(slices.Clone(candidates[1+start:]), candidates[1:1+start]...)
		candidates = append([]string{candidates[0]}, alternatives...)
	}
	var result testResult
	var lastAttemptStarted time.Time
	for _, candidate := range candidates[:min(3, len(candidates))] {
		if attempt.Err() != nil {
			break
		}
		snapshot := *channel
		snapshot.TestModel = &candidate
		_, endpoint, textModel = channelProbeTarget(&snapshot, model.ChannelProbeAvailability)
		run.ModelName = candidate
		run.ProbeRequests++
		modelCtx := attempt
		modelCancel := func() {}
		if len(candidates) > 1 {
			modelCtx, modelCancel = context.WithTimeout(attempt, 45*time.Second/time.Duration(min(3, len(candidates))))
		}
		lastAttemptStarted = time.Now()
		result = testChannelWithProbe(modelCtx, channel, userID, candidate, endpoint, textModel, &channelProbeRequest{Prompt: "Reply with only OK.", MaxTokens: 1024, RecoveryCycle: run.Slot / operation_setting.GetChannelProbeIntervalSeconds()})
		modelCancel()
		if result.localErr == nil && result.newAPIError == nil {
			if answer, complete := channelProbeAnswer(result.response); !textModel || (complete && answer != "") {
				break
			}
			result.newAPIError = types.NewErrorWithStatusCode(errors.New("incomplete probe response"), types.ErrorCodeBadResponseBody, 502)
		}
	}
	run.LatencyMs, run.FirstTokenMs = time.Since(started).Milliseconds(), result.firstTokenMs
	if result.localErr == nil && result.newAPIError == nil && !lastAttemptStarted.IsZero() {
		run.LatencyMs = time.Since(lastAttemptStarted).Milliseconds()
	}
	parentCancelled := ctx.Err() != nil
	if parentCancelled && (result.localErr != nil || result.newAPIError != nil) {
		run.Status, run.Reason = "inconclusive", "probe_cancelled"
		return
	}
	if run.Kind == model.ChannelProbeAvailability && !service.ShouldDisableChannel(result.newAPIError) {
		if responseTimeError := channelTestResponseTimeError(run.LatencyMs, int64(common.ChannelDisableThreshold*1000)); responseTimeError != nil {
			result.newAPIError, run.Reason = responseTimeError, "response_time_exceeded"
		}
	}
	if result.localErr != nil || result.newAPIError != nil || (attempt.Err() != nil && !parentCancelled) {
		if result.newAPIError != nil && run.Reason == "probe_failed" {
			run.Reason = channelProbeFailureReason(result.newAPIError)
		}
		if run.Kind == model.ChannelProbeAvailability {
			run.Status = "unavailable"
			if result.localErr != nil && result.newAPIError == nil {
				run.Status, run.Reason = "unsupported", "probe_not_supported"
			}
			if run.ProbeRequests < len(candidates) {
				run.Status, run.Reason = "inconclusive", "partial_model_failure"
			} else if run.Reason == "probe_not_supported" {
				run.Status = "unsupported"
			}
		}
		if errors.Is(attempt.Err(), context.DeadlineExceeded) {
			run.Reason = "probe_timeout"
		}
		return
	}
	if run.Kind == model.ChannelProbeAvailability {
		if textModel {
			answer, complete := channelProbeAnswer(result.response)
			if !complete || answer == "" {
				run.Status, run.Reason = "unavailable", "incomplete_response"
				if parentCancelled {
					run.Status, run.Reason = "inconclusive", "probe_cancelled"
				}
				return
			}
		}
		run.Status, run.Reason = "available", ""
		if result.context != nil && !model.HasChannelQualityPause(channel) && service.ShouldEnableChannel(nil, channel.Status) {
			service.EnableProbedChannel(channel, common.GetContextKeyString(result.context, constant.ContextKeyChannelKey))
		}
		if current, err := model.GetChannelById(channel.Id, true); err == nil && current.Status == common.ChannelStatusEnabled && model.ChannelProbeIdentity(current) == run.Fingerprint {
			service.MapleResetChannelCircuit(channel.Id)
		}
		return
	}
}

// Store only stable categories from the relay error policy, never provider text.
func channelProbeFailureReason(err *types.NewAPIError) string {
	switch strings.ToLower(string(err.GetErrorCode())) {
	case string(types.ErrorCodeChannelNoAvailableKey), "group_disabled", "channel_disabled":
		return "channel_disabled"
	case string(types.ErrorCodeChannelInvalidKey):
		return "credential_error"
	}
	switch service.MapleClassifyRelayError(err).Code {
	case service.MapleErrRateLimited:
		return "rate_limited"
	case service.MapleErrUpstreamTimeout:
		return "probe_timeout"
	case service.MapleErrUpstreamUnavailable:
		if err.StatusCode == 401 || err.StatusCode == 403 || err.StatusCode == 407 {
			return "credential_error"
		}
		return "provider_unavailable"
	case service.MapleErrOverloaded, service.MapleErrUpstreamError:
		return "provider_unavailable"
	case service.MapleErrInvalidRequest, service.MapleErrModelNotFound, service.MapleErrRequestTooLarge:
		return "probe_not_supported"
	}
	return "probe_failed"
}

type channelFingerprintCaller struct {
	channel  *model.Channel
	userID   int
	endpoint string
}

func (caller channelFingerprintCaller) Call(ctx context.Context, name, prompt string, maxTokens int) (string, error) {
	attempt, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	// Context setup can normalize channel settings. Each parallel sample gets
	// its own value, while credential rotation continues through existing locks.
	channel := *caller.channel
	result := testChannelWithProbe(attempt, &channel, caller.userID, name, caller.endpoint, true, &channelProbeRequest{Prompt: prompt, MaxTokens: uint(maxTokens)})
	if result.newAPIError != nil {
		status := result.newAPIError.StatusCode
		if result.httpStatus != 0 {
			status = result.httpStatus
		}
		if status == 400 || status == 401 || status == 403 || status == 404 {
			return "", modelfingerprint.ErrPermanentRequest
		}
		if status == 429 {
			return "", modelfingerprint.ErrRateLimited
		}
		return "", errors.New("fingerprint request failed")
	}
	if result.localErr != nil || attempt.Err() != nil {
		return "", errors.New("fingerprint request failed")
	}
	answer, complete := channelProbeAnswer(result.response)
	if !complete || strings.TrimSpace(answer) == "" || len(answer) > 64<<10 {
		return "", modelfingerprint.ErrIncompleteResponse
	}
	return answer, nil
}

func probeChannelFingerprint(ctx context.Context, channel *model.Channel, userID int, endpoint string, run *model.ChannelProbeRun) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if _, publicBrand := model.PublicModelVendor(run.ModelName); publicBrand && slices.Contains(channel.GetModels(), run.ModelName) {
		run.PublicModelName = run.ModelName
	}
	started := time.Now()
	result, err := modelfingerprint.Detect(ctx, channelFingerprintCaller{channel: channel, userID: userID, endpoint: endpoint}, run.ModelName)
	run.LatencyMs = time.Since(started).Milliseconds()
	run.Status, run.Reason, run.DetectionMethod = result.Status, result.Reason, result.Method
	run.CandidateModel, run.Confidence, run.LowConfidence = result.CandidateModel, result.Confidence, result.LowConfidence
	run.UsedSamples, run.ProbeRequests = result.UsedSamples, result.Requests
	run.BehaviorModel, run.BehaviorSimilarity = result.BehaviorModel, result.BehaviorSimilarity
	run.ReferenceVersion = modelfingerprint.ReferenceVersion
	if err != nil && run.Reason == "" {
		run.Status, run.Reason = "inconclusive", "probe_failed"
	}
}
