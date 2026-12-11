package perfmetrics

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
)

// Tenant scope is server-derived. New observations are independent of the
// legacy unscoped perf_metrics table; historical averages are not p50 samples.
func QueryServiceStatusForTenant(ctx context.Context, siteID int, rangeKey string, groups []string) (ServiceStatus, error) {
	groups = serviceStatusGroups(groups)
	active := operation_setting.GetMonitorSetting().ActiveMonitorEnabled
	key := fmt.Sprintf("tenant:%d:%s:%t:%t:%s", siteID, rangeKey, active, operation_setting.GetMonitorSetting().IntelligenceEnabled, strings.Join(groups, "\x00"))
	result, _, err := serviceStatusCache.GetWithLoaders(key, func([]string) (map[string]ServiceStatus, error) {
		now := time.Now()
		value, err := buildScopedServiceStatus(ctx, siteID, rangeKey, groups, now, perf_metrics_setting.GetBucketSeconds())
		if err == nil && active {
			value, err = buildActiveServiceStatus(ctx, siteID, groups, now, value)
		}
		if err == nil {
			value, err = buildServiceStatusAvailability(ctx, siteID, groups, now, active, value)
		}
		if err != nil {
			return nil, err
		}
		return map[string]ServiceStatus{key: value}, nil
	})
	return result, err
}

func buildScopedServiceStatus(ctx context.Context, siteID int, rangeKey string, groups []string, now time.Time, storageSeconds int64) (ServiceStatus, error) {
	window, ok := serviceStatusRanges[rangeKey]
	if !ok {
		return ServiceStatus{}, ErrInvalidServiceStatusRange
	}
	storageSeconds = max(storageSeconds, 1)
	step := (max(window.stepSeconds, storageSeconds) + storageSeconds - 1) / storageSeconds * storageSeconds
	count := (window.windowSeconds + step - 1) / step
	end := now.Unix()
	start := end - end%step - (count-1)*step
	rows, err := readServiceStatusSamples(ctx, siteID, start, end, groups)
	if err != nil {
		return ServiceStatus{}, err
	}
	result := ServiceStatus{Range: rangeKey, StepSeconds: step, BucketSeconds: storageSeconds, WindowStart: start, WindowEnd: end, Anchor: end - end%step, Groups: make([]ServiceStatusGroup, 0, len(groups)), CoverageKind: "observed_samples"}
	result.CoverageStart, result.DataThrough = serviceStatusCoverage(rows)
	type key struct {
		group string
		at    int64
	}
	byBucket := map[key][]model.ServiceStatusMetric{}
	for _, row := range rows {
		k := key{row.Group, row.BucketTs - row.BucketTs%step}
		byBucket[k] = append(byBucket[k], row)
	}
	for _, group := range groups {
		entry := ServiceStatusGroup{Group: group, Buckets: make([]ServiceStatusBucket, 0, count)}
		all := []model.ServiceStatusMetric{}
		for i := range count {
			at := start + i*step
			samples := byBucket[key{group, at}]
			all = append(all, samples...)
			entry.Buckets = append(entry.Buckets, ServiceStatusBucket{Start: at, Aggregated: len(samples) > 0, ServiceStatusStats: statusStatsFromSamples(samples)})
		}
		entry.ServiceStatusStats = statusStatsFromSamples(all)
		result.Groups = append(result.Groups, entry)
	}
	result.Overall = statusStatsFromSamples(rows)
	return result, nil
}

func statusStatsFromSamples(rows []model.ServiceStatusMetric) ServiceStatusStats {
	total := model.ServiceStatusMetric{}
	users := map[int]cacheTokens{}
	for _, row := range rows {
		model.MergeServiceStatusMetric(&total, row)
		if row.UserID > 0 && row.CacheTotalTokens > 0 {
			old := users[row.UserID]
			users[row.UserID] = cacheTokens{read: old.read + row.CacheReadTokens, total: old.total + row.CacheTotalTokens}
		}
	}
	stats := ServiceStatusStats{MinimumSample: 50, RequestCount: total.RequestCount, SuccessCount: total.SuccessCount, LatencySampleCount: total.LatencyCount, TtftSampleCount: total.TtftCount}
	if total.LatencyCount > 0 {
		value := total.LatencySumMs / total.LatencyCount
		stats.AvgLatencyMs = &value
	}
	if total.TtftCount > 0 {
		value := total.TtftSumMs / total.TtftCount
		stats.AvgTtftMs = &value
	}
	stats.P50LatencyMs = histogramP50(total.LatencyHistogram, total.LatencySumMs, total.LatencyCount)
	stats.P50TtftMs = histogramP50(total.TtftHistogram, total.TtftSumMs, total.TtftCount)
	applyCacheStats(&stats, filterCacheOutliers(users))
	return stats
}
