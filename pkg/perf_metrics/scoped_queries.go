package perfmetrics

import (
	"context"
	"sort"

	"github.com/QuantumNous/new-api/model"
)

// Only main-site readers can use pre-scope historical aggregates. Tenant
// reports use the measured dimensions in the new store, including hot/pending
// observations; missing tenant history stays empty.
func getScopedPerfMetrics(params QueryParams, start, end int64) ([]model.PerfMetric, error) {
	if params.SubsiteID == 0 {
		return model.GetPerfMetrics(params.Model, params.Group, start, end)
	}
	rows, err := readServiceStatusSamples(context.Background(), params.SubsiteID, start, end, params.AllowedGroups)
	if err != nil {
		return nil, err
	}
	result := make([]model.PerfMetric, 0, len(rows))
	for _, row := range rows {
		if row.ModelName != params.Model || (params.Group != "" && row.Group != params.Group) {
			continue
		}
		result = append(result, model.PerfMetric{ModelName: row.ModelName, Group: row.Group, BucketTs: row.BucketTs,
			RequestCount: row.RequestCount, SuccessCount: row.SuccessCount, TotalLatencyMs: row.PerformanceLatencySumMs,
			TtftSumMs: row.PerformanceTtftSumMs, TtftCount: row.PerformanceTtftCount, OutputTokens: row.OutputTokens, GenerationMs: row.GenerationMs})
	}
	return result, nil
}

func getScopedPerfSummaryBuckets(siteID int, start, end int64, groups []string) ([]model.PerfMetricSummaryBucket, error) {
	if siteID == 0 {
		return model.GetPerfMetricsSummaryBucketsAll(start, end, groups)
	}
	rows, err := readServiceStatusSamples(context.Background(), siteID, start, end, groups)
	if err != nil {
		return nil, err
	}
	result := make([]model.PerfMetricSummaryBucket, 0, len(rows))
	for _, row := range rows {
		if row.ModelName == "" {
			continue
		}
		result = append(result, model.PerfMetricSummaryBucket{ModelName: row.ModelName, BucketTs: row.BucketTs,
			RequestCount: row.RequestCount, SuccessCount: row.SuccessCount, TotalLatencyMs: row.PerformanceLatencySumMs,
			OutputTokens: row.OutputTokens, GenerationMs: row.GenerationMs})
	}
	return result, nil
}

func getScopedRecentPerfBuckets(siteID int, name string, start, end int64, groups []string, limit int) ([]model.PerfMetricSummaryBucket, error) {
	if siteID == 0 {
		return model.GetRecentPerfMetricSuccessBuckets(name, start, end, groups, limit)
	}
	rows, err := getScopedPerfSummaryBuckets(siteID, start, end, groups)
	if err != nil {
		return nil, err
	}
	hours := map[int64]model.PerfMetricSummaryBucket{}
	for _, row := range rows {
		if row.ModelName != name || row.RequestCount <= 0 {
			continue
		}
		hour := row.BucketTs - row.BucketTs%3600
		value := hours[hour]
		value.ModelName, value.BucketTs = name, hour
		value.RequestCount += row.RequestCount
		value.SuccessCount += row.SuccessCount
		hours[hour] = value
	}
	result := make([]model.PerfMetricSummaryBucket, 0, len(hours))
	for _, row := range hours {
		result = append(result, row)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].BucketTs > result[j].BucketTs })
	return result[:min(len(result), max(limit, 0))], nil
}
