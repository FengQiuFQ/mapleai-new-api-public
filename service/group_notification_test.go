package service

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func groupNotificationServiceFixture(t *testing.T) (model.User, model.GroupNotificationDelivery) {
	t.Helper()
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.PerfMetric{}, &model.GroupNotificationHealthMetric{}, &model.GroupNotificationPreference{}, &model.GroupNotificationSubscription{}, &model.GroupNotificationEvent{}, &model.GroupNotificationDelivery{}))
	user := model.User{Username: "group-watcher", Status: common.UserStatusEnabled, Email: "fake@example.test", Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	fingerprint, err := GroupNotificationPriceFingerprint(user.Group, "default")
	require.NoError(t, err)
	sub := model.GroupNotificationSubscription{UserID: user.Id, Group: "default", Active: true, Generation: 1, Sequence: 1, Initialized: true, PriceFingerprint: fingerprint, Availability: "unavailable"}
	require.NoError(t, db.Create(&sub).Error)
	event := model.GroupNotificationEvent{EventKey: "service-test", UserID: user.Id, SubscriptionID: sub.ID, Generation: 1, Kind: "price_changed", CreatedAt: 1000}
	require.NoError(t, db.Create(&event).Error)
	delivery := model.GroupNotificationDelivery{UserID: user.Id, EventID: event.ID, Channel: "email", State: "pending", CreatedAt: 1000, UpdatedAt: 1000}
	require.NoError(t, db.Create(&delivery).Error)
	return user, delivery
}

func TestGroupNotificationPreservesAcknowledgementAfterCancellation(t *testing.T) {
	_, delivery := groupNotificationServiceFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := RunGroupNotificationPass(ctx, 1000, func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		cancel()
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "sent", delivery.State, "a known provider acknowledgement survives worker cancellation")
}

func TestGroupNotificationConcurrentWorkersSendOneClaim(t *testing.T) {
	_, delivery := groupNotificationServiceFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	sender := func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		if calls.Add(1) != 1 {
			return nil
		}
		close(entered)
		<-release
		return nil
	}
	finished := make(chan error, 1)
	go func() { finished <- RunGroupNotificationPass(context.Background(), 1000, sender) }()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("worker exited before transport: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not enter transport")
	}
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1001, sender))
	close(release)
	require.NoError(t, <-finished)
	require.EqualValues(t, 1, calls.Load())
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "sent", delivery.State)
}

func TestGroupNotificationLateAcknowledgementAfterClaimExpiry(t *testing.T) {
	_, delivery := groupNotificationServiceFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int64
	sender := func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		if calls.Add(1) != 1 {
			return nil
		}
		close(entered)
		<-release
		return nil
	}
	finished := make(chan error, 1)
	go func() { finished <- RunGroupNotificationPass(context.Background(), 1000, sender) }()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("worker exited before transport: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not enter transport")
	}
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1121, sender))
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "unknown", delivery.State)
	close(release)
	require.NoError(t, <-finished)
	require.EqualValues(t, 1, calls.Load(), "an expired claim is never resent")
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "sent", delivery.State, "the original claim still records a definite acknowledgement")
	require.GreaterOrEqual(t, delivery.UpdatedAt, int64(1121))
}

func TestGroupNotificationPreTransportReadFailureReturnsToPending(t *testing.T) {
	_, delivery := groupNotificationServiceFixture(t)
	fixtureErr := errors.New("recipient read temporarily failed")
	var armed, failed atomic.Bool
	const callback = "fixture:group-notification-read-failure"
	require.NoError(t, model.DB.Callback().Update().After("gorm:update").Register(callback, func(tx *gorm.DB) {
		if changes, ok := tx.Statement.Dest.(map[string]any); ok && tx.Statement.Table == "group_notification_deliveries" && changes["state"] == "sending" {
			armed.Store(true)
		}
	}))
	require.NoError(t, model.DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if armed.Load() && tx.Statement.Table == "users" && failed.CompareAndSwap(false, true) {
			tx.AddError(fixtureErr)
		}
	}))
	t.Cleanup(func() {
		model.DB.Callback().Update().Remove(callback)
		model.DB.Callback().Query().Remove(callback)
	})
	calls := 0
	sender := func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		calls++
		return nil
	}
	require.ErrorIs(t, RunGroupNotificationPass(context.Background(), 1000, sender), fixtureErr)
	require.Zero(t, calls, "transport was never started")
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "pending", delivery.State)
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1121, sender))
	require.Equal(t, 1, calls, "the known unsent notification remains deliverable")
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "sent", delivery.State)
}

