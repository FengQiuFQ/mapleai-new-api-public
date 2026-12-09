package perfmetrics

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestActiveServiceStatusUsesProbesPreservesCacheAndRedactsIdentity(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	previous := model.DB
	model.DB = db
	settings := operation_setting.GetMonitorSetting()
	previousSettings := *settings
	settings.IntelligenceEnabled = true
	t.Cleanup(func() { model.DB = previous; *settings = previousSettings; require.NoError(t, conn.Close()) })
	for _, entity := range append([]any{&model.Channel{}, &model.Ability{}}, model.ChannelProbeMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(entity))
	}
	privateModel := "private-model-fixture"
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "private-provider-fixture", Key: "private-credential-fixture", Group: "public-fixture", Models: "gpt-4o-mini", TestModel: &privateModel, Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&model.Ability{ChannelId: channel.Id, Group: channel.Group, Model: channel.Models, Enabled: true}).Error)
	ctx := context.Background()
	write := func(kind string, at int64, status string) {
		run, claimed, err := model.ClaimChannelProbe(ctx, &channel, kind, at-at%60, at, model.ChannelProbeModel(&channel, kind))
		require.NoError(t, err)
		require.True(t, claimed)
		run.Status, run.FinishedAt, run.LatencyMs = status, at+1, 250
		first := int64(100)
		run.FirstTokenMs = &first
		if kind == model.ChannelProbeIntelligence {
			confidence := .96
			run.DetectionMethod, run.CandidateModel = "numeric", "gpt-4o"
			run.Confidence, run.UsedSamples = &confidence, 3
		}
		require.NoError(t, model.FinishChannelProbe(ctx, run))
	}
	write(model.ChannelProbeAvailability, 6001, "available")
	write(model.ChannelProbeAvailability, 6061, "unavailable")
	write(model.ChannelProbeIntelligence, 6001, "degraded")
	cache := .8
	base := ServiceStatus{Range: "90m", StepSeconds: 300, WindowStart: 5700, WindowEnd: 6075, Groups: []ServiceStatusGroup{{Group: "public-fixture", ServiceStatusStats: ServiceStatusStats{CacheRate: &cache}, Buckets: []ServiceStatusBucket{{Start: 6000}}}}}
	result, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6075, 0), base)
	require.NoError(t, err)
	require.Equal(t, "active_probes", result.CoverageKind)
	group := result.Groups[0]
	require.EqualValues(t, 2, group.RequestCount)
	require.EqualValues(t, 1, group.SuccessCount)
	require.EqualValues(t, 1, group.Current.RequestCount)
	require.Zero(t, group.Current.SuccessCount)
	require.Equal(t, cache, *group.CacheRate)
	require.EqualValues(t, 100, *group.P50TtftMs)
	require.Equal(t, "suspect", group.QualityStatus)
	require.Len(t, group.QualityHistory, 1)
	require.Equal(t, "gpt-4o", group.QualityHistory[0].CandidateModel)
	require.Equal(t, .96, *group.QualityHistory[0].Confidence)
	require.Empty(t, group.QualityHistory[0].TestedModel)
	encoded, err := common.Marshal(result)
	require.NoError(t, err)
	for _, private := range []string{"private-provider-fixture", "private-credential-fixture", "private-model-fixture", "channel_id", "fingerprint", "dispatch_id", "base_url"} {
		require.NotContains(t, string(encoded), private)
	}
	stale, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6200, 0), base)
	require.NoError(t, err)
	require.Zero(t, stale.Groups[0].Current.RequestCount)
	channelSettings := channel.GetOtherSettings()
	no := false
	channelSettings.ModelDetectionEnabled = &no
	channel.SetOtherSettings(channelSettings)
	require.NoError(t, db.Save(&channel).Error)
	disabled, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6075, 0), base)
	require.NoError(t, err)
	require.False(t, disabled.Groups[0].QualityEnabled)
	require.Empty(t, disabled.Groups[0].QualityHistory)
	require.True(t, disabled.Groups[0].ActiveProbeEnabled)
}
