package perfmetrics

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestServiceStatusHistogramUsesCountsAndBounds(t *testing.T) {
	require.Nil(t, histogramP50(nil, 0, 0))
	bins := make([]int64, len(statusHistogramBounds))
	bins[1] = 50
	bins[3] = 40
	bins[4] = 10
	require.EqualValues(t, 100, *histogramP50(bins, 10000, 100))
	bins = make([]int64, len(statusHistogramBounds))
	bins[len(bins)-1] = 9
	value := histogramP50(bins, 9*1193692, 9)
	require.EqualValues(t, 1193692, *value)
	require.NotEqualValues(t, math.MaxInt32, *value)
	require.Nil(t, statusStatsFromSamples([]model.ServiceStatusMetric{{RequestCount: 100, LatencySumMs: 10000}}).P50LatencyMs)
}

func TestServiceStatusReadSnapshotsHistogramsBeforeConcurrentRecord(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	previousDB := model.DB
	model.DB = db
	defer func() { model.DB = previousDB }()
	for _, entity := range model.ServiceStatusMigrationModels() {
		require.NoError(t, db.AutoMigrate(entity))
	}
	statusSamples.Lock()
	previousHot, previousPending := statusSamples.hot, statusSamples.pending
	statusSamples.hot, statusSamples.pending = map[statusSampleKey]model.ServiceStatusMetric{}, nil
	statusSamples.Unlock()
	defer func() {
		statusSamples.Lock()
		statusSamples.hot, statusSamples.pending = previousHot, previousPending
		statusSamples.Unlock()
	}()

	at := time.Now().Unix()
	sample := Sample{SubsiteID: 7, UserID: 1, Group: "same", Success: true, LatencyMs: 80, HasTtft: true, TtftMs: 60}
	recordServiceStatusSample(sample, at)
	reading := make(chan struct{})
	release := make(chan struct{}, 1)
	defer close(release)
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:block_status_snapshot", func(tx *gorm.DB) {
		if tx.Statement.Table == "service_status_metrics" {
			close(reading)
			<-release
		}
	}))
	type result struct {
		rows []model.ServiceStatusMetric
		err  error
	}
	done := make(chan result, 1)
	go func() {
		rows, err := readServiceStatusSamples(context.Background(), 7, bucketStart(at), at, []string{"same"})
		done <- result{rows, err}
	}()
	select {
	case <-reading:
	case <-time.After(2 * time.Second):
		t.Fatal("status read did not reach the database after taking its snapshot")
	}
	// Record must proceed during database latency without changing this read's
	// histogram arrays or making its sample counts disagree with their bins.
	recordServiceStatusSample(sample, at)
	release <- struct{}{}
	select {
	case snapshot := <-done:
		require.NoError(t, snapshot.err)
		require.Len(t, snapshot.rows, 1)
		require.EqualValues(t, 1, snapshot.rows[0].LatencyCount)
		require.EqualValues(t, 1, snapshot.rows[0].TtftCount)
		require.Equal(t, sampleHistogram(80), snapshot.rows[0].LatencyHistogram)
		require.Equal(t, sampleHistogram(60), snapshot.rows[0].TtftHistogram)
	case <-time.After(2 * time.Second):
		t.Fatal("status read did not finish")
	}
}

