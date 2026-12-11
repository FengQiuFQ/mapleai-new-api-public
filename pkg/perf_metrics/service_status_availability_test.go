package perfmetrics

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func serviceAvailabilityDatabase(t *testing.T) *gorm.DB {
	t.Helper()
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
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "availability24_"}})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(1)
	previousDB, previousType := model.DB, common.MainDatabaseType()
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	statusSamples.Lock()
	previousHot, previousPending := statusSamples.hot, statusSamples.pending
	statusSamples.hot, statusSamples.pending = map[statusSampleKey]model.ServiceStatusMetric{}, nil
	statusSamples.Unlock()
	settings := operation_setting.GetMonitorSetting()
	previousSettings := *settings
	settings.IntelligenceEnabled = false
	serviceStatusCache.Purge()
	t.Cleanup(func() {
		serviceStatusCache.Purge()
		*settings = previousSettings
		statusSamples.Lock()
		statusSamples.hot, statusSamples.pending = previousHot, previousPending
		statusSamples.Unlock()
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		require.NoError(t, connection.Close())
	})
	entities := append(append([]any{&model.Channel{}, &model.Ability{}, &model.PerfMetric{}}, model.ChannelProbeMigrationModels()...), model.ServiceStatusMigrationModels()...)
	for range 2 {
		for _, entity := range entities {
			require.NoError(t, db.AutoMigrate(entity))
		}
	}
	for _, entity := range entities {
		t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(entity)) })
	}
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	var version string
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("%s version: %s", dialect, version)
	return db
}

func TestServiceStatusAvailabilityKeeps24HoursSeparateFromHistory(t *testing.T) {
	db := serviceAvailabilityDatabase(t)
	now := time.Now().Truncate(time.Minute)
	cutoff := now.Add(-24 * time.Hour).Unix()
	for _, row := range []model.ServiceStatusMetric{
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: cutoff, FirstSampleAt: cutoff, LastSampleAt: cutoff, RequestCount: 3, SuccessCount: 1},
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: cutoff - 60, FirstSampleAt: cutoff - 60, LastSampleAt: cutoff - 60, RequestCount: 100},
		{SubsiteID: 8, UserID: 1, Group: "line", BucketTs: cutoff, FirstSampleAt: cutoff, LastSampleAt: cutoff, RequestCount: 100},
		{SubsiteID: 0, UserID: 1, Group: "line", BucketTs: cutoff, FirstSampleAt: cutoff, LastSampleAt: cutoff, RequestCount: 100},
		{SubsiteID: 7, UserID: 1, Group: "hidden", BucketTs: cutoff, FirstSampleAt: cutoff, LastSampleAt: cutoff, RequestCount: 100},
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: now.Add(time.Minute).Unix(), FirstSampleAt: now.Add(time.Minute).Unix(), LastSampleAt: now.Add(time.Minute).Unix(), RequestCount: 100},
	} {
		require.NoError(t, db.Create(&row).Error)
	}
	recordServiceStatusSample(Sample{SubsiteID: 7, UserID: 2, Group: "line", Success: true, HasTtft: true, TtftMs: 137, LatencyMs: 500}, now.Add(-time.Minute).Unix())
	settings := operation_setting.GetMonitorSetting()
	settings.ActiveMonitorEnabled = false
	first, err := QueryServiceStatusForTenant(context.Background(), 7, "90m", []string{"line", "idle"})
	require.NoError(t, err)
	encoded, err := common.Marshal(first)
	require.NoError(t, err)
	var response struct {
		Availability *struct {
			RequestCount int64 `json:"request_count"`
			SuccessCount int64 `json:"success_count"`
		} `json:"availability"`
		Groups []struct {
			Group        string `json:"group"`
			Availability *struct {
				RequestCount int64 `json:"request_count"`
				SuccessCount int64 `json:"success_count"`
			} `json:"availability"`
		} `json:"groups"`
	}
	require.NoError(t, common.Unmarshal(encoded, &response))
	require.NotNil(t, response.Availability, "the availability indicator needs its own 24-hour totals")
	require.EqualValues(t, 4, response.Availability.RequestCount)
	require.EqualValues(t, 2, response.Availability.SuccessCount)
	for _, group := range response.Groups {
		require.NotNil(t, group.Availability)
		if group.Group == "idle" {
			require.Zero(t, group.Availability.RequestCount, "an empty group never receives synthetic uptime")
		} else {
			require.EqualValues(t, 4, group.Availability.RequestCount)
		}
	}
	require.EqualValues(t, 1, first.Overall.RequestCount, "the original chart window still contains only recent traffic")
	require.EqualValues(t, 137, *first.Overall.AvgTtftMs)
	beforeFlush := first
	flushServiceStatusSamples(now.Unix())
	serviceStatusCache.Purge()
	afterFlush, err := QueryServiceStatusForTenant(context.Background(), 7, "90m", []string{"line", "idle"})
	require.NoError(t, err)
	require.Equal(t, beforeFlush.Overall, afterFlush.Overall)
	require.Equal(t, beforeFlush.Availability, afterFlush.Availability, "flush acknowledgements must not double-count the rolling totals")
	serviceStatusCache.Purge()
	reads := 0
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_availability_reads", func(tx *gorm.DB) {
		if tx.Statement.Table == "availability24_service_status_metrics" {
			reads++
		}
	}))
	_, err = QueryServiceStatusForTenant(context.Background(), 7, "90m", []string{"line", "idle"})
	require.NoError(t, err)
	firstReads := reads
	require.Positive(t, firstReads)
	_, err = QueryServiceStatusForTenant(context.Background(), 7, "90m", []string{"idle", "line", "line"})
	require.NoError(t, err)
	require.Equal(t, firstReads, reads, "users sharing a tenant and visible group set reuse the report cache")
}