func TestGroupNotificationDeliveryNeverReplaysUncertainTransport(t *testing.T) {
	originalDuration := constant.NotificationLimitDurationMinute
	constant.NotificationLimitDurationMinute = 1
	t.Cleanup(func() { constant.NotificationLimitDurationMinute = originalDuration })
	for _, tc := range []struct {
		name, want string
		result     error
	}{
		{"acknowledged", "sent", nil},
		{"uncertain", "unknown", errors.New("provider response lost")},
		{"limiter rejected before transport", "pending", ErrNotificationRateLimit},
		{"known pretransport failure", "pending", ErrNotificationNotStarted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, delivery := groupNotificationServiceFixture(t)
			calls := 0
			sender := func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
				calls++
				return tc.result
			}
			require.NoError(t, RunGroupNotificationPass(context.Background(), 1000, sender))
			require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
			require.Equal(t, tc.want, delivery.State)
			require.Equal(t, 1, calls)
			require.NoError(t, RunGroupNotificationPass(context.Background(), 1001, sender))
			require.Equal(t, 1, calls, "terminal/uncertain work is not replayed and rate limits wait")
		})
	}
}

func TestGroupNotificationExpiredClaimBecomesUnknown(t *testing.T) {
	_, delivery := groupNotificationServiceFixture(t)
	require.NoError(t, model.DB.Model(&delivery).Updates(map[string]any{"state": "sending", "claim_until": 999}).Error)
	calls := 0
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1000, func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		calls++
		return nil
	}))
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "unknown", delivery.State)
	require.Zero(t, calls)
}

func TestGroupNotificationDisabledUserCancelsPendingDelivery(t *testing.T) {
	user, delivery := groupNotificationServiceFixture(t)
	require.NoError(t, model.DB.Model(&user).Update("status", common.UserStatusDisabled).Error)
	calls := 0
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1000, func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		calls++
		return nil
	}))
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "cancelled", delivery.State)
	require.Zero(t, calls)
}

func TestGroupNotificationFingerprintSeparatesPriceFromEnabledState(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	settings := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
	original := settings.GroupBillingExpr
	settings.GroupBillingExpr = map[string]map[string]string{"default": {"notification-model": `tier("all", p * 2 + c * 6)`}}
	t.Cleanup(func() { settings.GroupBillingExpr = original })
	ability := model.Ability{Group: "default", Model: "notification-model", ChannelId: 1, Enabled: true}
	require.NoError(t, db.Create(&ability).Error)
	before, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NoError(t, db.Model(&ability).Update("enabled", false).Error)
	afterPause, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.Equal(t, before, afterPause, "pausing routes is an availability change")
	settings.GroupBillingExpr["default"]["notification-model"] = `tier("all", p * 3 + c * 6)`
	afterPrice, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NotEqual(t, before, afterPrice)
}

func TestGroupNotificationUsesSavedLocaleAndPublicGroupLabel(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct{ language, title, content string }{
		{"en", "Group pricing changed", "Public group: Configured pricing changed. Review the pricing page before calling."},
		{"zh-CN", "分组价格更新", "Public group：配置价格已更新，请查看定价页面后再调用。"},
		{"zh-TW", "分組價格更新", "Public group：設定價格已更新，請先查看定價頁面再呼叫。"},
	} {
		title, content := renderGroupNotification(tc.language, "price_changed", "Public group")
		require.Equal(t, tc.title, title)
		require.Equal(t, tc.content, content)
	}
}

