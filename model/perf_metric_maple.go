package model

// PerfMetricGroupTotal is one group's perf_metrics counters summed over every
// model in a time range. perf_metrics has no channel column, so neither does
// this projection.
type PerfMetricGroupTotal struct {
	Group          string `gorm:"column:group"`
	RequestCount   int64
	SuccessCount   int64
	TotalLatencyMs int64
	TtftSumMs      int64
	TtftCount      int64
}

// GetPerfMetricGroupTotals sums the counters of the listed groups for buckets
// starting in [startTs, endTs). An empty group list reads nothing.
func GetPerfMetricGroupTotals(startTs int64, endTs int64, groups []string) ([]PerfMetricGroupTotal, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	var totals []PerfMetricGroupTotal
	err := DB.Model(&PerfMetric{}).
		Select(commonGroupCol+", SUM(request_count) AS request_count, SUM(success_count) AS success_count, SUM(total_latency_ms) AS total_latency_ms, SUM(ttft_sum_ms) AS ttft_sum_ms, SUM(ttft_count) AS ttft_count").
		Where("bucket_ts >= ? AND bucket_ts < ?", startTs, endTs).
		Where(commonGroupCol+" IN ?", groups).
		Group(commonGroupCol).
		Find(&totals).Error
	return totals, err
}
