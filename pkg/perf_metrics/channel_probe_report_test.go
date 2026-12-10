package perfmetrics

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/modelfingerprint"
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
	statusSamples.Lock()
	previousHot, previousPending := statusSamples.hot, statusSamples.pending
	statusSamples.hot, statusSamples.pending = map[statusSampleKey]model.ServiceStatusMetric{}, nil
	statusSamples.Unlock()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	settings := operation_setting.GetMonitorSetting()
	previousSettings := *settings
	settings.IntelligenceEnabled = true
	settings.AutoTestChannelMinutes = 5
	previousCatalog := config.GlobalConfig.ExportAllConfigs()["group_catalog.entries"]
	t.Cleanup(func() {
		statusSamples.Lock()
		statusSamples.hot, statusSamples.pending = previousHot, previousPending
		statusSamples.Unlock()
		model.DB = previous
		common.SetMainDatabaseType(previousType)
		*settings = previousSettings
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": previousCatalog}))
		require.NoError(t, conn.Close())
	})
	for _, entity := range append(append([]any{&model.Channel{}, &model.Ability{}}, model.ChannelProbeMigrationModels()...), model.ServiceStatusMigrationModels()...) {
		require.NoError(t, db.AutoMigrate(entity))
		t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(entity)) })
	}
	privateModel := "private-model-fixture"
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "private-provider-fixture", Key: "private-credential-fixture", Group: "public-fixture", Models: "gpt-6.1-sol", TestModel: &privateModel, Status: common.ChannelStatusEnabled}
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
			if status == "inconclusive" {
				confidence, run.Reason, run.LowConfidence = .49, "low_confidence", true
			}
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
	require.Equal(t, "hybrid", result.CoverageKind)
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
	t.Run("cancelled_task_preserves_current_measurement", func(t *testing.T) {
		interrupted, claimed, err := model.ClaimChannelProbe(ctx, &channel, model.ChannelProbeAvailability, 6120, 6121, privateModel)
		require.NoError(t, err)
		require.True(t, claimed)
		interrupted.Status, interrupted.Reason, interrupted.FinishedAt = "inconclusive", "probe_cancelled", 6122
		require.NoError(t, model.FinishChannelProbe(ctx, interrupted))
		after, err := buildActiveServiceStatus(ctx, 0, []string{channel.Group}, time.Unix(6150, 0), base)
		require.NoError(t, err)
		require.EqualValues(t, 1, after.Groups[0].Current.RequestCount)
		require.Zero(t, after.Groups[0].Current.SuccessCount)
		require.EqualValues(t, 6062, *after.Groups[0].LastProbeAt)
	})
	healthy, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(6030, 0), base)
	require.NoError(t, err)
	require.EqualValues(t, 1237, *healthy.Groups[0].Current.P50TtftMs)
	require.Equal(t, "unknown", group.QualityStatus)
	require.Len(t, group.QualityHistory, 2)
	require.EqualValues(t, 6001, group.QualityHistory[0].CheckedAt)
	require.Equal(t, "degraded", group.QualityHistory[0].Status)
	require.Equal(t, "model_mismatch", group.QualityHistory[0].Reason)
	require.True(t, group.QualityHistory[0].LowConfidence)
	require.Equal(t, .49, *group.QualityHistory[0].Confidence)
	require.Equal(t, "gpt-4o", group.QualityHistory[1].CandidateModel)
	require.Equal(t, .96, *group.QualityHistory[1].Confidence)
	require.Empty(t, group.QualityHistory[0].TestedModel)
	t.Run("historical higher versions use the current policy without rewriting observations", func(t *testing.T) {
		var stored model.ChannelProbeRun
		require.NoError(t, db.Where("kind = ? AND status = ?", model.ChannelProbeIntelligence, "degraded").First(&stored).Error)
		t.Cleanup(func() {
			require.NoError(t, db.Model(&model.ChannelProbeRun{}).Where("id = ?", stored.ID).Updates(map[string]any{
				"candidate_model": stored.CandidateModel, "confidence": stored.Confidence,
				"reason": stored.Reason, "public_model_name": stored.PublicModelName,
			}).Error)
		})
		for _, tc := range []struct {
			candidate, display, status, overall string
			confidence                          float64
		}{
			{"gpt-6.2-sol", "gpt-6.2-sol", "healthy", "healthy", .96},
			{"gpt-6-sol", "gpt-6-sol", "degraded", "suspect", .96},
			{"gpt-6.2-astra", "gpt-6.2-astra", "degraded", "suspect", .96},
			{"gpt-6.2-sol", "gpt-6.2-sol", "healthy", "unknown", .60},
			{"gpt-6-astra", "gpt-6-astra/6.1-sol", "healthy", "healthy", .980369035680343},
		} {
			require.NoError(t, db.Model(&model.ChannelProbeRun{}).Where("id = ?", stored.ID).Updates(map[string]any{
				"candidate_model": tc.candidate, "confidence": tc.confidence,
				"reason": "model_mismatch", "public_model_name": stored.ModelName,
			}).Error)
			report, err := buildActiveServiceStatus(ctx, 0, []string{"public-fixture"}, time.Unix(5900, 0), base)
			require.NoError(t, err)
			require.Equal(t, tc.overall, report.Groups[0].QualityStatus)
			require.Len(t, report.Groups[0].QualityHistory, 1)
			event := report.Groups[0].QualityHistory[0]
			require.Equal(t, tc.status, event.Status)
			require.Equal(t, stored.ModelName, event.TestedModel)
			require.Equal(t, tc.display, event.CandidateModel)
			require.Equal(t, tc.confidence, *event.Confidence)
			var unchanged model.ChannelProbeRun
			require.NoError(t, db.First(&unchanged, stored.ID).Error)
			require.Equal(t, "degraded", unchanged.Status)
			require.Equal(t, "model_mismatch", unchanged.Reason)
			require.Equal(t, tc.candidate, unchanged.CandidateModel)
			require.Equal(t, tc.confidence, *unchanged.Confidence)
		}
	})
	t.Run("one highest real candidate per round preserves the latest thirty rounds", func(t *testing.T) {
		const groupName = "candidate-fixture"
		channel := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "candidate-fixture-key", Group: groupName, Models: "gpt-6.1-sol", Status: common.ChannelStatusEnabled}
		require.NoError(t, db.Create(&channel).Error)
		require.NoError(t, db.Create(&model.Ability{ChannelId: channel.Id, Group: groupName, Model: channel.Models, Enabled: true}).Error)
		anchor := int64(32) * model.ChannelProbeIntelligenceInterval
		for i := range 31 {
			at := int64(i+1) * model.ChannelProbeIntelligenceInterval
			run, claimed, err := model.ClaimChannelProbe(ctx, &channel, model.ChannelProbeIntelligence, at, at+1, channel.Models)
			require.NoError(t, err)
			require.True(t, claimed)
			confidence := .91
			run.Status, run.FinishedAt, run.CandidateModel, run.Confidence, run.UsedSamples = "healthy", at+2, channel.Models, &confidence, 1
			require.NoError(t, model.FinishChannelProbe(ctx, run))
		}
		for i, tc := range []struct {
			confidence                float64
			status, reason, candidate string
			samples                   int
		}{
			{.49, "inconclusive", "low_confidence", "gpt-6.2-sol", 1},
			{.28, "inconclusive", "low_confidence", "gpt-6-astra", 1},
			{.99, "inconclusive", "request_failed", "gpt-6.1-sol", 0},
			{.99, "inconclusive", "configuration_changed", "gpt-6.1-sol", 1},
			{.99, "healthy", "", "", 1},
			{0, "healthy", "", "gpt-6.1-sol", 1},
			{1.01, "healthy", "", "gpt-6.1-sol", 1},
		} {
			physical := channel
			physical.Id = 0
			require.NoError(t, db.Create(&physical).Error)
			require.NoError(t, db.Create(&model.Ability{ChannelId: physical.Id, Group: groupName, Model: channel.Models, Enabled: true}).Error)
			run, claimed, err := model.ClaimChannelProbe(ctx, &physical, model.ChannelProbeIntelligence, anchor, anchor+int64(i)+1, channel.Models)
			require.NoError(t, err)
			require.True(t, claimed)
			run.Status, run.Reason, run.FinishedAt = tc.status, tc.reason, anchor+int64(i)+2
			run.CandidateModel, run.Confidence, run.UsedSamples = tc.candidate, &tc.confidence, tc.samples
			run.LowConfidence, run.PublicModelName = tc.confidence <= .60, channel.Models
			// Include old configuration diagnostics without having to change
			// the current channel solely to construct that recorded observation.
			if tc.reason == "configuration_changed" {
				run.Fingerprint = "previous-configuration-fixture"
			}
			require.NoError(t, model.FinishChannelProbe(ctx, run))
		}
		base := ServiceStatus{Range: "90m", StepSeconds: 60, WindowStart: anchor - 5400, WindowEnd: anchor + 30, Groups: []ServiceStatusGroup{{Group: groupName}}}
		report, err := buildActiveServiceStatus(ctx, 0, []string{groupName}, time.Unix(anchor+30, 0), base)
		require.NoError(t, err)
		group := report.Groups[0]
		require.Len(t, group.QualityHistory, 30)
		require.Equal(t, "healthy", group.QualityHistory[0].Status)
		require.Equal(t, "gpt-6.2-sol", group.QualityHistory[0].CandidateModel)
		require.Equal(t, .49, *group.QualityHistory[0].Confidence)
		require.EqualValues(t, anchor+1, group.QualityHistory[0].CheckedAt, "higher confidence wins even when another candidate was saved later")
		require.Equal(t, "unknown", group.QualityStatus, "a low-confidence observation never becomes a verdict")
		require.EqualValues(t, 3*model.ChannelProbeIntelligenceInterval+1, group.QualityHistory[29].CheckedAt)
		for _, event := range group.QualityHistory {
			require.NotEqual(t, "inconclusive", event.Status)
		}
		var saved model.ChannelProbeRun
		require.NoError(t, db.Where("dispatch_id = ?", group.QualityHistory[0].EventID).First(&saved).Error)
		require.Equal(t, "inconclusive", saved.Status, "candidate presentation never rewrites the original detection verdict")
		require.Equal(t, .49, *saved.Confidence)
		require.NoError(t, db.Model(&model.ChannelProbeRun{}).Where("id = ?", saved.ID).Updates(map[string]any{
			"status": "healthy", "reason": "", "confidence": .81, "low_confidence": false,
		}).Error)
		reliable, err := buildActiveServiceStatus(ctx, 0, []string{groupName}, time.Unix(anchor+30, 0), base)
		require.NoError(t, err)
		require.Len(t, reliable.Groups[0].QualityHistory, 30)
		require.Equal(t, "healthy", reliable.Groups[0].QualityHistory[0].Status)
		require.Equal(t, .81, *reliable.Groups[0].QualityHistory[0].Confidence)
		require.Equal(t, "healthy", reliable.Groups[0].QualityStatus)
		require.NoError(t, db.Model(&model.ChannelProbeRun{}).Where("id = ?", saved.ID).Updates(map[string]any{
			"status": "inconclusive", "reason": "partial_ranking", "confidence": nil,
			"low_confidence": true, "reference_version": modelfingerprint.ReferenceVersion,
		}).Error)
		partial, err := buildActiveServiceStatus(ctx, 0, []string{groupName}, time.Unix(anchor+30, 0), base)
		require.NoError(t, err)
		require.Len(t, partial.Groups[0].QualityHistory, 30)
		require.Equal(t, "healthy", partial.Groups[0].QualityHistory[0].Status)
		require.Nil(t, partial.Groups[0].QualityHistory[0].Confidence, "partial reference rankings have no calibrated confidence")
		require.Equal(t, "unknown", partial.Groups[0].QualityStatus)
		for i, candidate := range []string{"gpt-6.1-astra", "gpt-6.2-sol"} {
			physical := channel
			physical.Id = 0
			require.NoError(t, db.Create(&physical).Error)
			require.NoError(t, db.Create(&model.Ability{ChannelId: physical.Id, Group: groupName, Model: channel.Models, Enabled: true}).Error)
			run, claimed, err := model.ClaimChannelProbe(ctx, &physical, model.ChannelProbeIntelligence, anchor, anchor+10+int64(i), channel.Models)
			require.NoError(t, err)
			require.True(t, claimed)
			run.Status, run.Reason, run.CandidateModel = "inconclusive", "partial_ranking", candidate
			run.UsedSamples, run.FinishedAt = 1, anchor+12+int64(i)
			run.ReferenceVersion, run.PublicModelName = modelfingerprint.ReferenceVersion, channel.Models
			require.NoError(t, model.FinishChannelProbe(ctx, run))
		}
		tied, err := buildActiveServiceStatus(ctx, 0, []string{groupName}, time.Unix(anchor+30, 0), base)
		require.NoError(t, err)
		require.EqualValues(t, anchor+11, tied.Groups[0].QualityHistory[0].CheckedAt)
		require.Equal(t, "gpt-6.2-sol", tied.Groups[0].QualityHistory[0].CandidateModel)
		require.Equal(t, "healthy", tied.Groups[0].QualityHistory[0].Status)
	})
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

	t.Run("real failures override successful probes without counting them twice", func(t *testing.T) {
		recordServiceStatusSample(Sample{Group: channel.Group, Model: channel.Models, UserID: 1, Success: false}, 6005)
		mixed, err := buildActiveServiceStatus(ctx, 0, []string{channel.Group}, time.Unix(6030, 0), base)
		require.NoError(t, err)
		require.EqualValues(t, 1, mixed.Groups[0].RequestCount)
		require.Zero(t, mixed.Groups[0].SuccessCount)
		require.Zero(t, mixed.Groups[0].Current.SuccessCount)
		require.EqualValues(t, 1, mixed.Groups[0].Current.MinimumSample)
		require.Nil(t, mixed.Groups[0].Current.AvgTtftMs)
	})
	t.Run("minute traffic remains tenant scoped and survives persistence", func(t *testing.T) {
		recordServiceStatusSample(Sample{Group: channel.Group, Model: channel.Models, UserID: 1, Success: true, LatencyMs: 4731, HasTtft: true, TtftMs: 2337}, 6065)
		recordServiceStatusSample(Sample{SubsiteID: 9, Group: channel.Group, Model: channel.Models, UserID: 1, Success: false}, 6066)
		mixed, err := buildActiveServiceStatus(ctx, 0, []string{channel.Group}, time.Unix(6075, 0), base)
		require.NoError(t, err)
		require.EqualValues(t, 2, mixed.Groups[0].RequestCount)
		require.EqualValues(t, 1, mixed.Groups[0].SuccessCount)
		require.EqualValues(t, 1, mixed.Groups[0].Buckets[89].SuccessCount)
		require.EqualValues(t, 2337, *mixed.Groups[0].Current.AvgTtftMs)
		require.EqualValues(t, 6065, *mixed.Groups[0].LastProbeAt)
		require.EqualValues(t, 6005, *mixed.CoverageStart)
		require.EqualValues(t, 6065, *mixed.DataThrough)
		flushServiceStatusSamples(6120)
		saved, err := buildActiveServiceStatus(ctx, 0, []string{channel.Group}, time.Unix(6075, 0), base)
		require.NoError(t, err)
		require.Equal(t, mixed, saved)
		// Expired traffic no longer masks a fresh idle/recovery probe.
		write(model.ChannelProbeAvailability, 6361, "available")
		idle, err := buildActiveServiceStatus(ctx, 0, []string{channel.Group}, time.Unix(6376, 0), base)
		require.NoError(t, err)
		require.EqualValues(t, 1, idle.Groups[0].Current.RequestCount)
		require.EqualValues(t, 1, idle.Groups[0].Current.SuccessCount)
		require.EqualValues(t, 1237, *idle.Groups[0].Current.P50TtftMs)
		longBase := ServiceStatus{Range: "24h", StepSeconds: 3600, WindowStart: 3600, WindowEnd: 6376,
			Groups: []ServiceStatusGroup{{Group: channel.Group, Buckets: []ServiceStatusBucket{{Start: 3600}}}}}
		longReport, err := buildActiveServiceStatus(ctx, 0, []string{channel.Group}, time.Unix(6376, 0), longBase)
		require.NoError(t, err)
		require.EqualValues(t, 3, longReport.Groups[0].RequestCount, "minute selection preserves idle probes inside the same hourly aggregate")
		require.EqualValues(t, 2, longReport.Groups[0].SuccessCount)
	})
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
