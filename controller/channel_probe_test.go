package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/modelfingerprint"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelProbeParentCancellationDoesNotDisableTheChannel(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":0.1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios)) })
	service.InitHttpClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "cancel-fixture", Name: "Cancellation fixture", BaseURL: &server.URL, Group: "default", Models: "gpt-4o-mini", Status: common.ChannelStatusEnabled}
	require.NoError(t, model.DB.Create(&channel).Error)
	run := &model.ChannelProbeRun{Kind: model.ChannelProbeAvailability, ModelName: channel.Models}
	probeChannel(ctx, &channel, user.Id, string(constant.EndpointTypeOpenAI), true, run)
	require.ErrorIs(t, ctx.Err(), context.Canceled, "the request must reach the HTTP fixture")
	require.Equal(t, "inconclusive", run.Status, "reason=%s", run.Reason)
	require.Equal(t, "probe_cancelled", run.Reason)
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, channel.Id).Error)
	require.Equal(t, common.ChannelStatusEnabled, stored.Status)
	require.Positive(t, run.FinishedAt)
}

func TestChannelProbeAvailabilityUsesCatalogFallbackAndBoundsFailures(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	oldRatios := ratio_setting.ModelRatio2JSONString()
	oldDisable, oldCache := common.AutomaticDisableChannelEnabled, common.MemoryCacheEnabled
	common.AutomaticDisableChannelEnabled, common.MemoryCacheEnabled = true, false
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.MemoryCacheEnabled = oldDisable, oldCache
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldRatios))
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":0.1,"gpt-4o":0.1,"gpt-4":0.1,"gpt-3.5-turbo":0.1}`))
	service.InitHttpClient()
	for _, tc := range []struct {
		name, models, healthy, test, wantStatus, wantModel string
		requests                                           int
	}{
		{"stale test model", "gpt-4o-mini", "gpt-4o-mini", "removed-model", "available", "gpt-4o-mini", 1},
		{"partial model failure", "gpt-4o-mini,gpt-4o", "gpt-4o", "gpt-4o-mini", "available", "gpt-4o", 2},
		{"complete failure", "gpt-4o-mini,gpt-4o", "", "gpt-4o-mini", "unavailable", "gpt-4o", 2},
		{"incomplete coverage", "gpt-4o-mini,gpt-4o,gpt-4,gpt-3.5-turbo", "", "gpt-4o-mini", "inconclusive", "", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 4)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model string `json:"model"`
				}
				if err := common.DecodeJson(r.Body, &body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				requests <- body.Model
				if body.Model != tc.healthy {
					w.WriteHeader(http.StatusServiceUnavailable)
					fmt.Fprint(w, `{"error":{"code":"model_not_found","message":"No available channel for this model"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"probe\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\ndata: {\"id\":\"probe\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Key: "fallback-fixture", BaseURL: &server.URL, Group: "default", Models: tc.models, TestModel: &tc.test, Status: common.ChannelStatusEnabled}
			require.NoError(t, model.DB.Create(channel).Error)
			run := &model.ChannelProbeRun{Kind: model.ChannelProbeAvailability, ModelName: tc.test}
			probeChannel(context.Background(), channel, user.Id, string(constant.EndpointTypeOpenAI), true, run)
			require.Equal(t, tc.wantStatus, run.Status, "reason=%s", run.Reason)
			require.Equal(t, tc.requests, run.ProbeRequests)
			require.Len(t, requests, tc.requests)
			if tc.wantModel != "" {
				require.Equal(t, tc.wantModel, run.ModelName)
			}
			var stored model.Channel
			require.NoError(t, model.DB.First(&stored, channel.Id).Error)
			require.Equal(t, common.ChannelStatusEnabled, stored.Status, "a bounded model check never immediately disables the route")
		})
	}
}

func TestChannelProbeSummaryUsesPartialRankingsWithoutInventingConfidence(t *testing.T) {
	for _, tc := range []struct {
		name, status, reason, candidate string
		samples                         int
		want                            channelTestSummary
	}{
		{"match", "inconclusive", "partial_ranking", "gpt-6.2-sol", 1, channelTestSummary{Tested: 1, Succeeded: 1}},
		{"mismatch", "inconclusive", "partial_ranking", "gpt-6.1-astra", 1, channelTestSummary{Tested: 1, Failed: 1}},
		{"empty", "inconclusive", "invalid_sample", "", 0, channelTestSummary{Tested: 1, Failed: 1}},
		{"cancelled", "inconclusive", "probe_cancelled", "", 0, channelTestSummary{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := &model.ChannelProbeRun{Kind: model.ChannelProbeIntelligence, ModelName: "gpt-6.1-sol", Status: tc.status, Reason: tc.reason, CandidateModel: tc.candidate, UsedSamples: tc.samples, ReferenceVersion: modelfingerprint.ReferenceVersion}
			require.Equal(t, tc.want, summarizeChannelProbe(run))
			require.Nil(t, run.Confidence)
		})
	}
}

func TestChannelProbeRetriesAutomaticDisableAndRecoversOnlyTestedKey(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	preserveGroupCatalog(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	previousEnable, previousDisable, previousCache := common.AutomaticEnableChannelEnabled, common.AutomaticDisableChannelEnabled, common.MemoryCacheEnabled
	common.AutomaticEnableChannelEnabled, common.AutomaticDisableChannelEnabled, common.MemoryCacheEnabled = true, false, false
	t.Cleanup(func() {
		common.AutomaticEnableChannelEnabled, common.AutomaticDisableChannelEnabled, common.MemoryCacheEnabled = previousEnable, previousDisable, previousCache
	})
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":0.1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios)) })
	settings := operation_setting.GetMonitorSetting()
	previousSettings := *settings
	settings.AutoTestChannelMinutes = 2
	t.Cleanup(func() { *settings = previousSettings })
	service.InitHttpClient()
	for _, entity := range append([]any{&model.Channel{}, &model.Ability{}, &model.SystemTask{}}, model.ChannelProbeMigrationModels()...) {
		require.NoError(t, model.DB.AutoMigrate(entity))
	}
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	for _, tc := range []struct {
		name, code, reason string
		status             int
		multi              bool
	}{
		{"disabled", "GROUP_DISABLED", "channel_disabled", http.StatusForbidden, false},
		{"unavailable", "UNAVAILABLE", "provider_unavailable", http.StatusServiceUnavailable, false},
		{"credential", "invalid_api_key", "credential_error", http.StatusUnauthorized, false},
		{"account", "insufficient_balance", "provider_unavailable", http.StatusPaymentRequired, false},
		{"limited", "rate_limit_exceeded", "rate_limited", http.StatusTooManyRequests, false},
		{"rotation", "UNAVAILABLE", "provider_unavailable", http.StatusServiceUnavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := requests.Add(1)
				wantKey := "recovery-fixture"
				if tc.multi && attempt == 1 {
					wantKey = "failed-recovery-fixture"
				}
				if r.Header.Get("Authorization") != "Bearer "+wantKey {
					t.Error("recovery probe used a manually disabled key")
				}
				if attempt == 1 {
					w.WriteHeader(tc.status)
					fmt.Fprintf(w, `{"error":{"message":"temporary fixture outage https://fixture.invalid/?key=private-fixture","type":"server_error","code":%q}}`, tc.code)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			channel := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "recovery-fixture", Name: "Recovery fixture", BaseURL: &server.URL, Group: "default", Models: "gpt-4o-mini", Status: common.ChannelStatusAutoDisabled, TestTime: 1, ResponseTime: 1234}
			if tc.multi {
				channel.Key = "manual-fixture\nfailed-recovery-fixture\nrecovery-fixture"
				channel.ChannelInfo = model.ChannelInfo{IsMultiKey: true, MultiKeyMode: constant.MultiKeyModePolling, MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled, 1: common.ChannelStatusAutoDisabled, 2: common.ChannelStatusAutoDisabled}}
				_, _, keyErr := channel.GetNextEnabledKey()
				require.NotNil(t, keyErr, "ordinary requests must keep rejecting disabled keys")
			}
			require.NoError(t, model.DB.Create(&channel).Error)
			require.NoError(t, model.DB.Create(&model.Ability{Group: "default", Model: channel.Models, ChannelId: channel.Id, Enabled: false}).Error)
			for attempt := range 2 {
				needed, err := channelNeedsAvailabilityProbe(context.Background(), &channel, common.GetTimestamp(), 120)
				require.NoError(t, err)
				require.True(t, needed, "automatic disable never removes recovery probes")
				run, claimed, err := model.ClaimChannelProbe(context.Background(), &channel, model.ChannelProbeAvailability, int64(6000+attempt*120), common.GetTimestamp(), channel.Models)
				require.NoError(t, err)
				require.True(t, claimed)
				probeChannel(context.Background(), &channel, user.Id, string(constant.EndpointTypeOpenAI), true, run)
				require.EqualValues(t, attempt+1, requests.Load(), "each cycle must reach the actual HTTP endpoint")
				require.NoError(t, model.FinishChannelProbe(context.Background(), run))
				var stored model.Channel
				require.NoError(t, model.DB.First(&stored, channel.Id).Error)
				require.GreaterOrEqual(t, stored.TestTime, run.FinishedAt)
				if attempt == 0 {
					require.Equal(t, "unavailable", run.Status)
					require.Equal(t, tc.reason, run.Reason)
					var saved model.ChannelProbeRun
					require.NoError(t, model.DB.First(&saved, run.ID).Error)
					require.Equal(t, tc.reason, saved.Reason, "only the fixed category is persisted")
					require.Equal(t, common.ChannelStatusAutoDisabled, stored.Status)
					require.EqualValues(t, 1234, stored.ResponseTime, "a failed probe preserves the last successful latency")
				} else {
					require.Equal(t, "available", run.Status)
					require.Equal(t, common.ChannelStatusEnabled, stored.Status)
					var ability model.Ability
					require.NoError(t, model.DB.Where("channel_id = ?", channel.Id).First(&ability).Error)
					require.True(t, ability.Enabled)
					if tc.multi {
						require.Equal(t, common.ChannelStatusManuallyDisabled, stored.ChannelInfo.MultiKeyStatusList[0])
						require.Equal(t, common.ChannelStatusAutoDisabled, stored.ChannelInfo.MultiKeyStatusList[1])
						require.NotContains(t, stored.ChannelInfo.MultiKeyStatusList, 2)
					}
				}
			}
		})
	}
}

func TestChannelProbeDrivesTenMinuteHideAndTwoMinuteRecoveryWithoutTraffic(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	preserveGroupCatalog(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	settings := operation_setting.GetMonitorSetting()
	previous := *settings
	settings.ActiveMonitorEnabled = true
	settings.AutoTestChannelMinutes = 2
	t.Cleanup(func() { *settings = previous })
	previousDisable, previousEnable, previousCache := common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled, common.MemoryCacheEnabled
	common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled, common.MemoryCacheEnabled = true, true, false
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, common.AutomaticEnableChannelEnabled, common.MemoryCacheEnabled = previousDisable, previousEnable, previousCache
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{}`, "group_catalog.auto_hidden": `{}`}))
	db := model.DB
	for _, entity := range append([]any{&model.Channel{}, &model.Ability{}, &model.SubsiteGroupConfig{}, &model.SystemTask{}, &model.GroupNotificationHealthMetric{}}, model.ChannelProbeMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(entity))
	}
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "visibility-fixture", Name: "Availability", Group: "default", Models: "fixture-model", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "fixture-model", ChannelId: channel.Id, Enabled: true}).Error)
	ctx := context.Background()
	anchor := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC).Unix()
	write := func(at int64, status string) {
		run, claimed, err := model.ClaimChannelProbe(ctx, &channel, model.ChannelProbeAvailability, at-at%60, at, channel.Models)
		require.NoError(t, err)
		require.True(t, claimed)
		run.Status, run.FinishedAt = status, at
		require.NoError(t, model.FinishChannelProbe(ctx, run))
		if status == "unavailable" {
			require.NoError(t, service.ApplyChannelProbeFailure(ctx, &channel, at))
		} else if service.ShouldEnableChannel(nil, channel.Status) {
			service.EnableProbedChannel(&channel, channel.Key)
		}
		require.NoError(t, db.First(&channel, channel.Id).Error)
	}
	for elapsed := int64(0); elapsed <= 600; elapsed += 30 {
		if elapsed%120 == 0 {
			write(anchor+elapsed, "unavailable")
		}
		require.NoError(t, service.RefreshGroupVisibility(ctx, anchor+elapsed))
		require.Equal(t, elapsed < 600, service.IsGroupPubliclyVisible("default"))
	}
	require.Equal(t, common.ChannelStatusAutoDisabled, channel.Status)
	var ability model.Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&ability).Error)
	require.False(t, ability.Enabled, "the failed route is excluded from actual request selection")
	require.NoError(t, service.RefreshGroupVisibility(ctx, anchor+720))
	require.False(t, service.IsGroupPubliclyVisible("default"), "a gap preserves hiding and interrupts a recovery streak")
	for elapsed := int64(0); elapsed <= 120; elapsed += 30 {
		if elapsed%120 == 0 {
			write(anchor+750+elapsed, "available")
		}
		require.NoError(t, service.RefreshGroupVisibility(ctx, anchor+750+elapsed))
		require.Equal(t, elapsed < 120, system_setting.IsGroupAutomaticallyHidden("0:default"))
	}
	require.True(t, service.IsGroupPubliclyVisible("default"))
	require.Equal(t, common.ChannelStatusEnabled, channel.Status)
	require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&ability).Error)
	require.True(t, ability.Enabled)
}