func TestScopedServiceStatusFromRealSampleStore(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	old := model.DB
	model.DB = db
	defer func() { model.DB = old }()
	for _, entity := range model.ServiceStatusMigrationModels() {
		require.NoError(t, db.AutoMigrate(entity))
	}
	statusSamples.Lock()
	statusSamples.hot = map[statusSampleKey]model.ServiceStatusMetric{}
	statusSamples.pending = nil
	statusSamples.Unlock()
	defer func() {
		statusSamples.Lock()
		statusSamples.hot = map[statusSampleKey]model.ServiceStatusMetric{}
		statusSamples.pending = nil
		statusSamples.Unlock()
	}()
	now := time.Date(2026, 12, 7, 12, 37, 0, 0, time.UTC)
	for _, sample := range []Sample{{SubsiteID: 7, UserID: 1, Group: "a", Success: true, LatencyMs: 80, HasTtft: true, TtftMs: 60, CacheReadTokens: 80, CacheTotalTokens: 100}, {SubsiteID: 7, UserID: 2, Group: "a", Success: true, LatencyMs: 900, HasTtft: true, TtftMs: 200, CacheReadTokens: 50, CacheTotalTokens: 100}, {SubsiteID: 8, UserID: 1, Group: "a", Success: false}, {SubsiteID: 0, UserID: 1, Group: "a", Success: false}} {
		recordServiceStatusSample(sample, now.Add(-5*time.Minute).Unix())
	}
	before, err := buildScopedServiceStatus(context.Background(), 7, "90m", []string{"a", "idle"}, now, 300)
	require.NoError(t, err)
	require.Len(t, before.Groups, 2)
	require.EqualValues(t, 2, before.Overall.RequestCount)
	require.EqualValues(t, 100, *before.Overall.P50LatencyMs)
	require.EqualValues(t, 100, *before.Overall.P50TtftMs)
	require.InDelta(t, .65, *before.Overall.CacheRate, .0001)
	require.NotNil(t, before.DataThrough)
	require.EqualValues(t, now.Add(-5*time.Minute).Unix(), *before.DataThrough)
	require.EqualValues(t, now.Unix()-now.Unix()%300, before.Anchor)
	require.False(t, before.Groups[1].Buckets[len(before.Groups[1].Buckets)-1].Aggregated)
	flushServiceStatusSamples(now.Unix())
	after, err := buildScopedServiceStatus(context.Background(), 7, "90m", []string{"a", "idle"}, now, 300)
	require.NoError(t, err)
	require.Equal(t, before, after)
	// Simulate a lost acknowledgment: the batch is committed, but remains known
	// in memory. Read coordination excludes it rather than counting it twice.
	rows, err := model.GetServiceStatusMetrics(context.Background(), 7, before.WindowStart, now.Unix(), []string{"a"})
	require.NoError(t, err)
	require.NoError(t, model.ApplyServiceStatusMetricBatch(context.Background(), "known-committed", nil))
	statusSamples.Lock()
	statusSamples.pending = &statusPendingBatch{id: "known-committed", rows: rows}
	statusSamples.Unlock()
	coordinated, err := buildScopedServiceStatus(context.Background(), 7, "90m", []string{"a", "idle"}, now, 300)
	require.NoError(t, err)
	require.Equal(t, after, coordinated)
}

func TestServiceStatusCacheFilteringRetainsWholeGroupDrop(t *testing.T) {
	isolated := filterCacheOutliers(map[int]cacheTokens{1: {0, 100}, 2: {80, 100}, 3: {90, 100}, 4: {90, 100}, 5: {90, 100}})
	require.Equal(t, 1, isolated.excluded)
	require.EqualValues(t, 350, isolated.filteredRead)
	require.EqualValues(t, 400, isolated.filteredTotal)
	drop := filterCacheOutliers(map[int]cacheTokens{1: {0, 100}, 2: {5, 100}, 3: {10, 100}, 4: {10, 100}})
	require.Zero(t, drop.excluded)
	require.EqualValues(t, 400, drop.filteredTotal)
}

