package perfmetrics

import (
	"context"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/model"
)

// The retained observations have minute granularity. Align only the cutoff;
// the current partial minute remains visible without inventing missing samples.
const serviceAvailabilityWindow = 72 * time.Hour

func buildServiceStatusAvailability(ctx context.Context, siteID int, groups []string, now time.Time, active bool, result ServiceStatus) (ServiceStatus, error) {
	start, end := now.Truncate(time.Minute).Add(-serviceAvailabilityWindow).Unix(), now.Unix()
	rows, err := readServiceStatusSamples(ctx, siteID, start, end, groups)
	if err != nil {
		return ServiceStatus{}, err
	}
	type minuteKey struct {
		group string
		at    int64
	}
	traffic := map[minuteKey]bool{}
	totals := map[string]ServiceStatusAvailability{}
	for _, row := range rows {
		if row.RequestCount <= 0 || row.FirstSampleAt > end || row.LastSampleAt > end {
			continue
		}
		if active && (row.FirstSampleAt < row.BucketTs || row.LastSampleAt >= row.BucketTs+60) {
			// Match the hybrid history: legacy coarse aggregates cannot identify
			// which idle minutes were observed by an independent probe.
			continue
		}
		value := totals[row.Group]
		value.RequestCount += row.RequestCount
		value.SuccessCount += row.SuccessCount
		totals[row.Group] = value
		traffic[minuteKey{row.Group, row.BucketTs}] = true
	}
	if active {
		channels, err := model.CurrentProbeChannels(ctx, siteID, groups)
		if err != nil {
			return ServiceStatus{}, err
		}
		enabled := map[string]bool{}
		for i := range channels {
			for _, group := range model.ChannelProbeGroups(&channels[i], model.ChannelProbeAvailability) {
				enabled[group] = true
			}
		}
		err = model.WalkChannelProbeSamples(ctx, siteID, groups, model.ChannelProbeAvailability, start, end, func(sample model.ChannelProbeSample) {
			if !enabled[sample.GroupName] || sample.FinishedAt <= 0 || sample.FinishedAt > end {
				return
			}
			if sample.Status != "available" && sample.Status != "unavailable" {
				return
			}
			if traffic[minuteKey{sample.GroupName, sample.StartedAt - sample.StartedAt%60}] {
				return
			}
			value := totals[sample.GroupName]
			value.RequestCount++
			if sample.Status == "available" {
				value.SuccessCount++
			}
			totals[sample.GroupName] = value
		})
		if err != nil {
			return ServiceStatus{}, err
		}
	}
	result.Groups = slices.Clone(result.Groups)
	overall := ServiceStatusAvailability{}
	for i := range result.Groups {
		value := totals[result.Groups[i].Group]
		result.Groups[i].Availability = &value
		overall.RequestCount += value.RequestCount
		overall.SuccessCount += value.SuccessCount
	}
	result.AvailabilityWindowStart, result.AvailabilityWindowEnd = start, end
	result.Availability = &overall
	return result, nil
}