func TestServiceStatusAvailabilityChoosesTrafficPerMinuteAndPreservesReport(t *testing.T) {
	db := serviceAvailabilityDatabase(t)
	ctx := context.Background()
	now := time.Date(2026, time.December, 11, 12, 0, 30, 0, time.UTC)
	minute := now.Truncate(time.Minute).Unix()
	cutoff := minute - int64(serviceAvailabilityWindow/time.Second)
	busy := minute - 60
	legacy := minute - 4*3600
	for _, row := range []model.ServiceStatusMetric{
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: cutoff + 120, FirstSampleAt: cutoff + 125, LastSampleAt: cutoff + 130, RequestCount: 3, SuccessCount: 1},
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: busy, FirstSampleAt: busy + 5, LastSampleAt: busy + 10, RequestCount: 2, SuccessCount: 2},
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: legacy, FirstSampleAt: legacy, LastSampleAt: legacy + 120, RequestCount: 20, SuccessCount: 20},
		{SubsiteID: 7, UserID: 1, Group: "line", BucketTs: minute, FirstSampleAt: now.Unix() + 5, LastSampleAt: now.Unix() + 5, RequestCount: 100, SuccessCount: 100},
		{SubsiteID: 8, UserID: 1, Group: "line", BucketTs: busy, FirstSampleAt: busy + 5, LastSampleAt: busy + 10, RequestCount: 100},
		{SubsiteID: 0, UserID: 1, Group: "line", BucketTs: busy, FirstSampleAt: busy + 5, LastSampleAt: busy + 10, RequestCount: 100},
		{SubsiteID: 7, UserID: 1, Group: "hidden", BucketTs: busy, FirstSampleAt: busy + 5, LastSampleAt: busy + 10, RequestCount: 100},
	} {
		require.NoError(t, db.Create(&row).Error)
	}
	channel := func(siteID int, group string) model.Channel {
		value := model.Channel{SubsiteID: siteID, Type: constant.ChannelTypeOpenAI, Key: "availability-fixture-key", Group: group, Models: "gpt-6.1-sol", Status: common.ChannelStatusEnabled}
		require.NoError(t, db.Create(&value).Error)
		require.NoError(t, db.Create(&model.Ability{ChannelId: value.Id, Group: group, Model: value.Models, Enabled: true}).Error)
		return value
	}
	shared, owned, other, hidden := channel(0, "line"), channel(7, "line"), channel(8, "line"), channel(0, "hidden")
	write := func(channel *model.Channel, at, finished int64, status, reason string) {
		run, claimed, err := model.ClaimChannelProbe(ctx, channel, model.ChannelProbeAvailability, at-at%60, at, channel.Models)
		require.NoError(t, err)
		require.True(t, claimed)
		if status == "running" {
			return
		}
		run.Status, run.Reason, run.FinishedAt = status, reason, finished
		require.NoError(t, model.FinishChannelProbe(ctx, run))
	}
	write(&shared, cutoff, cutoff+1, "available", "")
	write(&shared, cutoff-1, cutoff, "unavailable", "")
	write(&shared, minute-12*3600+1, minute-12*3600+2, "available", "")
	write(&shared, busy+1, busy+2, "unavailable", "")
	write(&owned, busy+3, busy+4, "available", "")
	write(&owned, minute-2*60+1, minute-2*60+2, "unavailable", "")
	write(&shared, legacy+1, legacy+2, "unavailable", "")
	write(&other, minute-3*60+1, minute-3*60+2, "unavailable", "")
	write(&hidden, minute-3*60+1, minute-3*60+2, "unavailable", "")
	write(&shared, minute-5*60+1, now.Unix()+1, "available", "")
	write(&shared, minute-6*60+1, 0, "available", "")
	write(&shared, minute-7*60+1, 0, "running", "")
	write(&shared, minute-8*60+1, minute-8*60+2, "inconclusive", "request_failed")
	write(&shared, minute-9*60+1, minute-9*60+2, "available", "probe_cancelled")
	write(&shared, minute+61, minute+62, "available", "")
	groups := []string{"idle", "line"}
	for _, tc := range []struct {
		name   string
		active bool
		want   ServiceStatusAvailability
	}{
		{"passive", false, ServiceStatusAvailability{RequestCount: 25, SuccessCount: 23}},
		{"hybrid", true, ServiceStatusAvailability{RequestCount: 9, SuccessCount: 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := buildScopedServiceStatus(ctx, 7, "90m", groups, now, 60)
			require.NoError(t, err)
			if tc.active {
				base, err = buildActiveServiceStatus(ctx, 7, groups, now, base)
				require.NoError(t, err)
			}
			before, err := common.Marshal(base)
			require.NoError(t, err)
			result, err := buildServiceStatusAvailability(ctx, 7, groups, now, tc.active, base)
			require.NoError(t, err)
			require.Equal(t, cutoff, result.AvailabilityWindowStart)
			require.Equal(t, now.Unix(), result.AvailabilityWindowEnd)
			require.Equal(t, tc.want, *result.Availability)
			require.Zero(t, result.Groups[0].Availability.RequestCount)
			require.Equal(t, tc.want, *result.Groups[1].Availability)
			result.Availability, result.AvailabilityWindowStart, result.AvailabilityWindowEnd = nil, 0, 0
			for i := range result.Groups {
				require.Nil(t, base.Groups[i].Availability, "shared cached history must not be mutated")
				result.Groups[i].Availability = nil
			}
			after, err := common.Marshal(result)
			require.NoError(t, err)
			require.Equal(t, string(before), string(after), "only availability fields change; history, health, timing and quality remain identical")
		})
	}
}

