package perfmetrics

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/modelfingerprint"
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

// Cache facts always describe customer traffic. Availability and timing use
// real requests where present and independent probes during idle minutes.
func probeStatusStats(samples probeStatusSamples, traffic ServiceStatusStats) ServiceStatusStats {
	stats := statusStatsFromSamples([]model.ServiceStatusMetric{samples.ServiceStatusMetric})
	// An all-probe set has exact measurements; mixed traffic retains the
	// request-weighted histogram used by the passive monitor.
	if len(samples.firstTokenMs) > 0 && int64(len(samples.firstTokenMs)) == samples.TtftCount {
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
	value.FirstSampleAt, value.LastSampleAt = run.StartedAt, run.FinishedAt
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
	result.Groups = slices.Clone(result.Groups)
	for i := range result.Groups {
		result.Groups[i].Buckets = slices.Clone(result.Groups[i].Buckets)
	}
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
	trafficBuckets := map[bucketKey]probeStatusSamples{}
	currentTraffic := map[string]probeStatusSamples{}
	rows, err := readServiceStatusSamples(ctx, siteID, result.WindowStart, now.Unix(), groups)
	if err != nil {
		return ServiceStatus{}, err
	}
	for _, row := range rows {
		// Legacy hour/5-minute aggregates cannot establish minute observations.
		if row.FirstSampleAt < row.BucketTs || row.LastSampleAt >= row.BucketTs+60 {
			continue
		}
		key := bucketKey{row.Group, row.BucketTs}
		value := trafficBuckets[key]
		value.merge(probeStatusSamples{ServiceStatusMetric: row})
		trafficBuckets[key] = value
		if row.FirstSampleAt >= now.Unix()-probeInterval {
			value = currentTraffic[row.Group]
			value.merge(probeStatusSamples{ServiceStatusMetric: row})
			currentTraffic[row.Group] = value
		}
	}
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
	err = model.WalkChannelProbeSamples(ctx, siteID, groups, model.ChannelProbeAvailability, min(result.WindowStart, now.Unix()-2*probeInterval-45), now.Unix(), func(sample model.ChannelProbeSample) {
		if !availabilityGroups[sample.GroupName] {
			return
		}
		if sample.Status == "running" {
			return
		}
		metric := probeSampleMetric(sample.ChannelProbeRun)
		if sample.StartedAt >= result.WindowStart {
			minute := sample.StartedAt - sample.StartedAt%60
			if trafficBuckets[bucketKey{sample.GroupName, minute}].RequestCount == 0 {
				key := bucketKey{sample.GroupName, sample.StartedAt - sample.StartedAt%result.StepSeconds}
				value := buckets[key]
				value.merge(metric)
				buckets[key] = value
			}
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
	// Choose the source per minute before rolling up longer ranges. One busy
	// minute must not erase the idle checks from the rest of an hour or day.
	for minute, sample := range trafficBuckets {
		key := bucketKey{minute.group, minute.at - minute.at%result.StepSeconds}
		value := buckets[key]
		value.merge(sample)
		buckets[key] = value
	}
	result.CoverageKind, result.ProbeIntervalSeconds = "hybrid", probeInterval
	result.QualityIntervalSeconds = model.ChannelProbeIntelligenceInterval
	result.CoverageStart, result.DataThrough = nil, nil
	var overall probeStatusSamples
	qualityEnabled := operation_setting.GetMonitorSetting().IntelligenceEnabled
	byName := map[string]*ServiceStatusGroup{}
	for i := range result.Groups {
		group := &result.Groups[i]
		group.QualityEnabled, group.QualityStatus = qualityEnabled && identificationGroups[group.Group], "unknown"
		group.QualityHistory = nil
		group.ActiveProbeEnabled = availabilityGroups[group.Group]
		byName[group.Group] = group
		var total probeStatusSamples
		traffic := group.ServiceStatusStats
		latestTraffic := traffic
		if len(group.Buckets) > 0 {
			latestTraffic = group.Buckets[len(group.Buckets)-1].ServiceStatusStats
		}
		for j := range group.Buckets {
			bucket := &group.Buckets[j]
			key := bucketKey{group.Group, bucket.Start}
			sample := buckets[key]
			bucket.ServiceStatusStats = probeStatusStats(sample, bucket.ServiceStatusStats)
			bucket.Aggregated = sample.RequestCount > 0
			total.merge(sample)
		}
		group.ServiceStatusStats = probeStatusStats(total, traffic)
		overall.merge(total)
		currentSample := currentTraffic[group.Group]
		if currentSample.RequestCount == 0 && availabilityGroups[group.Group] {
			currentSample = current[group.Group]
		}
		currentStats := probeStatusStats(currentSample, latestTraffic)
		group.Current = &currentStats
		if at := max(latest[group.Group], currentSample.LastSampleAt); at > 0 {
			group.LastProbeAt = &at
		}
	}
	result.Overall = probeStatusStats(overall, result.Overall)
	if overall.FirstSampleAt > 0 {
		result.CoverageStart = &overall.FirstSampleAt
	}
	if overall.LastSampleAt > 0 {
		result.DataThrough = &overall.LastSampleAt
	}
	if !qualityEnabled {
		return result, nil
	}
	qualityBySlot := map[string]map[int64]model.ChannelProbeSample{}
	err = model.WalkChannelProbeSamples(ctx, siteID, groups, model.ChannelProbeIntelligence, now.Unix()-31*24*3600, now.Unix(), func(sample model.ChannelProbeSample) {
		group := byName[sample.GroupName]
		if group == nil || !group.QualityEnabled || (sample.Status != "healthy" && sample.Status != "degraded" && sample.Status != "inconclusive") {
			return
		}
		if sample.FinishedAt <= 0 || sample.Reason == "configuration_changed" || sample.UsedSamples <= 0 || sample.CandidateModel == "" {
			return
		}
		if sample.Confidence == nil && (sample.ReferenceVersion != modelfingerprint.ReferenceVersion || sample.Reason != "partial_ranking") {
			return
		}
		if sample.Confidence != nil && (math.IsNaN(*sample.Confidence) || math.IsInf(*sample.Confidence, 0) || *sample.Confidence <= 0 || *sample.Confidence > 1) {
			return
		}
		if qualityBySlot[sample.GroupName] == nil {
			qualityBySlot[sample.GroupName] = map[int64]model.ChannelProbeSample{}
		}
		previous, exists := qualityBySlot[sample.GroupName][sample.Slot]
		if exists {
			currentReference := sample.ReferenceVersion == modelfingerprint.ReferenceVersion
			previousReference := previous.ReferenceVersion == modelfingerprint.ReferenceVersion
			if previousReference && !currentReference {
				return
			}
			if currentReference == previousReference && previous.Confidence == nil && sample.Confidence == nil {
				return
			}
			if currentReference == previousReference && previous.Confidence != nil && (sample.Confidence == nil || *previous.Confidence >= *sample.Confidence) {
				return
			}
		}
		qualityBySlot[sample.GroupName][sample.Slot] = sample
	})
	if err != nil {
		return ServiceStatus{}, err
	}
	for name, slots := range qualityBySlot {
		group := byName[name]
		samples := make([]model.ChannelProbeSample, 0, len(slots))
		for _, sample := range slots {
			samples = append(samples, sample)
		}
		slices.SortFunc(samples, func(a, b model.ChannelProbeSample) int {
			return cmp.Compare(b.Slot, a.Slot)
		})
		for i, sample := range samples[:min(len(samples), 30)] {
			// Apply the current comparison policy to historical verdicts without
			// rewriting stored observations or changing their confidence.
			sample.CandidateModel = modelfingerprint.IdentificationModelLabel(sample.CandidateModel)
			sample.LowConfidence = sample.LowConfidence || sample.Confidence == nil || *sample.Confidence <= .60
			if modelfingerprint.ModelMeetsRequest(sample.ModelName, sample.CandidateModel) {
				sample.Status, sample.Reason = "healthy", ""
			} else {
				sample.Status, sample.Reason = "degraded", "model_mismatch"
			}
			group.QualityHistory = append(group.QualityHistory, ServiceQualityEvent{
				EventID: sample.DispatchID, CheckedAt: sample.StartedAt, Status: sample.Status, Reason: sample.Reason,
				TestedModel: sample.PublicModelName, CandidateModel: sample.CandidateModel,
				Method: sample.DetectionMethod, Confidence: sample.Confidence, LowConfidence: sample.LowConfidence,
				UsedSamples: sample.UsedSamples, BehaviorModel: sample.BehaviorModel, BehaviorSimilarity: sample.BehaviorSimilarity,
			})
			if i == 0 && !sample.LowConfidence && sample.StartedAt >= now.Unix()-model.ChannelProbeIntelligenceInterval-300 && identities[sample.ChannelID] == sample.Fingerprint {
				if sample.Status == "healthy" {
					group.QualityStatus = "healthy"
				} else if sample.Status == "degraded" {
					group.QualityStatus = "suspect"
				}
			}
		}
	}
	return result, nil
}
