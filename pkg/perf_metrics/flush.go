package perfmetrics

import (
	"context"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
)

func flushLoop(ctx context.Context) {
	for {
		interval := perf_metrics_setting.GetFlushIntervalMinutes()
		timer := time.NewTimer(time.Duration(interval) * time.Minute)
		select {
		case <-ctx.Done():
			timer.Stop()
			_, release, err := common.EnterMaintenanceOperation(context.Background())
			if err == nil {
				flushCompletedBuckets()
				release()
			}
			return
		case <-timer.C:
		}
		setting := perf_metrics_setting.GetSetting()
		if !setting.Enabled {
			continue
		}
		_, release, err := common.EnterMaintenanceOperation(ctx)
		if err == nil {
			flushCompletedBuckets()
			cleanupExpiredMetrics(setting.RetentionDays)
			release()
		}
	}
}

func flushCompletedBuckets() {
	flushGroupNotificationHealth(time.Now().Unix())
	currentBucket := bucketStart(time.Now().Unix())
	now := time.Now().Unix()
	flushServiceStatusSamples(now - now%60)
	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if k.bucketTs >= currentBucket {
			return true
		}

		bucket := value.(*atomicBucket)
		drained := bucket.drain()
		if drained.requestCount == 0 {
			deleteOldEmptyBucket(k, key)
			return true
		}

		err := model.UpsertPerfMetric(&model.PerfMetric{
			ModelName:      k.model,
			Group:          k.group,
			BucketTs:       k.bucketTs,
			RequestCount:   drained.requestCount,
			SuccessCount:   drained.successCount,
			TotalLatencyMs: drained.totalLatencyMs,
			TtftSumMs:      drained.ttftSumMs,
			TtftCount:      drained.ttftCount,
			OutputTokens:   drained.outputTokens,
			GenerationMs:   drained.generationMs,
		})
		if err != nil {
			bucket.addCounters(drained)
			common.SysError(common.LogText("failed to flush perf metric bucket model=%s group=%s bucket=%d: %s", k.model, k.group, k.bucketTs, err.Error()))
			return true
		}

		deleteOldEmptyBucket(k, key)
		return true
	})
}

func deleteOldEmptyBucket(k bucketKey, rawKey any) {
	if k.bucketTs < bucketStart(time.Now().Add(-24*time.Hour).Unix()) {
		hotBuckets.Delete(rawKey)
	}
}

func cleanupExpiredMetrics(retentionDays int) {
	if retentionDays <= 0 {
		return
	}
	now := time.Now()
	cutoff := now.Add(-time.Duration(retentionDays) * 24 * time.Hour).Unix()
	// The service indicator always needs its rolling 72-hour observations,
	// including the boundary minute, even if other metrics retain fewer days.
	statusCutoff := now.Truncate(time.Minute).Add(-time.Duration(max(retentionDays, 3)) * 24 * time.Hour).Unix()
	if err := model.CleanupServiceStatusMetrics(context.Background(), statusCutoff); err != nil {
		common.SysError(common.LogText("failed to cleanup service status metrics: %s", err.Error()))
	}
	if err := model.DeletePerfMetricsBefore(cutoff); err != nil {
		common.SysError(common.LogText("failed to cleanup expired perf metrics: %s", err.Error()))
	}
}

func redisCounters(values map[string]string) counters {
	return counters{
		requestCount:   parseRedisInt(values["req"]),
		successCount:   parseRedisInt(values["ok"]),
		totalLatencyMs: parseRedisInt(values["lat"]),
		ttftSumMs:      parseRedisInt(values["ttft"]),
		ttftCount:      parseRedisInt(values["ttft_n"]),
		outputTokens:   parseRedisInt(values["out"]),
		generationMs:   parseRedisInt(values["gen_ms"]),
	}
}

func parseRedisInt(value string) int64 {
	if value == "" {
		return 0
	}
	parsed, _ := strconv.ParseInt(value, 10, 64)
	return parsed
}