func TestGroupNotificationFingerprintFollowsActiveRatioAndImagePrice(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	settings := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
	originalMode, originalExpr := settings.BillingMode, settings.BillingExpr
	originalImage, originalRatios := ratio_setting.GetImageRatioCopy(), ratio_setting.ModelRatio2JSONString()
	settings.BillingMode = map[string]string{"notification-ratio": billing_setting.BillingModeRatio}
	settings.BillingExpr = map[string]string{"notification-ratio": `tier("unused", p * 999)`}
	t.Cleanup(func() {
		settings.BillingMode, settings.BillingExpr = originalMode, originalExpr
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(originalRatios))
		encoded, err := common.Marshal(originalImage)
		require.NoError(t, err)
		require.NoError(t, ratio_setting.UpdateImageRatioByJSONString(string(encoded)))
	})
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "notification-ratio", ChannelId: 1}).Error)
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"notification-ratio":1}`))
	before, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"notification-ratio":2}`))
	afterRatio, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NotEqual(t, before, afterRatio, "saved inactive expression must not mask ratio changes")
	require.NoError(t, ratio_setting.UpdateImageRatioByJSONString(`{"notification-ratio":3}`))
	afterImage, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NotEqual(t, afterRatio, afterImage)
}

func TestGroupNotificationFingerprintIncludesOnlyRoutedPluginOverrides(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	settings := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
	original := settings.PluginBillingExpr
	settings.PluginBillingExpr = map[string]string{"fixture::notification-task": `u("seconds") * 0.1`, "other::notification-task": `u("seconds") * 0.4`}
	t.Cleanup(func() { settings.PluginBillingExpr = original })
	setting := `{"task_plugin_key":"fixture"}`
	require.NoError(t, db.Create(&model.Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Key: "fixture", Setting: &setting}).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "notification-task", ChannelId: 1}).Error)
	before, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	settings.PluginBillingExpr["other::notification-task"] = `u("seconds") * 0.8`
	unrelated, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.Equal(t, before, unrelated)
	settings.PluginBillingExpr["fixture::notification-task"] = `u("seconds") * 0.2`
	after, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NotEqual(t, before, after)
}

func TestGroupNotificationFingerprintKeepsAllPluginMappedPrices(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	settings := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
	original := settings.PluginBillingExpr
	settings.PluginBillingExpr = map[string]string{"fixture::mapped-a": `u("seconds") * 0.1`, "fixture::mapped-b": `u("seconds") * 0.2`, "fixture::unrouted": `u("seconds") * 10`}
	t.Cleanup(func() { settings.PluginBillingExpr = original })
	setting := `{"task_plugin_key":"fixture"}`
	for index, mapping := range []string{`{"client":"mapped-a"}`, `{"client":"mapped-b"}`} {
		require.NoError(t, db.Create(&model.Channel{Id: index + 1, Type: constant.ChannelTypeTaskPlugin, Key: "fixture", Setting: &setting, ModelMapping: &mapping}).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "client", ChannelId: index + 1}).Error)
	}
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "unrouted", ChannelId: 99}).Error)
	before, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	settings.PluginBillingExpr["fixture::unrouted"] = `u("seconds") * 20`
	unrelated, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.Equal(t, before, unrelated)
	for range 5 {
		stable, err := GroupNotificationPriceFingerprint("default", "default")
		require.NoError(t, err)
		require.Equal(t, before, stable)
	}
	for _, mapped := range []string{"mapped-a", "mapped-b"} {
		settings.PluginBillingExpr["fixture::"+mapped] = `u("seconds") * 0.3`
		after, err := GroupNotificationPriceFingerprint("default", "default")
		require.NoError(t, err)
		require.NotEqual(t, before, after)
		before = after
	}
}

