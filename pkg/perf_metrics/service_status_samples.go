package perfmetrics

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// Same fixed histogram buckets and overflow fallback as the pinned monitor.
var statusHistogramBounds = []int64{50, 100, 250, 500, 1000, 2000, 3000, 5000, 8000, 10000, 15000, 30000, 60000, 120000, 300000, 600000, math.MaxInt32}

type statusSampleKey struct {
	site, user   int
	group, model string
	bucket       int64
}
type statusPendingBatch struct {
	id   string
	rows []model.ServiceStatusMetric
}

var statusStoreMu sync.Mutex

var statusSamples = struct {
	sync.Mutex
	hot     map[statusSampleKey]model.ServiceStatusMetric
	pending *statusPendingBatch
}{hot: map[statusSampleKey]model.ServiceStatusMetric{}}

func sampleHistogram(value int64) []int64 {
	bins := make([]int64, len(statusHistogramBounds))
	for i, bound := range statusHistogramBounds {
		if value <= bound || i == len(statusHistogramBounds)-1 {
			bins[i] = 1
			break
		}
	}
	return bins
}

func recordServiceStatusSample(sample Sample, at int64) {
	key := statusSampleKey{site: sample.SubsiteID, user: sample.UserID, group: sample.Group, model: sample.Model, bucket: bucketStart(at)}
	delta := model.ServiceStatusMetric{SubsiteID: key.site, UserID: key.user, Group: key.group, ModelName: key.model, BucketTs: key.bucket, RequestCount: 1, FirstSampleAt: at, LastSampleAt: at}
	delta.PerformanceLatencySumMs = max(sample.LatencyMs, 0)
	if sample.HasTtft && sample.TtftMs >= 0 {
		delta.PerformanceTtftSumMs, delta.PerformanceTtftCount = sample.TtftMs, 1
	}
	if sample.OutputTokens > 0 && sample.GenerationMs > 0 {
		delta.OutputTokens, delta.GenerationMs = sample.OutputTokens, sample.GenerationMs
	}
	if sample.Success {
		delta.SuccessCount = 1
		if sample.LatencyMs >= 0 {
			delta.LatencyCount = 1
			delta.LatencySumMs = sample.LatencyMs
			delta.LatencyHistogram = sampleHistogram(sample.LatencyMs)
		}
		if sample.HasTtft && sample.TtftMs >= 0 {
			delta.TtftCount = 1
			delta.TtftSumMs = sample.TtftMs
			delta.TtftHistogram = sampleHistogram(sample.TtftMs)
		}
		if sample.CacheTotalTokens > 0 && sample.CacheReadTokens >= 0 && sample.CacheReadTokens <= sample.CacheTotalTokens {
			delta.CacheReadTokens = sample.CacheReadTokens
			delta.CacheTotalTokens = sample.CacheTotalTokens
		}
	}
	statusSamples.Lock()
	defer statusSamples.Unlock()
	value := statusSamples.hot[key]
	if value.Group == "" {
		value = delta
	} else {
		model.MergeServiceStatusMetric(&value, delta)
	}
	statusSamples.hot[key] = value
}

func flushServiceStatusSamples(currentBucket int64) {
	statusStoreMu.Lock()
	defer statusStoreMu.Unlock()
	statusSamples.Lock()
	if statusSamples.pending == nil {
		rows := []model.ServiceStatusMetric{}
		for key, value := range statusSamples.hot {
			if key.bucket < currentBucket {
				rows = append(rows, value)
				delete(statusSamples.hot, key)
			}
		}
		if len(rows) == 0 {
			statusSamples.Unlock()
			return
		}
		statusSamples.pending = &statusPendingBatch{id: common.GetUUID(), rows: rows}
	}
	batch := statusSamples.pending
	statusSamples.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := model.ApplyServiceStatusMetricBatch(ctx, batch.id, batch.rows); err != nil {
		common.SysError(common.LogText("failed to persist service status metrics: %s", err.Error()))
		return
	}
	statusSamples.Lock()
	statusSamples.pending = nil
	statusSamples.Unlock()
}

func readServiceStatusSamples(ctx context.Context, siteID int, start, end int64, groups []string) ([]model.ServiceStatusMetric, error) {
	statusStoreMu.Lock()
	defer statusStoreMu.Unlock()
	// Record owns only the short in-memory mutex, never database latency.
	statusSamples.Lock()
	memory := make([]model.ServiceStatusMetric, 0, len(statusSamples.hot))
	for _, row := range statusSamples.hot {
		row.LatencyHistogram = slices.Clone(row.LatencyHistogram)
		row.TtftHistogram = slices.Clone(row.TtftHistogram)
		memory = append(memory, row)
	}
	batch := statusSamples.pending
	statusSamples.Unlock()
	rows, err := model.GetServiceStatusMetrics(ctx, siteID, start, end, groups)
	if err != nil {
		return nil, err
	}
	allowed := allowedGroupSet(groups)
	appendRow := func(row model.ServiceStatusMetric) {
		if row.SubsiteID == siteID && row.BucketTs >= start && row.BucketTs <= end {
			if _, ok := allowed[row.Group]; ok {
				rows = append(rows, row)
			}
		}
	}
	for _, row := range memory {
		appendRow(row)
	}
	if batch != nil {
		committed, err := model.ServiceStatusBatchCommitted(ctx, batch.id)
		if err != nil {
			return nil, err
		}
		if !committed {
			for _, row := range batch.rows {
				appendRow(row)
			}
		}
	}
	return rows, nil
}

func histogramP50(bins []int64, sum, count int64) *int64 {
	total := int64(0)
	for _, n := range bins {
		total += n
	}
	if total <= 0 {
		return nil
	}
	target := (total + 1) / 2
	seen := int64(0)
	for i, n := range bins {
		seen += n
		if seen >= target && i < len(statusHistogramBounds) {
			value := statusHistogramBounds[i]
			if value == math.MaxInt32 {
				value = 600000
				if count > 0 {
					value = max(value, int64(math.Round(float64(sum)/float64(count))))
				}
			}
			return &value
		}
	}
	return nil
}

func serviceStatusCoverage(rows []model.ServiceStatusMetric) (*int64, *int64) {
	first, last := int64(0), int64(0)
	for _, row := range rows {
		if row.FirstSampleAt > 0 && (first == 0 || row.FirstSampleAt < first) {
			first = row.FirstSampleAt
		}
		last = max(last, row.LastSampleAt)
	}
	if first == 0 {
		return nil, nil
	}
	return &first, &last
}
