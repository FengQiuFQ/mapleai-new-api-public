package service

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

type groupVisibilityObservation struct {
	availability string
	since        int64
	observedAt   int64
}

// Unknown evidence or a missed monitoring interval interrupts a continuous
// streak, but never reverses the currently published visibility by itself.
func (state *groupVisibilityObservation) observe(availability string, now int64, hidden bool, maximumGap ...int64) bool {
	gap := int64(90)
	if len(maximumGap) > 0 {
		gap = maximumGap[0]
	}
	if availability != "available" && availability != "unavailable" {
		state.availability, state.since, state.observedAt = "", 0, now
		return hidden
	}
	if state.availability != availability || now < state.observedAt || now-state.observedAt > gap {
		state.availability, state.since = availability, now
	}
	state.observedAt = now
	if !hidden && availability == "unavailable" && now-state.since >= 10*60 {
		return true
	}
	if hidden && availability == "available" && now-state.since >= 2*60 {
		return false
	}
	return hidden
}

func groupVisibilityKey(siteID int, group string) string {
	return strconv.Itoa(siteID) + ":" + group
}

// IsGroupPubliclyVisible affects discovery only. Authorization, established
// API keys, routing and billing continue to use their existing group policy.
func IsGroupPubliclyVisible(group string) bool {
	return IsGroupPubliclyVisibleForTenant(0, group)
}

func IsGroupPubliclyVisibleForTenant(siteID int, group string) bool {
	if system_setting.GetGroupDisplay(group).Hidden {
		return false
	}
	monitoring := perf_metrics_setting.GetSetting().Enabled || operation_setting.GetMonitorSetting().ActiveMonitorEnabled
	return !monitoring || !system_setting.IsGroupAutomaticallyHidden(groupVisibilityKey(siteID, group))
}

// FilterPubliclyVisibleGroups returns a discovery projection without mutating
// the authorization or ordered routing snapshot supplied by the caller.
func FilterPubliclyVisibleGroups(siteID int, groups []string) []string {
	visible := make([]string, 0, len(groups))
	for _, group := range groups {
		if IsGroupPubliclyVisibleForTenant(siteID, group) {
			visible = append(visible, group)
		}
	}
	return visible
}

var groupVisibilityMonitor = struct {
	sync.Mutex
	states map[string]groupVisibilityObservation
}{states: map[string]groupVisibilityObservation{}}