func TestGroupNotificationPreferenceCancellationSurvivesReenable(t *testing.T) {
	user, delivery := groupNotificationServiceFixture(t)
	calls := 0
	sender := func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
		calls++
		_, err := model.SaveGroupNotificationPreference(context.Background(), user.Id, map[string]any{"price_changes": false}, 1001)
		require.NoError(t, err)
		_, err = model.SaveGroupNotificationPreference(context.Background(), user.Id, map[string]any{"price_changes": true}, 1002)
		require.NoError(t, err)
		return ErrNotificationRateLimit
	}
	require.NoError(t, RunGroupNotificationPass(context.Background(), 1000, sender))
	require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
	require.Equal(t, "cancelled", delivery.State)
	require.True(t, delivery.CancelRequested)
	require.NoError(t, RunGroupNotificationPass(context.Background(), 2000, sender))
	require.Equal(t, 1, calls, "re-enabling cannot resurrect known-unsent cancelled work")
}

func TestGroupNotificationAcknowledgementRetriesOnlySettlement(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprint("committed=", committed), func(t *testing.T) {
			_, delivery := groupNotificationServiceFixture(t)
			injected := errors.New("fixture receipt write acknowledgement lost")
			var failures atomic.Int64
			const callback = "fixture:group-notification-settle"
			handler := func(tx *gorm.DB) {
				changes, ok := tx.Statement.Dest.(map[string]any)
				if ok && tx.Statement.Table == "group_notification_deliveries" && changes["state"] == "sent" && failures.Add(1) == 1 {
					tx.AddError(injected)
				}
			}
			if committed {
				require.NoError(t, model.DB.Callback().Update().After("gorm:commit_or_rollback_transaction").Register(callback, handler))
			} else {
				require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register(callback, handler))
			}
			t.Cleanup(func() { model.DB.Callback().Update().Remove(callback) })
			calls := 0
			require.NoError(t, RunGroupNotificationPass(context.Background(), 1000, func(context.Context, model.User, model.GroupNotificationDelivery, model.GroupNotificationEvent, string) error {
				calls++
				return nil
			}))
			require.Equal(t, 1, calls)
			require.GreaterOrEqual(t, failures.Load(), int64(2))
			require.NoError(t, model.DB.First(&delivery, delivery.ID).Error)
			require.Equal(t, "sent", delivery.State)
		})
	}
}

