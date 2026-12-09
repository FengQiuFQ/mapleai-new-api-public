package perfmetrics

import (
	"context"
	"maps"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type groupHealthMinute struct {
	siteID int
	group  string
	minute int64
}
type groupHealthCount struct{ requests, successes int64 }
type groupHealthSourceMinute struct {
	minute int64
	source string
}

var groupHealthSourceID = common.GetUUID()
var groupHealthMutex sync.Mutex
var groupHealthMinutes = map[groupHealthMinute]groupHealthCount{}

func recordGroupNotificationHealth(sample Sample, now int64) {
	if sample.Group == "auto" {
		return
	}
	groupHealthMutex.Lock()
	defer groupHealthMutex.Unlock()
	key := groupHealthMinute{siteID: sample.SubsiteID, group: sample.Group, minute: now - now%60}
	value := groupHealthMinutes[key]
	value.requests++
	if sample.Success {
		value.successes++
	}
	groupHealthMinutes[key] = value
}

// QueryGroupNotificationHealth counts the current partial minute and preceding
// complete minutes wholly inside the last 15 minutes. Hour buckets are never
// expanded into minute evidence. DB and local snapshots share the source key.
func QueryGroupNotificationHealth(ctx context.Context, group string, now int64) (int64, int64, error) {
	return QueryGroupNotificationTenantHealth(ctx, 0, group, now)
}

func QueryGroupNotificationTenantHealth(ctx context.Context, siteID int, group string, now int64) (int64, int64, error) {
	return QueryGroupNotificationTenantHealthWindow(ctx, siteID, group, now, 15*60)
}

// QueryGroupNotificationTenantHealthWindow shares the durable/local minute
// evidence with availability consumers which require a fresher window.
func QueryGroupNotificationTenantHealthWindow(ctx context.Context, siteID int, group string, now, windowSeconds int64) (int64, int64, error) {
	cutoff := now - windowSeconds
	start := cutoff
	if remainder := start % 60; remainder != 0 {
		start += 60 - remainder
	}
	var rows []model.GroupNotificationHealthMetric
	if err := model.DB.WithContext(ctx).Where("subsite_id = ? AND group_name = ? AND minute_ts >= ? AND minute_ts <= ?", siteID, group, start, now).Find(&rows).Error; err != nil {
		return 0, 0, err
	}
	totals := map[groupHealthSourceMinute]groupHealthCount{}
	for _, row := range rows {
		totals[groupHealthSourceMinute{row.MinuteTs, row.SourceID}] = groupHealthCount{row.RequestCount, row.SuccessCount}
	}
	groupHealthMutex.Lock()
	for key, value := range groupHealthMinutes {
		if key.siteID == siteID && key.group == group && key.minute >= start && key.minute <= now {
			totals[groupHealthSourceMinute{key.minute, model.GroupNotificationHealthSource(siteID, groupHealthSourceID)}] = value
		}
	}
	groupHealthMutex.Unlock()
	var requests, successes int64
	for _, value := range totals {
		requests += value.requests
		successes += value.successes
	}
	return requests, successes, nil
}

// The existing perf flush loop owns persistence/retry/retention. Cumulative
// per-source snapshots survive ambiguous writes without counting twice.
func flushGroupNotificationHealth(now int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	groupHealthMutex.Lock()
	for key := range groupHealthMinutes {
		if key.minute < now-30*60 {
			delete(groupHealthMinutes, key)
		}
	}
	snapshot := maps.Clone(groupHealthMinutes)
	groupHealthMutex.Unlock()
	for key, value := range snapshot {
		if ctx.Err() != nil {
			break
		}
		row := model.GroupNotificationHealthMetric{SubsiteID: key.siteID, GroupName: key.group, MinuteTs: key.minute, SourceID: groupHealthSourceID, RequestCount: value.requests, SuccessCount: value.successes}
		if err := model.UpsertGroupNotificationHealthMetric(ctx, &row); err != nil {
			common.SysError("failed to flush group notification health metrics: " + err.Error())
			continue
		}
	}
	if err := model.DB.WithContext(ctx).Where("minute_ts < ?", now-24*3600).Delete(&model.GroupNotificationHealthMetric{}).Error; err != nil {
		common.SysError("failed to prune group notification health metrics: " + err.Error())
	}
}