func TestServiceStatusAvailabilitySkipsDisabledRecoveryWithoutLosingEnabledHistory(t *testing.T) {
	db := serviceAvailabilityDatabase(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Minute)
	channel := model.Channel{Type: constant.ChannelTypeOpenAI, Key: "availability-fixture-key", Group: "line", Models: "gpt-6.1-sol", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, db.Create(&model.Ability{ChannelId: channel.Id, Group: channel.Group, Model: channel.Models, Enabled: true}).Error)
	for i, status := range []int{common.ChannelStatusEnabled, common.ChannelStatusAutoDisabled, common.ChannelStatusAutoDisabled, common.ChannelStatusEnabled} {
		channel.Status = status
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("status", status).Error)
		at := now.Add(time.Duration(i-4) * 2 * time.Minute).Unix()
		run, claimed, err := model.ClaimChannelProbe(ctx, &channel, model.ChannelProbeAvailability, at, at, channel.Models)
		require.NoError(t, err)
		require.True(t, claimed, "disabled recovery must continue to probe")
		run.Status, run.FinishedAt = "unavailable", at+1
		if i == 2 || i == 3 {
			run.Status = "available"
		}
		require.NoError(t, model.FinishChannelProbe(ctx, run))
	}
	base := ServiceStatus{Groups: []ServiceStatusGroup{{Group: "line"}}}
	for _, status := range []int{common.ChannelStatusEnabled, common.ChannelStatusAutoDisabled, common.ChannelStatusManuallyDisabled} {
		require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", channel.Id).Update("status", status).Error)
		report, err := buildServiceStatusAvailability(ctx, 0, []string{"line"}, now, true, base)
		require.NoError(t, err)
		require.Equal(t, ServiceStatusAvailability{RequestCount: 2, SuccessCount: 1}, *report.Availability, "only enabled-time observations count, regardless of current channel state")
	}
}

