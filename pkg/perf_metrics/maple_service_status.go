package perfmetrics

import (
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"

	"github.com/samber/hot"
)

// The service status report gives signed-in users per-group availability and
// latency. Tenant-scoped observations retain fixed histogram counts and
// cache facts without channel or upstream identity.

// MaxServiceStatusGroups bounds the groups one report covers.
const MaxServiceStatusGroups = 50

// DefaultServiceStatusRange applies when the client names no range.
const DefaultServiceStatusRange = "90m"

// Every tab of the status page refreshes once a minute; callers that share a
// range and group set share one computation within this window.
const serviceStatusCacheTTL = 30 * time.Second

// ErrInvalidServiceStatusRange rejects a range outside serviceStatusRanges.
var ErrInvalidServiceStatusRange = common.NewMessage("Invalid parameters")

// serviceStatusRange is a window and its preferred bucket width. The bucket
// count is fixed per range, so the work per report does not grow with traffic.
type serviceStatusRange struct {
	windowSeconds int64
	stepSeconds   int64
}

var serviceStatusRanges = map[string]serviceStatusRange{
	"90m": {windowSeconds: 90 * 60, stepSeconds: 5 * 60},
	"24h": {windowSeconds: 24 * 3600, stepSeconds: 3600},
	"7d":  {windowSeconds: 7 * 24 * 3600, stepSeconds: 6 * 3600},
	"30d": {windowSeconds: 30 * 24 * 3600, stepSeconds: 24 * 3600},
}

var serviceStatusCache = hot.NewHotCache[string, ServiceStatus](hot.LRU, 64).
	WithTTL(serviceStatusCacheTTL).
	Build()

// ServiceStatusStats keeps raw counts so a client can tell a period without
// traffic (request_count 0) from a 0% one. Averages are null without samples;
// avg_ttft_ms only covers streamed responses.
type ServiceStatusStats struct {
	MinimumSample            int64    `json:"minimum_sample"`
	P50LatencyMs             *int64   `json:"p50_latency_ms"`
	P50TtftMs                *int64   `json:"p50_ttft_ms"`
	LatencySampleCount       int64    `json:"latency_sample_count"`
	TtftSampleCount          int64    `json:"ttft_sample_count"`
	CacheRate                *float64 `json:"cache_rate"`
	CacheReadTokens          int64    `json:"cache_read_tokens"`
	CacheTotalTokens         int64    `json:"cache_total_tokens"`
	CacheFilteredReadTokens  int64    `json:"cache_filtered_read_tokens"`
	CacheFilteredTotalTokens int64    `json:"cache_filtered_total_tokens"`
	CacheUserCount           int      `json:"cache_user_count"`
	CacheExcludedUserCount   int      `json:"cache_excluded_user_count"`

	RequestCount int64  `json:"request_count"`
	SuccessCount int64  `json:"success_count"`
	AvgLatencyMs *int64 `json:"avg_latency_ms"`
	AvgTtftMs    *int64 `json:"avg_ttft_ms"`
}

type ServiceStatusBucket struct {
	Aggregated bool  `json:"aggregated"`
	Start      int64 `json:"start"`
	ServiceStatusStats
}

// Availability totals are independent of the displayed history and latency.
type ServiceStatusAvailability struct {
	RequestCount int64 `json:"request_count"`
	SuccessCount int64 `json:"success_count"`
}

type ServiceStatusGroup struct {
	Group              string `json:"group"`
	ActiveProbeEnabled bool   `json:"active_probe_enabled"`
	ServiceStatusStats
	Availability   *ServiceStatusAvailability `json:"availability,omitempty"`
	Current        *ServiceStatusStats        `json:"current,omitempty"`
	LastProbeAt    *int64                     `json:"last_probe_at,omitempty"`
	QualityEnabled bool                       `json:"quality_enabled"`
	QualityStatus  string                     `json:"quality_status,omitempty"`
	QualityHistory []ServiceQualityEvent      `json:"quality_history,omitempty"`
	// Buckets run oldest to newest and always cover the whole window.
	Buckets []ServiceStatusBucket `json:"buckets"`
}

type ServiceStatus struct {
	AvailabilityWindowStart int64                      `json:"availability_window_start,omitempty"`
	AvailabilityWindowEnd   int64                      `json:"availability_window_end,omitempty"`
	Availability            *ServiceStatusAvailability `json:"availability,omitempty"`
	ProbeIntervalSeconds    int64                      `json:"probe_interval_seconds,omitempty"`
	QualityIntervalSeconds  int64                      `json:"quality_interval_seconds,omitempty"`
	Anchor                  int64                      `json:"anchor"`
	CoverageStart           *int64                     `json:"coverage_start"`
	DataThrough             *int64                     `json:"data_through"`
	CoverageKind            string                     `json:"coverage_kind"`
	Range                   string                     `json:"range"`
	// StepSeconds is the width of each reported bucket; BucketSeconds is the
	// storage granularity, which the step never undercuts.
	StepSeconds   int64                `json:"step_seconds"`
	BucketSeconds int64                `json:"bucket_seconds"`
	WindowStart   int64                `json:"window_start"`
	WindowEnd     int64                `json:"window_end"`
	Overall       ServiceStatusStats   `json:"overall"`
	Groups        []ServiceStatusGroup `json:"groups"`
}

