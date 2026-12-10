package perfmetrics

import (
	"context"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

type ServiceQualityEvent struct {
	EventID            string   `json:"event_id"`
	CheckedAt          int64    `json:"checked_at"`
	Status             string   `json:"status"`
	Reason             string   `json:"reason,omitempty"`
	TestedModel        string   `json:"tested_model,omitempty"`
	CandidateModel     string   `json:"candidate_model,omitempty"`
	Method             string   `json:"method,omitempty"`
	Confidence         *float64 `json:"confidence,omitempty"`
	LowConfidence      bool     `json:"low_confidence"`
	UsedSamples        int      `json:"used_samples"`
	BehaviorModel      string   `json:"behavior_model,omitempty"`
	BehaviorSimilarity *float64 `json:"behavior_similarity,omitempty"`
}

type probeStatusSamples struct {
	model.ServiceStatusMetric
	firstTokenMs []int64
}

func (samples *probeStatusSamples) merge(other probeStatusSamples) {
	model.MergeServiceStatusMetric(&samples.ServiceStatusMetric, other.ServiceStatusMetric)
	samples.firstTokenMs = append(samples.firstTokenMs, other.firstTokenMs...)
}

// Cache facts continue to describe customer traffic. Availability and latency
// describe independent probes; a tiny probe prompt cannot measure cache use.
func probeStatusStats(samples probeStatusSamples, traffic ServiceStatusStats) ServiceStatusStats {
	stats := statusStatsFromSamples([]model.ServiceStatusMetric{samples.ServiceStatusMetric})
	// Active probes retain individual measurements, so their p50 need not use
	// the coarse histogram bounds used for high-volume customer traffic.
	stats.P50TtftMs = nil
	if len(samples.firstTokenMs) > 0 {
		slices.Sort(samples.firstTokenMs)
		value := samples.firstTokenMs[(len(samples.firstTokenMs)-1)/2]
		stats.P50TtftMs = &value
	}
	stats.MinimumSample = 1
	stats.CacheRate = traffic.CacheRate
	stats.CacheReadTokens, stats.CacheTotalTokens = traffic.CacheReadTokens, traffic.CacheTotalTokens
	stats.CacheFilteredReadTokens, stats.CacheFilteredTotalTokens = traffic.CacheFilteredReadTokens, traffic.CacheFilteredTotalTokens
	stats.CacheUserCount, stats.CacheExcludedUserCount = traffic.CacheUserCount, traffic.CacheExcludedUserCount
	return stats
}

func probeSampleMetric(run model.ChannelProbeRun) probeStatusSamples {
	value := probeStatusSamples{}
	if run.Status != "available" && run.Status != "unavailable" {
		return value
	}
	value.RequestCount = 1
	if run.Status == "available" {
		value.SuccessCount, value.LatencyCount, value.LatencySumMs = 1, 1, run.LatencyMs
		value.LatencyHistogram = sampleHistogram(run.LatencyMs)
		if run.FirstTokenMs != nil && *run.FirstTokenMs >= 0 {
			value.TtftCount, value.TtftSumMs = 1, *run.FirstTokenMs
			value.TtftHistogram = sampleHistogram(*run.FirstTokenMs)
			value.firstTokenMs = []int64{*run.FirstTokenMs}
		}
	}
	return value
}

func buildActiveServiceStatus(ctx context.Context, siteID int, groups []string, now time.Time, result ServiceStatus) (ServiceStatus, error) {
	probeInterval := operation_setting.GetChannelProbeIntervalSeconds()
	if result.Range == "90m" {
		// The live view uses minute slots. Longer report ranges
		// retain their aggregate widths so a month does not create 43,200 cells.
		result.StepSeconds, result.BucketSeconds = 60, 60
		result.Anchor = now.Unix() - now.Unix()%60
		result.WindowStart = result.Anchor - 89*60
		for i := range result.Groups {
			result.Groups[i].Buckets = make([]ServiceStatusBucket, 90)
			for j := range result.Groups[i].Buckets {
				result.Groups[i].Buckets[j].Start = result.WindowStart + int64(j)*60
			}
		}
	}
	type bucketKey struct {
		group string
		at    int64
	}
	buckets := map[bucketKey]probeStatusSamples{}
	current := map[string]probeStatusSamples{}
	latest := map[string]int64{}
	seen := map[string]map[int]bool{}
	channels, err := model.CurrentProbeChannels(ctx, siteID, groups)
	if err != nil {
		return ServiceStatus{}, err
	}
	identities := map[int]string{}
	statuses := map[int]int{}
	availabilityGroups, identificationGroups := map[string]bool{}, map[string]bool{}
	for i := range channels {
		identities[channels[i].Id] = model.ChannelProbeIdentity(&channels[i])
		statuses[channels[i].Id] = channels[i].Status
		for _, group := range model.ChannelProbeGroups(&channels[i], model.ChannelProbeAvailability) {
			availabilityGroups[group] = true
		}
		for _, group := range model.ChannelProbeGroups(&channels[i], model.ChannelProbeIntelligence) {
			identificationGroups[group] = true
		}
	}
	var coverageStart, dataThrough int64
	err = model.WalkChannelProbeSamples(ctx, siteID, groups, model.ChannelProbeAvailability, min(result.WindowStart, now.Unix()-2*probeInterval-45), now.Unix(), func(sample model.ChannelProbeSample) {
		if !availabilityGroups[sample.GroupName] {
			return
		}
		if sample.Status == "running" {
			return
		}
		metric := probeSampleMetric(sample.ChannelProbeRun)
		if sample.StartedAt >= result.WindowStart {
			at := sample.StartedAt - sample.StartedAt%result.StepSeconds
			key := bucketKey{sample.GroupName, at}
			value := buckets[key]
			value.merge(metric)
			buckets[key] = value
			if coverageStart == 0 || sample.StartedAt < coverageStart {
				coverageStart = sample.StartedAt
			}
			dataThrough = max(dataThrough, sample.FinishedAt)
		}
		latest[sample.GroupName] = max(latest[sample.GroupName], sample.FinishedAt)
		if sample.FinishedAt < now.Unix()-2*probeInterval {
			return
		}
		if identities[sample.ChannelID] != sample.Fingerprint {
			return
		}
		if seen[sample.GroupName] == nil {
			seen[sample.GroupName] = map[int]bool{}
		}
		if seen[sample.GroupName][sample.ChannelID] {
			return
		}
		seen[sample.GroupName][sample.ChannelID] = true
		if sample.Status == "available" && statuses[sample.ChannelID] != common.ChannelStatusEnabled {
			return
		}
		value := current[sample.GroupName]
		value.merge(metric)
		current[sample.GroupName] = value
	})
	if err != nil {
		return ServiceStatus{}, err
	}
	result.CoverageKind, result.ProbeIntervalSeconds = "active_probes", probeInterval
	result.QualityIntervalSeconds = model.ChannelProbeIntelligenceInterval
	result.CoverageStart, result.DataThrough = nil, nil
	if coverageStart > 0 {
		result.CoverageStart = &coverageStart
	}
	if dataThrough > 0 {
		result.DataThrough = &dataThrough
	}
	var overall probeStatusSamples
	qualityEnabled := operation_setting.GetMonitorSetting().IntelligenceEnabled
	byName := map[string]*ServiceStatusGroup{}
	for i := range result.Groups {
		group := &result.Groups[i]
		group.QualityEnabled, group.QualityStatus = qualityEnabled && identificationGroups[group.Group], "unknown"
		group.QualityHistory = nil
		group.ActiveProbeEnabled = availabilityGroups[group.Group]
		byName[group.Group] = group
		if !availabilityGroups[group.Group] {
			continue
		}
		var total probeStatusSamples
		traffic := group.ServiceStatusStats
		latestTraffic := traffic
		if len(group.Buckets) > 0 {
			latestTraffic = group.Buckets[len(group.Buckets)-1].ServiceStatusStats
		}
		for j := range group.Buckets {
			bucket := &group.Buckets[j]
			sample := buckets[bucketKey{group.Group, bucket.Start}]
			bucket.ServiceStatusStats = probeStatusStats(sample, bucket.ServiceStatusStats)
			bucket.Aggregated = sample.RequestCount > 0
			total.merge(sample)
		}
		group.ServiceStatusStats = probeStatusStats(total, traffic)
		overall.merge(total)
		currentStats := probeStatusStats(current[group.Group], latestTraffic)
		group.Current = &currentStats
		if at := latest[group.Group]; at > 0 {
			group.LastProbeAt = &at
		}
	}
	result.Overall = probeStatusStats(overall, result.Overall)
	if !qualityEnabled {
		return result, nil
	}
	checked, degraded := map[string]int{}, map[string]int{}
	qualitySeen := map[string]map[int]bool{}
	err = model.WalkChannelProbeSamples(ctx, siteID, groups, model.ChannelProbeIntelligence, now.Unix()-31*24*3600, now.Unix(), func(sample model.ChannelProbeSample) {
		group := byName[sample.GroupName]
		if group == nil || !group.QualityEnabled || sample.Status == "running" || sample.Status == "unsupported" {
			return
		}
		// Match the reference's public history: incomplete attempts are
		// diagnostic records, not model verdicts.
		if sample.Status != "healthy" && sample.Status != "degraded" {
			return
		}
		if len(group.QualityHistory) < 30 {
			group.QualityHistory = append(group.QualityHistory, ServiceQualityEvent{
				EventID: sample.DispatchID, CheckedAt: sample.StartedAt, Status: sample.Status, Reason: sample.Reason,
				TestedModel: sample.PublicModelName, CandidateModel: sample.CandidateModel,
				Method: sample.DetectionMethod, Confidence: sample.Confidence, LowConfidence: sample.LowConfidence,
				UsedSamples: sample.UsedSamples, BehaviorModel: sample.BehaviorModel, BehaviorSimilarity: sample.BehaviorSimilarity,
			})
		}
		if sample.StartedAt < now.Unix()-model.ChannelProbeIntelligenceInterval-300 {
			return
		}
		if identities[sample.ChannelID] != sample.Fingerprint {
			return
		}
		if qualitySeen[sample.GroupName] == nil {
			qualitySeen[sample.GroupName] = map[int]bool{}
		}
		if qualitySeen[sample.GroupName][sample.ChannelID] {
			return
		}
		qualitySeen[sample.GroupName][sample.ChannelID] = true
		if sample.Status == "healthy" || sample.Status == "degraded" {
			checked[sample.GroupName]++
		}
		if sample.Status == "degraded" {
			degraded[sample.GroupName]++
		}
	})
	for name, count := range checked {
		if count == 0 {
			continue
		}
		byName[name].QualityStatus = "healthy"
		if degraded[name]*2 >= count {
			byName[name].QualityStatus = "suspect"
		}
	}
	return result, err
}