func TestServiceStatusAvailabilityRetentionKeepsOneDay(t *testing.T) {
	db := serviceAvailabilityDatabase(t)
	now := time.Now().Truncate(time.Minute)
	boundary := now.Add(-24 * time.Hour).Unix()
	for _, at := range []int64{boundary - 60, boundary, now.Add(-12 * time.Hour).Unix()} {
		row := model.ServiceStatusMetric{Group: "line", BucketTs: at, FirstSampleAt: at, LastSampleAt: at, RequestCount: 1}
		require.NoError(t, db.Create(&row).Error)
	}
	cleanupExpiredMetrics(1)
	var rows []model.ServiceStatusMetric
	require.NoError(t, db.Order("bucket_ts ASC").Find(&rows).Error)
	require.Len(t, rows, 2, "retention preserves the boundary minute of the 24-hour indicator")
	require.Equal(t, boundary, rows[0].BucketTs)
}

func TestServiceStatusAvailabilityUpgradePreservesLegacyHistoryWithoutGuessingEligibility(t *testing.T) {
	db := serviceAvailabilityDatabase(t)
	ctx := context.Background()
	now := time.Now().Truncate(time.Minute)
	legacy := model.ChannelProbeRun{ChannelID: 1, Kind: model.ChannelProbeAvailability, Slot: now.Unix() - 120, StartedAt: now.Unix() - 120, FinishedAt: now.Unix() - 119, Status: "unavailable"}
	require.NoError(t, db.Create(&legacy).Error)
	require.NoError(t, db.Create(&model.ChannelProbeGroup{RunID: legacy.ID, GroupName: "line"}).Error)
	require.NoError(t, db.Migrator().DropColumn(&model.ChannelProbeRun{}, "availability_eligible"))
	for range 2 {
		require.NoError(t, db.AutoMigrate(model.ChannelProbeMigrationModels()...))
	}
	var preserved model.ChannelProbeRun
	require.NoError(t, db.First(&preserved, legacy.ID).Error)
	require.Equal(t, legacy.Status, preserved.Status)
	require.Equal(t, legacy.StartedAt, preserved.StartedAt)
	require.False(t, preserved.AvailabilityEligible, "legacy probes have no dispatch-status evidence")
	var memberships int64
	require.NoError(t, db.Model(&model.ChannelProbeGroup{}).Where("run_id = ?", legacy.ID).Count(&memberships).Error)
	require.EqualValues(t, 1, memberships)
	report, err := buildServiceStatusAvailability(ctx, 0, []string{"line"}, now, true, ServiceStatus{Groups: []ServiceStatusGroup{{Group: "line"}}})
	require.NoError(t, err)
	require.Zero(t, report.Availability.RequestCount)
}