// Explicit administrator recovery clears only automatic discovery hiding.
// A manual catalog hide, another tenant and unrelated routes remain intact.
func ResetChannelGroupVisibility(channel *model.Channel) error {
	groupVisibilityMonitor.Lock()
	defer groupVisibilityMonitor.Unlock()
	hidden := system_setting.GetAutomaticallyHiddenGroups()
	changed := false
	for group := range strings.SplitSeq(channel.Group, ",") {
		key := groupVisibilityKey(channel.SubsiteID, strings.TrimSpace(group))
		delete(groupVisibilityMonitor.states, key)
		if hidden[key] {
			delete(hidden, key)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	encoded, err := common.Marshal(hidden)
	if err != nil {
		return err
	}
	return model.UpdateOptionsBulk(map[string]string{"group_catalog.auto_hidden": string(encoded)})
}

// RefreshGroupVisibility reuses health counters and the existing task runner.
// Only transitions are persisted, under their own option key, so administrator
// edits to group descriptions, manual hiding or prices are never overwritten.
func RefreshGroupVisibility(ctx context.Context, now int64) (err error) {
	if !perf_metrics_setting.GetSetting().Enabled && !operation_setting.GetMonitorSetting().ActiveMonitorEnabled {
		return nil
	}
	groupVisibilityMonitor.Lock()
	defer groupVisibilityMonitor.Unlock()
	defer func() {
		if err != nil {
			for key := range groupVisibilityMonitor.states {
				groupVisibilityMonitor.states[key] = groupVisibilityObservation{observedAt: now}
			}
		}
	}()
	type target struct {
		siteID int
		group  string
	}
	targets := make([]target, 0)
	for group := range ratio_setting.GetGroupRatioCopy() {
		if group != "auto" {
			targets = append(targets, target{group: group})
		}
	}
	var tenantGroups []model.SubsiteGroupConfig
	if err := model.DB.WithContext(ctx).Select("subsite_id", "route").Where("enabled = ?", true).Find(&tenantGroups).Error; err != nil {
		return err
	}
	for _, group := range tenantGroups {
		targets = append(targets, target{group.SubsiteID, group.Route})
	}
	previous := system_setting.GetAutomaticallyHiddenGroups()
	hidden := maps.Clone(previous)
	if hidden == nil {
		hidden = map[string]bool{}
	}
	active := make(map[string]bool, len(targets))
	for _, item := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		key := groupVisibilityKey(item.siteID, item.group)
		availability, observedAt, err := groupTenantAvailabilityEvidence(ctx, item.siteID, item.group, now, 2*60)
		if err != nil {
			return err
		}
		// A disabled/missing route is a configuration fact, not a failed
		// probe. Keep its diagnostics but omit it from every public catalog.
		sites := []int{0}
		if item.siteID > 0 {
			sites = append(sites, item.siteID)
		}
		channels := model.DB.Model(&model.Channel{}).Select("id").Where("subsite_id IN ? AND status = ?", sites, common.ChannelStatusEnabled)
		var enabled int64
		if err := model.DB.WithContext(ctx).Model(&model.Ability{}).Where(map[string]any{"group": item.group, "enabled": true}).Where("channel_id IN (?)", channels).Count(&enabled).Error; err != nil {
			return err
		}
		if enabled == 0 {
			active[key], hidden[key] = true, true
			delete(groupVisibilityMonitor.states, key)
			continue
		}
		if availability == "disabled" {
			delete(hidden, key)
			delete(groupVisibilityMonitor.states, key)
			continue
		}
		active[key] = true
		state := groupVisibilityMonitor.states[key]
		gap := int64(90)
		if operation_setting.GetMonitorSetting().ActiveMonitorEnabled {
			gap = 2 * operation_setting.GetChannelProbeIntervalSeconds()
		}
		if state.observe(availability, observedAt, hidden[key], gap) {
			hidden[key] = true
		} else {
			delete(hidden, key)
		}
		groupVisibilityMonitor.states[key] = state
	}
	for key := range groupVisibilityMonitor.states {
		if !active[key] {
			delete(groupVisibilityMonitor.states, key)
		}
	}
	for key := range hidden {
		if !active[key] {
			delete(hidden, key)
		}
	}
	if maps.Equal(previous, hidden) {
		return nil
	}
	encoded, err := common.Marshal(hidden)
	if err != nil {
		return err
	}
	return model.UpdateOptionsBulk(map[string]string{"group_catalog.auto_hidden": string(encoded)})
}

type groupVisibilityHandler struct{}

func (groupVisibilityHandler) Type() string { return "group_visibility" }
func (groupVisibilityHandler) Enabled() bool {
	return perf_metrics_setting.GetSetting().Enabled || operation_setting.GetMonitorSetting().ActiveMonitorEnabled
}
func (groupVisibilityHandler) Interval() time.Duration { return 30 * time.Second }
func (groupVisibilityHandler) NewPayload() any         { return nil }
func (groupVisibilityHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	err := RefreshGroupVisibility(ctx, common.GetTimestamp())
	status, message := model.SystemTaskStatusSucceeded, ""
	if err != nil {
		status, message = model.SystemTaskStatusFailed, "Group visibility processing failed"
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, status, nil, message); err != nil {
		common.SysError(fmt.Sprintf("group visibility task completion failed: %v", err))
	}
}

func init() { RegisterSystemTaskHandler(groupVisibilityHandler{}) }