// QueryServiceStatus reports the given groups over a named range.
func QueryServiceStatus(rangeKey string, groups []string) (ServiceStatus, error) {
	groups = serviceStatusGroups(groups)
	cacheKey := rangeKey + "\x00" + strings.Join(groups, "\x00")
	status, _, err := serviceStatusCache.GetWithLoaders(cacheKey, func([]string) (map[string]ServiceStatus, error) {
		status, err := buildServiceStatus(rangeKey, groups, time.Now(), perf_metrics_setting.GetBucketSeconds())
		if err != nil {
			return nil, err
		}
		return map[string]ServiceStatus{cacheKey: status}, nil
	})
	return status, err
}

// serviceStatusGroups drops the virtual auto group, whose samples are stored
// under the group it resolved to, and returns the rest sorted, deduplicated
// and capped.
func serviceStatusGroups(groups []string) []string {
	normalized := slices.DeleteFunc(slices.Clone(groups), func(group string) bool {
		return group == "" || group == "auto"
	})
	slices.Sort(normalized)
	normalized = slices.Compact(normalized)
	return normalized[:min(len(normalized), MaxServiceStatusGroups)]
}

func buildServiceStatus(rangeKey string, groups []string, now time.Time, storageSeconds int64) (ServiceStatus, error) {
	window, ok := serviceStatusRanges[rangeKey]
	if !ok {
		return ServiceStatus{}, ErrInvalidServiceStatusRange
	}
	storageSeconds = max(storageSeconds, 1)
	// A stored bucket is never split across reported buckets, so the step is
	// a whole multiple of the storage granularity (hourly storage turns 90m
	// into two hourly buckets).
	step := (max(window.stepSeconds, storageSeconds) + storageSeconds - 1) / storageSeconds * storageSeconds
	count := (window.windowSeconds + step - 1) / step
	endTs := now.Unix()
	startTs := endTs - endTs%step - (count-1)*step
	groups = serviceStatusGroups(groups)

	grouped := map[string]map[int64]counters{}
	for i := range count {
		bucketTs := startTs + i*step
		rows, err := model.GetPerfMetricGroupTotals(bucketTs, bucketTs+step, groups)
		if err != nil {
			return ServiceStatus{}, err
		}
		for _, row := range rows {
			mergeModelBucket(grouped, row.Group, bucketTs, counters{
				requestCount:   row.RequestCount,
				successCount:   row.SuccessCount,
				totalLatencyMs: row.TotalLatencyMs,
				ttftSumMs:      row.TtftSumMs,
				ttftCount:      row.TtftCount,
			})
		}
	}

	allowed := allowedGroupSet(groups)
	hotBuckets.Range(func(key, value any) bool {
		k := key.(bucketKey)
		if _, ok := allowed[k.group]; !ok || k.bucketTs < startTs || k.bucketTs > endTs {
			return true
		}
		mergeModelBucket(grouped, k.group, k.bucketTs-k.bucketTs%step, value.(*atomicBucket).snapshot())
		return true
	})

	// Only the requested groups are read back, whatever else was merged.
	status := ServiceStatus{
		Range:         rangeKey,
		StepSeconds:   step,
		BucketSeconds: storageSeconds,
		WindowStart:   startTs,
		WindowEnd:     endTs,
		Groups:        make([]ServiceStatusGroup, 0, len(groups)),
	}
	overall := counters{}
	for _, group := range groups {
		total := counters{}
		buckets := make([]ServiceStatusBucket, 0, count)
		for i := range count {
			bucketTs := startTs + i*step
			value := grouped[group][bucketTs]
			total.merge(value)
			buckets = append(buckets, ServiceStatusBucket{Start: bucketTs, ServiceStatusStats: serviceStatusStats(value)})
		}
		overall.merge(total)
		status.Groups = append(status.Groups, ServiceStatusGroup{
			Group:              group,
			ServiceStatusStats: serviceStatusStats(total),
			Buckets:            buckets,
		})
	}
	status.Overall = serviceStatusStats(overall)
	return status, nil
}

func serviceStatusStats(value counters) ServiceStatusStats {
	stats := ServiceStatusStats{RequestCount: value.requestCount, SuccessCount: value.successCount}
	if value.requestCount > 0 {
		latency := avg(value.totalLatencyMs, value.requestCount)
		stats.AvgLatencyMs = &latency
	}
	if value.ttftCount > 0 {
		ttft := avg(value.ttftSumMs, value.ttftCount)
		stats.AvgTtftMs = &ttft
	}
	return stats
}

func (c *counters) merge(value counters) {
	c.requestCount += value.requestCount
	c.successCount += value.successCount
	c.totalLatencyMs += value.totalLatencyMs
	c.ttftSumMs += value.ttftSumMs
	c.ttftCount += value.ttftCount
	c.outputTokens += value.outputTokens
	c.generationMs += value.generationMs
}