func TestGroupNotificationFingerprintUsesCanonicalBillingKeyAndGroupOverride(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	settings := config.GlobalConfig.Get("billing_setting").(*billing_setting.BillingSetting)
	originalGroups := settings.GroupBillingExpr
	originalRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		settings.GroupBillingExpr = originalGroups
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(originalRatios))
	})
	name := "qwen3-max@thinking:on@effort:high@temperature:0.2"
	canonical := "qwen3-max@effort:high@thinking:on"
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: name, ChannelId: 1}).Error)
	settings.GroupBillingExpr = map[string]map[string]string{}
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"qwen3-max@effort:high@thinking:on":1}`))
	require.Equal(t, canonical, billing_setting.ResolveBillingModelName(name))
	before, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"qwen3-max@effort:high@thinking:on":2}`))
	after, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NotEqual(t, before, after)
	settings.GroupBillingExpr = map[string]map[string]string{"default": {name: `tier("group", p * 3)`}}
	override, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"qwen3-max@effort:high@thinking:on":4}`))
	unchanged, err := GroupNotificationPriceFingerprint("default", "default")
	require.NoError(t, err)
	require.Equal(t, override, unchanged)
}

func TestGroupNotificationAvailabilityUsesMinuteEvidence(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.PerfMetric{}, &model.GroupNotificationHealthMetric{}))
	require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "minute-evidence", ChannelId: 1, Enabled: true}).Error)
	const now = int64(45000) // 12:30, inside a default hourly storage bucket.
	require.NoError(t, db.Create(&model.PerfMetric{ModelName: "minute-evidence", Group: "default", BucketTs: 12 * 3600, RequestCount: 100, SuccessCount: 100}).Error)
	state, err := groupNotificationAvailability(context.Background(), "default", now)
	require.NoError(t, err)
	require.Equal(t, "unknown", state, "coarse counters do not become minute evidence")
	require.NoError(t, model.UpsertGroupNotificationHealthMetric(context.Background(), &model.GroupNotificationHealthMetric{GroupName: "default", MinuteTs: now - 60, SourceID: "fixture", RequestCount: 5}))
	state, err = groupNotificationAvailability(context.Background(), "default", now)
	require.NoError(t, err)
	require.Equal(t, "unavailable", state)
	require.NoError(t, db.Model(&model.GroupNotificationHealthMetric{}).Where("group_name = ?", "default").Update("success_count", 5).Error)
	state, err = groupNotificationAvailability(context.Background(), "default", now)
	require.NoError(t, err)
	require.Equal(t, "available", state)
}

func TestGroupNotificationHybridHealthPrefersTrafficAndFallsBackWhenIdle(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	for _, entity := range append([]any{&model.GroupNotificationHealthMetric{}}, model.ChannelProbeMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(entity))
	}
	settings := operation_setting.GetMonitorSetting()
	previous := *settings
	settings.ActiveMonitorEnabled, settings.AutoTestChannelMinutes = true, 2
	t.Cleanup(func() { *settings = previous })
	ctx := context.Background()
	const now = int64(45000)
	channel := model.Channel{Type: 1, Key: "hybrid-health-fixture", Group: "hybrid-health-fixture", Models: "gpt-6.1-sol", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&model.Ability{Group: channel.Group, Model: channel.Models, ChannelId: channel.Id, Enabled: true}).Error)
	run, claimed, err := model.ClaimChannelProbe(ctx, &channel, model.ChannelProbeAvailability, now-60, now-60, channel.Models)
	require.NoError(t, err)
	require.True(t, claimed)
	run.Status, run.FinishedAt = "available", now-59
	require.NoError(t, model.FinishChannelProbe(ctx, run))
	state, observedAt, err := groupTenantAvailabilityEvidence(ctx, 0, channel.Group, now, 120)
	require.NoError(t, err)
	require.Equal(t, "available", state)
	require.EqualValues(t, now-60, observedAt)
	require.NoError(t, model.UpsertGroupNotificationHealthMetric(ctx, &model.GroupNotificationHealthMetric{GroupName: channel.Group, MinuteTs: now - 60, SourceID: "hybrid-health-fixture", RequestCount: 1}))
	state, observedAt, err = groupTenantAvailabilityEvidence(ctx, 0, channel.Group, now, 120)
	require.NoError(t, err)
	require.Equal(t, "available", state, "a real successful probe establishes that the group is not entirely unavailable")
	require.EqualValues(t, now-60, observedAt)
	state, _, err = groupTenantAvailabilityEvidence(ctx, 9, channel.Group, now, 120)
	require.NoError(t, err)
	require.Equal(t, "available", state, "another tenant's failed traffic is excluded")
	state, observedAt, err = groupTenantAvailabilityEvidence(ctx, 0, channel.Group, now+61, 120)
	require.NoError(t, err)
	require.Equal(t, "available", state, "idle groups resume using the latest fresh probe")
	require.EqualValues(t, now-60, observedAt)
}

func TestGroupNotificationManualChannelRecoveryClearsOnlyItsAutomaticHide(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	previousOptions := common.OptionMap
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() { common.OptionMap = previousOptions })
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.SystemTask{}))
	old := config.GlobalConfig.ExportAllConfigs()["group_catalog.auto_hidden"]
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.auto_hidden": old}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.auto_hidden": `{"0:recovered":true,"0:unrelated":true,"9:recovered":true}`}))
	require.NoError(t, ResetChannelGroupVisibility(&model.Channel{Group: "recovered"}))
	require.False(t, system_setting.IsGroupAutomaticallyHidden("0:recovered"))
	require.True(t, system_setting.IsGroupAutomaticallyHidden("0:unrelated"))
	require.True(t, system_setting.IsGroupAutomaticallyHidden("9:recovered"))
	require.NoError(t, ResetChannelGroupVisibility(&model.Channel{Group: "recovered"}))
}