func TestChannelProbeDisabledRoutesAreHiddenWithoutInventingFailedSamples(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	preserveGroupCatalog(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	settings := operation_setting.GetMonitorSetting()
	previous := *settings
	settings.ActiveMonitorEnabled = true
	t.Cleanup(func() { *settings = previous })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{}`, "group_catalog.auto_hidden": `{}`}))
	db := model.DB
	for _, entity := range append([]any{&model.Channel{}, &model.Ability{}, &model.SubsiteGroupConfig{}, &model.GroupNotificationHealthMetric{}}, model.ChannelProbeMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(entity))
	}
	channels := []model.Channel{
		{Type: 1, Group: "default", Models: "fixture", Key: "enabled-fixture", Status: common.ChannelStatusEnabled},
		{Type: 1, Group: "vip", Models: "fixture", Key: "disabled-fixture", Status: common.ChannelStatusManuallyDisabled},
	}
	require.NoError(t, db.Create(&channels).Error)
	require.NoError(t, db.Create(&[]model.Ability{
		{Group: "default", Model: "fixture", ChannelId: channels[0].Id, Enabled: true},
		// Even a stale enabled ability must not expose a manually disabled channel.
		{Group: "vip", Model: "fixture", ChannelId: channels[1].Id, Enabled: true},
	}).Error)
	ctx := context.Background()
	state, _, err := model.GroupProbeEvidence(ctx, 0, "default", 6000)
	require.NoError(t, err)
	require.Equal(t, "unknown", state)
	require.False(t, model.ChannelProbeEnabled(&channels[1], model.ChannelProbeAvailability))
	require.NoError(t, service.RefreshGroupVisibility(ctx, 6000))
	require.True(t, service.IsGroupPubliclyVisible("default"), "an enabled route with no samples remains available for selection")
	require.False(t, service.IsGroupPubliclyVisible("vip"), "manual disabling also hides the public group")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/user/self/groups", nil)
	GetUserGroups(c)
	var response struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Contains(t, response.Data, "default")
	require.NotContains(t, response.Data, "vip")
	var samples int64
	require.NoError(t, db.Model(&model.ChannelProbeRun{}).Count(&samples).Error)
	require.Zero(t, samples, "configuration hiding must not fabricate a failed probe")
}

func TestAvailabilityProbeIntervalFollowsAdministratorSetting(t *testing.T) {
	settings := operation_setting.GetMonitorSetting()
	previous := *settings
	t.Cleanup(func() { *settings = previous })
	for _, tc := range []struct {
		minutes float64
		want    time.Duration
	}{
		{0, 2 * time.Minute},
		{2, 2 * time.Minute},
		{5, 5 * time.Minute},
	} {
		settings.AutoTestChannelMinutes = tc.minutes
		require.Equal(t, tc.want, (channelProbeHandler{kind: model.ChannelProbeAvailability}).Interval())
		require.Equal(t, time.Minute, (channelProbeHandler{kind: model.ChannelProbeIntelligence}).Interval())
	}
}

func TestChannelProbeResponseRequiresSuccessfulTerminalAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, body, answer string
		complete           bool
	}{
		{"chat", `{"choices":[{"message":{"content":"OK"},"finish_reason":"stop"}]}`, "OK", true},
		{"chat stream", "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\ndata: [DONE]\n", "OK", true},
		{"responses", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"content\":[{\"type\":\"output_text\",\"text\":\"OK\"}]}]}}\n", "OK", true},
		{"responses outer completion", `{"type":"response.completed","response":{"output":[{"content":[{"type":"output_text","text":"OK"}]}]}}`, "OK", true},
		{"claude", "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"OK\"}}\n\ndata: {\"type\":\"message_stop\"}\n", "OK", true},
		{"gemini", `{"candidates":[{"content":{"parts":[{"text":"hidden reasoning","thought":true},{"text":"OK"}]},"finishReason":"STOP"}]}`, "OK", true},
		{"truncated", "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n", "partial", false},
		{"disconnected", "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n", "partial", false},
		{"failed", `{"status":"failed","output":[]}`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer, complete := channelProbeAnswer([]byte(tc.body))
			require.Equal(t, tc.answer, answer)
			require.Equal(t, tc.complete, complete)
		})
	}
}

func TestChannelProbeResponseLimitCancelsWhileStreaming(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorder := &channelProbeResponseRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	_, err := recorder.WriteString(strings.Repeat("x", 128<<10))
	require.NoError(t, err)
	_, err = recorder.Write([]byte("overflow"))
	require.Error(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.Equal(t, 128<<10, recorder.Body.Len())
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	recorder = &channelProbeResponseRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel, limit: 4 << 20}
	_, err = recorder.WriteString(strings.Repeat("x", 256<<10))
	require.NoError(t, err, "a valid numeric SSE sample can exceed the tiny availability-probe cap")
	_, err = recorder.WriteString(strings.Repeat("x", 4<<20))
	require.Error(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.Equal(t, 256<<10, recorder.Body.Len())
}

func TestChannelProbeUsesTrafficForBusyGroupsAndStillChecksIdleAndDisabledRoutes(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.GroupNotificationHealthMetric{}))
	ctx := context.Background()
	const now = int64(6100)
	channel := &model.Channel{Group: "hybrid-fixture", Status: common.ChannelStatusEnabled}
	needed, err := channelNeedsAvailabilityProbe(ctx, channel, now, 120)
	require.NoError(t, err)
	require.True(t, needed)
	row := model.GroupNotificationHealthMetric{GroupName: channel.Group, MinuteTs: 6060, SourceID: "hybrid-fixture", RequestCount: 1, SuccessCount: 0}
	require.NoError(t, model.UpsertGroupNotificationHealthMetric(ctx, &row))
	needed, err = channelNeedsAvailabilityProbe(ctx, channel, now, 120)
	require.NoError(t, err)
	require.True(t, needed, "failures on one model must not suppress checks of healthy alternatives")
	requests, successes, err := perfmetrics.QueryGroupNotificationTenantHealthWindow(ctx, 0, channel.Group, now, 120)
	require.NoError(t, err)
	require.EqualValues(t, 1, requests)
	require.Zero(t, successes)
	channel.SubsiteID = 9
	needed, err = channelNeedsAvailabilityProbe(ctx, channel, now, 120)
	require.NoError(t, err)
	require.True(t, needed, "another tenant's traffic never suppresses a check")
	channel.SubsiteID, channel.Group = 0, "hybrid-fixture,idle-fixture"
	needed, err = channelNeedsAvailabilityProbe(ctx, channel, now, 120)
	require.NoError(t, err)
	require.True(t, needed, "an idle sibling group still needs its automatic check")
	channel.Group, channel.Status = "hybrid-fixture", common.ChannelStatusAutoDisabled
	needed, err = channelNeedsAvailabilityProbe(ctx, channel, now, 120)
	require.NoError(t, err)
	require.True(t, needed, "traffic on another route does not suppress recovery")
	channel.Status = common.ChannelStatusEnabled
	needed, err = channelNeedsAvailabilityProbe(ctx, channel, 6241, 120)
	require.NoError(t, err)
	require.True(t, needed, "idle checks resume when the recent traffic window expires")
}

func TestChannelProbeUsesNativeProtocolAndConfiguredTestModel(t *testing.T) {
	require.Equal(t, time.Minute, (channelProbeHandler{kind: model.ChannelProbeIntelligence}).Interval())
	for _, tc := range []struct {
		channelType int
		name        string
		endpoint    constant.EndpointType
		text        bool
	}{
		{constant.ChannelTypeOpenAI, "gpt-5.2-codex", constant.EndpointTypeOpenAIResponse, true},
		{constant.ChannelTypeAnthropic, "claude-sonnet", constant.EndpointTypeAnthropic, true},
		{constant.ChannelTypeGemini, "gemini-pro", constant.EndpointTypeGemini, true},
		{constant.ChannelTypeOpenAI, "gpt-image-1", constant.EndpointTypeImageGeneration, false},
		{constant.ChannelTypeOpenAI, "text-embedding-3-small", constant.EndpointTypeEmbeddings, false},
		{constant.ChannelTypeOpenAI, "rerank-v3", constant.EndpointTypeJinaRerank, false},
	} {
		channel := &model.Channel{Type: tc.channelType, Models: tc.name, TestModel: &tc.name}
		name, endpoint, text := channelProbeTarget(channel, model.ChannelProbeAvailability)
		require.Equal(t, tc.name, name)
		require.Equal(t, string(tc.endpoint), endpoint)
		require.Equal(t, tc.text, text)
	}
	req := &dto.OpenAIResponsesRequest{Model: "fixture"}
	applyChannelProbeRequest(req, &channelProbeRequest{Prompt: "fixture question", MaxTokens: 8192})
	require.Contains(t, string(req.Input), "fixture question")
	require.EqualValues(t, 8192, *req.MaxOutputTokens)
}

func TestChannelProbePreservesConfiguredResponseTimeThreshold(t *testing.T) {
	previous := common.AutomaticDisableChannelEnabled
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled = previous })
	common.AutomaticDisableChannelEnabled = true
	require.Nil(t, channelTestResponseTimeError(10000, 0))
	require.Nil(t, channelTestResponseTimeError(1000, 1000))
	err := channelTestResponseTimeError(1001, 1000)
	require.NotNil(t, err)
	require.Equal(t, types.ErrorCodeChannelResponseTimeExceeded, err.GetErrorCode())
	common.AutomaticDisableChannelEnabled = false
	require.Nil(t, channelTestResponseTimeError(1001, 1000))
}

func TestChannelProbeAdminControlsSeparateDetectionFromPublicVisibility(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	preserveGroupCatalog(t)
	previousRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"hidden":1,"unchecked":1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios)) })
	settings := operation_setting.GetMonitorSetting()
	previous := *settings
	settings.ActiveMonitorEnabled = true
	t.Cleanup(func() { *settings = previous })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_catalog.entries":     `{"hidden":{"hidden":true},"unchecked":{}}`,
		"group_catalog.auto_hidden": `{"0:hidden":true,"0:unchecked":true}`,
	}))
	channel := &model.Channel{Group: "hidden,unchecked", Status: common.ChannelStatusEnabled, Models: "gpt-4o", OtherSettings: `{"model_detection_enabled":false}`}
	require.Equal(t, []string{"hidden", "unchecked"}, model.ChannelProbeGroups(channel, model.ChannelProbeAvailability))
	require.Empty(t, model.ChannelProbeGroups(channel, model.ChannelProbeIntelligence))
	require.False(t, service.IsGroupPubliclyVisible("hidden"), "manual hiding takes precedence even when probes are off")
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.SubsiteGroupConfig{}, &model.GroupNotificationHealthMetric{}))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_catalog.entries": `{"hidden":{"hidden":false},"unchecked":{}}`,
	}))
	require.NoError(t, service.RefreshGroupVisibility(context.Background(), 6000))
	require.False(t, service.IsGroupPubliclyVisible("hidden"), "missing routes stay hidden without being labelled failed")
	channel.OtherSettings = `{"availability_probe_enabled":false}`
	require.NoError(t, model.DB.Create(channel).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "hidden", Model: "gpt-4o", ChannelId: channel.Id, Enabled: true}).Error)
	require.NoError(t, service.RefreshGroupVisibility(context.Background(), 6030))
	require.True(t, service.IsGroupPubliclyVisible("hidden"), "disabled probing does not hide a route that is actually enabled")
	state, _, err := model.GroupProbeEvidence(context.Background(), 0, "hidden", 6000)
	require.NoError(t, err)
	require.Equal(t, "disabled", state)
}

func TestChannelProbeSendsRealAdapterRequestsWithMappingAndMeasuresFirstToken(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	previousRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios)) })
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"gpt-4o-mini":0.1}`))
	service.InitHttpClient()
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}))
	require.NoError(t, model.LOG_DB.AutoMigrate(&model.Log{}))
	for _, tc := range []struct {
		endpoint    string
		chunks      int
		interrupted bool
	}{
		{string(constant.EndpointTypeOpenAI), 1, false},
		{string(constant.EndpointTypeOpenAIResponse), 1, false},
		{string(constant.EndpointTypeOpenAI), 2500, false},
		{string(constant.EndpointTypeOpenAI), 1, true},
	} {
		endpoint := tc.endpoint
		t.Run(fmt.Sprintf("%s/%d", endpoint, tc.chunks), func(t *testing.T) {
			requests := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := common.DecodeJson(r.Body, &body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				require.Equal(t, "fixture-mapped-model", body["model"])
				require.Equal(t, "Bearer probe-fixture-key", r.Header.Get("Authorization"))
				requests <- r.URL.Path
				w.Header().Set("Content-Type", "text/event-stream")
				if endpoint == string(constant.EndpointTypeOpenAI) {
					for range tc.chunks {
						fmt.Fprint(w, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"OK\"}}]}\n\n")
					}
					if tc.interrupted {
						w.(http.Flusher).Flush()
						return
					}
					fmt.Fprint(w, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n")
				} else {
					fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"OK\",\"output_index\":0,\"content_index\":0}\n\nevent: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_fixture\",\"object\":\"response\",\"status\":\"completed\",\"output\":[{\"id\":\"msg_fixture\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"OK\"}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2}}}\n\n")
				}
				w.(http.Flusher).Flush()
			}))
			defer server.Close()
			mapping := `{"gpt-4o-mini":"fixture-mapped-model"}`
			channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "Probe fixture", Key: "probe-fixture-key", BaseURL: &server.URL, Group: "default", Models: "gpt-4o-mini", ModelMapping: &mapping}
			require.NoError(t, model.DB.Create(channel).Error)
			result := testChannelWithProbe(context.Background(), channel, user.Id, "gpt-4o-mini", endpoint, true, &channelProbeRequest{Prompt: "Reply with only OK.", MaxTokens: 8192})
			if tc.interrupted {
				require.NotNil(t, result.newAPIError, "a relay-generated DONE does not prove upstream completion")
				return
			}
			require.NoError(t, result.localErr)
			require.Nil(t, result.newAPIError)
			answer, complete := channelProbeAnswer(result.response)
			require.True(t, complete)
			require.Equal(t, strings.Repeat("OK", tc.chunks), answer)
			if tc.chunks > 1 {
				require.Greater(t, len(result.response), 128<<10, "long fingerprint streams must survive both recording and bounded readback")
			}
			require.NotNil(t, result.firstTokenMs)
			require.GreaterOrEqual(t, *result.firstTokenMs, int64(0))
			select {
			case path := <-requests:
				if endpoint == string(constant.EndpointTypeOpenAI) {
					require.Equal(t, "/v1/chat/completions", path)
				} else {
					require.Equal(t, "/v1/responses", path)
				}
			default:
				t.Fatal("probe did not reach the real local HTTP server")
			}
		})
	}
}
