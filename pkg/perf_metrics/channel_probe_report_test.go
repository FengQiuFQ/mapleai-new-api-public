package perfmetrics

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestActiveServiceStatusUsesProbesPreservesCacheAndRedactsIdentity(t *testing.T) {
	dialect := os.Getenv("TEST_SECURITY_DIALECT")
	var driver gorm.Dialector = sqlite.Open(":memory:")
	switch dialect {
	case "mysql":
		require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
		driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case "postgres":
		require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
		driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
	default:
		dialect = "sqlite"
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "probe_report_"}})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	previous, previousType := model.DB, common.MainDatabaseType()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	settings := operation_setting.GetMonitorSetting()
	previousSettings := *settings
	settings.IntelligenceEnabled = true
	settings.AutoTestChannelMinutes = 5
	previousCatalog := config.GlobalConfig.ExportAllConfigs()["group_catalog.entries"]
	t.Cleanup(func() {
		model.DB = previous
		common.SetMainDatabaseType(previousType)
		*settings = previousSettings
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": previousCatalog}))
		require.NoError(t, conn.Close())
	})
	for _, entity := range append([]any{&model.Channel{}, &model.Ability{}}, model.ChannelProbeMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(entity))
		t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(entity)) })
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
		first := int64(1237)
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
	write(model.ChannelProbeIntelligence, 2101, "degraded")
	write(model.ChannelProbeIntelligence, 6001, "inconclusive")
	cache := .8
	base := ServiceStatus{Range: "90m", StepSeconds: 300, WindowStart: 5700, WindowEnd: 6075, Groups: []ServiceStatusGroup{{Group: "public-fixture", ServiceStatusStats: ServiceStatusStats{CacheRate: &cache}, Buckets: []ServiceStatusBucket{{Start: 6000}}}}}
	result, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6075, 0), base)
	require.NoError(t, err)
	require.Equal(t, "active_probes", result.CoverageKind)
	require.EqualValues(t, 60, result.StepSeconds)
	require.EqualValues(t, 300, result.ProbeIntervalSeconds)
	require.EqualValues(t, 7200, result.QualityIntervalSeconds)
	group := result.Groups[0]
	require.Len(t, group.Buckets, 90)
	require.EqualValues(t, 1, group.Buckets[88].RequestCount)
	require.EqualValues(t, 1, group.Buckets[88].SuccessCount)
	require.EqualValues(t, 1, group.Buckets[89].RequestCount)
	require.Zero(t, group.Buckets[89].SuccessCount)
	for i := 1; i < len(group.Buckets); i++ {
		require.EqualValues(t, 60, group.Buckets[i].Start-group.Buckets[i-1].Start)
	}
	require.EqualValues(t, 2, group.RequestCount)
	require.EqualValues(t, 1, group.SuccessCount)
	require.EqualValues(t, 1, group.Current.RequestCount)
	require.Zero(t, group.Current.SuccessCount)
	require.Equal(t, cache, *group.CacheRate)
	require.EqualValues(t, 1237, *group.P50TtftMs)
	require.EqualValues(t, 1237, *group.Buckets[88].P50TtftMs)
	require.EqualValues(t, 1237, *result.Overall.P50TtftMs)
	require.Nil(t, group.Current.P50TtftMs, "a failed probe is not a first-token sample")
	healthy, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6030, 0), base)
	require.NoError(t, err)
	require.EqualValues(t, 1237, *healthy.Groups[0].Current.P50TtftMs)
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
	fresh, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6200, 0), base)
	require.NoError(t, err)
	require.EqualValues(t, 1, fresh.Groups[0].Current.RequestCount, "evidence remains current between configured checks")
	stale, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6663, 0), base)
	require.NoError(t, err)
	require.Zero(t, stale.Groups[0].Current.RequestCount)
	settings.AutoTestChannelMinutes = 1440
	longInterval, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(60000, 0), base)
	require.NoError(t, err)
	require.EqualValues(t, 1, longInterval.Groups[0].Current.RequestCount, "current evidence can precede the selected history window")
	require.Zero(t, longInterval.Groups[0].RequestCount)
	require.Nil(t, longInterval.CoverageStart)
	require.Nil(t, longInterval.DataThrough)
	settings.AutoTestChannelMinutes = 5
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
	channelSettings.ModelDetectionEnabled = nil
	channel.SetOtherSettings(channelSettings)
	require.NoError(t, db.Save(&channel).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"public-fixture":{"platform":"anthropic"}}`}))
	claude, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6075, 0), base)
	require.NoError(t, err)
	require.False(t, claude.Groups[0].QualityEnabled)
	require.Empty(t, claude.Groups[0].QualityHistory)
}

func TestProbeFirstTokenUsesRawSamplesInsteadOfHistogramBounds(t *testing.T) {
	value := int64(1237)
	for _, tc := range []struct {
		name     string
		values   []int64
		expected int64
	}{
		{name: "single measurement", values: []int64{1237}, expected: 1237},
		{name: "median differs from average and histogram", values: []int64{5999, 1237, 2501}, expected: 2501},
		{name: "even sample count keeps nearest-rank p50", values: []int64{2999, 1237}, expected: 1237},
		{name: "zero is a measured value", values: []int64{0}, expected: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samples := probeStatusSamples{}
			for _, ms := range tc.values {
				samples.merge(probeSampleMetric(model.ChannelProbeRun{Status: "available", FirstTokenMs: &ms}))
			}
			// Failed and non-streaming checks must never create timing samples.
			samples.merge(probeSampleMetric(model.ChannelProbeRun{Status: "unavailable", FirstTokenMs: &value}))
			samples.merge(probeSampleMetric(model.ChannelProbeRun{Status: "available"}))
			stats := probeStatusStats(samples, ServiceStatusStats{})
			require.NotNil(t, stats.P50TtftMs)
			require.EqualValues(t, tc.expected, *stats.P50TtftMs)
			require.EqualValues(t, len(tc.values), stats.TtftSampleCount)
		})
	}
	t.Run("no timing samples", func(t *testing.T) {
		samples := probeSampleMetric(model.ChannelProbeRun{Status: "available"})
		samples.merge(probeSampleMetric(model.ChannelProbeRun{Status: "unavailable", FirstTokenMs: &value}))
		samples.merge(probeSampleMetric(model.ChannelProbeRun{Status: "running", FirstTokenMs: &value}))
		samples.merge(probeSampleMetric(model.ChannelProbeRun{Status: "unsupported", FirstTokenMs: &value}))
		stats := probeStatusStats(samples, ServiceStatusStats{})
		require.Nil(t, stats.P50TtftMs)
		require.Zero(t, stats.TtftSampleCount)
	})
}