func TestScopedPerfEndpointsKeepLegacyMainHistoryAndMeasuredTenantFacts(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	previousDB, previousRedis := model.DB, common.RedisEnabled
	model.DB, common.RedisEnabled = db, false
	defer func() { model.DB, common.RedisEnabled = previousDB, previousRedis }()
	require.NoError(t, db.AutoMigrate(&model.PerfMetric{}))
	for _, entity := range model.ServiceStatusMigrationModels() {
		require.NoError(t, db.AutoMigrate(entity))
	}
	statusSamples.Lock()
	previousHot, previousPending := statusSamples.hot, statusSamples.pending
	statusSamples.hot, statusSamples.pending = map[statusSampleKey]model.ServiceStatusMetric{}, nil
	statusSamples.Unlock()
	oldHot := map[any]any{}
	hotBuckets.Range(func(key, value any) bool { oldHot[key] = value; hotBuckets.Delete(key); return true })
	defer func() {
		hotBuckets.Range(func(key, value any) bool { hotBuckets.Delete(key); return true })
		for key, value := range oldHot {
			hotBuckets.Store(key, value)
		}
		statusSamples.Lock()
		statusSamples.hot, statusSamples.pending = previousHot, previousPending
		statusSamples.Unlock()
	}()
	settings := perf_metrics_setting.GetSetting()
	enabled := settings.Enabled
	settings.Enabled = true
	defer func() { settings.Enabled = enabled }()
	now := time.Now().Unix()
	bucket := bucketStart(now)
	require.NoError(t, model.UpsertPerfMetric(&model.PerfMetric{ModelName: "same-model", Group: "same", BucketTs: bucket, RequestCount: 5, SuccessCount: 5, TotalLatencyMs: 5000}))
	for _, sample := range []Sample{
		{SubsiteID: 7, UserID: 1, Model: "same-model", Group: "same", Success: true, LatencyMs: 100, HasTtft: true, TtftMs: 25, OutputTokens: 20, GenerationMs: 100},
		{SubsiteID: 7, UserID: 2, Model: "same-model", Group: "same", Success: false, LatencyMs: 300},
		{SubsiteID: 7, UserID: 1, Model: "other-model", Group: "same", Success: true, LatencyMs: 900},
		{SubsiteID: 8, UserID: 1, Model: "same-model", Group: "same", Success: true, LatencyMs: 700},
	} {
		Record(sample)
	}
	query := QueryParams{SubsiteID: 7, Model: "same-model", Hours: 24, AllowedGroups: []string{"same"}}
	before, err := Query(query)
	require.NoError(t, err)
	require.NotNil(t, before.Summary)
	require.EqualValues(t, 200, before.Summary.AvgLatencyMs)
	require.EqualValues(t, 50, before.Summary.SuccessRate)
	require.EqualValues(t, 200, before.Summary.AvgTps)
	require.Len(t, before.Groups, 1)
	require.EqualValues(t, 25, before.Groups[0].AvgTtftMs)
	summary, err := QuerySummaryAllForTenant(7, 24, []string{"same"}, "same-model")
	require.NoError(t, err)
	require.Len(t, summary.Models, 2)
	require.EqualValues(t, 2, summary.Models[0].RequestCount)
	require.EqualValues(t, 50, summary.RecentSuccessSeries["same-model"][0].SuccessRate)
	foreign, err := Query(QueryParams{SubsiteID: 8, Model: "same-model", AllowedGroups: []string{"same"}})
	require.NoError(t, err)
	require.EqualValues(t, 700, foreign.Summary.AvgLatencyMs)
	missing, err := Query(QueryParams{SubsiteID: 9, Model: "same-model", AllowedGroups: []string{"same"}})
	require.NoError(t, err)
	require.Nil(t, missing.Summary)
	main, err := Query(QueryParams{Model: "same-model", AllowedGroups: []string{"same"}})
	require.NoError(t, err)
	require.EqualValues(t, 1000, main.Summary.AvgLatencyMs)
	require.EqualValues(t, 100, main.Summary.SuccessRate)
	flushServiceStatusSamples(bucket + perf_metrics_setting.GetBucketSeconds())
	after, err := Query(query)
	require.NoError(t, err)
	require.Equal(t, before, after)
	var legacyCount int64
	require.NoError(t, db.Model(&model.PerfMetric{}).Count(&legacyCount).Error)
	require.EqualValues(t, 1, legacyCount)
	hotBuckets.Range(func(key, value any) bool {
		t.Errorf("tenant observation leaked into global hot store: %v", key)
		return true
	})
}

func TestServiceStatusWorkerStopsWhileTimerIsWaiting(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	defer conn.Close()
	model.DB = db
	defer func() { model.DB = previousDB }()
	require.NoError(t, db.AutoMigrate(&model.PerfMetric{}))
	for _, entity := range model.ServiceStatusMigrationModels() {
		require.NoError(t, db.AutoMigrate(entity))
	}
	statusSamples.Lock()
	oldHot, oldPending := statusSamples.hot, statusSamples.pending
	statusSamples.hot, statusSamples.pending = map[statusSampleKey]model.ServiceStatusMetric{}, nil
	statusSamples.Unlock()
	defer func() {
		statusSamples.Lock()
		statusSamples.hot, statusSamples.pending = oldHot, oldPending
		statusSamples.Unlock()
	}()
	Init()
	metricsWorker.Lock()
	first := metricsWorker.done
	metricsWorker.Unlock()
	Init()
	metricsWorker.Lock()
	require.Equal(t, first, metricsWorker.done)
	metricsWorker.Unlock()
	Stop()
	done := make(chan struct{})
	go func() { Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("flush worker did not stop")
	}
	Stop()
	Wait()
}
