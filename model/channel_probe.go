package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ChannelProbeAvailability         = "availability"
	ChannelProbeIntelligence         = "intelligence"
	ChannelProbeIntelligenceInterval = int64(2 * 60 * 60)
)

// Zero preserves the original aligned two-hour cadence for existing channels.
func ChannelIntelligenceIntervalSeconds(channel *Channel) int64 {
	minutes := channel.GetOtherSettings().ModelDetectionIntervalMinutes
	if minutes < 1 || minutes > 1440 {
		return ChannelProbeIntelligenceInterval
	}
	return int64(minutes) * 60
}

func ChannelIntelligenceProbeSlot(channel *Channel, now int64) int64 {
	interval := ChannelIntelligenceIntervalSeconds(channel)
	return now - (now+8*60*60)%interval
}

// Availability follows the configured catalog, preferring a current TestModel.
// Identification randomly selects a supported
// candidate at dispatch, once per aligned two-hour slot. A single detection
// keeps the same model for every sample and never changes customer requests.
func ChannelProbeModel(channel *Channel, kind string) string {
	if kind == ChannelProbeIntelligence {
		eligible := channelIntelligenceProbeModels(channel)
		if len(eligible) == 0 {
			return ""
		}
		return eligible[rand.IntN(len(eligible))]
	}
	if candidates := ChannelAvailabilityProbeModels(channel); len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}

// Availability probes must stay inside the current routing catalog. A saved
// test model can outlive a channel edit and is not evidence that the route is down.
func ChannelAvailabilityProbeModels(channel *Channel) []string {
	models := make([]string, 0)
	for _, candidate := range channel.GetModels() {
		if name := strings.TrimSpace(candidate); name != "" && !slices.Contains(models, name) {
			models = append(models, name)
		}
	}
	if preferred := strings.TrimSpace(pointerValue(channel.TestModel)); slices.Contains(models, preferred) {
		models = append([]string{preferred}, slices.Delete(slices.Clone(models), slices.Index(models, preferred), slices.Index(models, preferred)+1)...)
	}
	return models
}

func channelIntelligenceProbeModels(channel *Channel) []string {
	models := channel.GetModels()
	eligible := make([]string, 0, len(models))
	for _, candidate := range models {
		candidate = strings.TrimSpace(candidate)
		switch strings.TrimPrefix(strings.ToLower(candidate), "openai/") {
		case "gpt-6.1-sol", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-astra":
			if !slices.Contains(eligible, candidate) {
				eligible = append(eligible, candidate)
			}
		}
	}
	return eligible
}

func ChannelProbeEnabled(channel *Channel, kind string) bool {
	if channel == nil || channel.Status == common.ChannelStatusManuallyDisabled {
		return false
	}
	settings := channel.GetOtherSettings()
	if kind == ChannelProbeIntelligence {
		if (settings.ModelDetectionEnabled != nil && !*settings.ModelDetectionEnabled) || len(channelIntelligenceProbeModels(channel)) == 0 {
			return false
		}
		for group := range strings.SplitSeq(channel.Group, ",") {
			platform := system_setting.GetGroupPlatform(strings.TrimSpace(group))
			if platform == "" || platform == "openai" {
				return true
			}
		}
		return false
	}
	return kind == ChannelProbeAvailability && (settings.AvailabilityProbeEnabled == nil || *settings.AvailabilityProbeEnabled)
}

// Probe records never retain response text, prompts, URLs or credentials.
// Membership is captured at dispatch, so moving a channel cannot transfer its
// historical observations into a different group or tenant.
type ChannelProbeRun struct {
	ID                 int64  `gorm:"primaryKey"`
	ChannelID          int    `gorm:"uniqueIndex:ux_channel_probe_slot,priority:1;not null"`
	Kind               string `gorm:"size:20;uniqueIndex:ux_channel_probe_slot,priority:2;not null;index:idx_channel_probe_query,priority:2"`
	Slot               int64  `gorm:"uniqueIndex:ux_channel_probe_slot,priority:3;not null;index"`
	SubsiteID          int    `gorm:"not null;index:idx_channel_probe_query,priority:1"`
	StartedAt          int64  `gorm:"index;index:idx_channel_probe_query,priority:3"`
	DispatchID         string `gorm:"size:36"`
	FinishedAt         int64
	Status             string `gorm:"size:20"`
	Reason             string `gorm:"size:64"`
	ModelName          string `gorm:"size:255"`
	Fingerprint        string `gorm:"size:64"`
	LatencyMs          int64
	FirstTokenMs       *int64
	PublicModelName    string `gorm:"size:255"`
	DetectionMethod    string `gorm:"size:24"`
	CandidateModel     string `gorm:"size:128"`
	Confidence         *float64
	LowConfidence      bool
	UsedSamples        int
	ProbeRequests      int
	BehaviorModel      string `gorm:"size:128"`
	BehaviorSimilarity *float64
	ReferenceVersion   string `gorm:"size:40"`

	// Captured at dispatch so recovery checks never become reported availability.
	// Legacy rows lack this evidence and are excluded from the availability total.
	AvailabilityEligible bool
}

type ChannelProbeGroup struct {
	RunID     int64  `gorm:"primaryKey;autoIncrement:false"`
	GroupName string `gorm:"size:64;primaryKey;index"`
}

func ChannelProbeMigrationModels() []any {
	return []any{&ChannelProbeRun{}, &ChannelProbeGroup{}}
}

func ChannelProbeIdentity(channel *Channel) string {
	value := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", ChannelQualityIdentity(channel), channel.Group, channel.Models, pointerValue(channel.TestModel), pointerValue(channel.ParamOverride))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value)))
}

// The unique slot is reserved before the network call. An uncertain/crashed
// attempt is not resubmitted by another process during the same interval.
func ClaimChannelProbe(ctx context.Context, channel *Channel, kind string, slot, now int64, modelName string) (*ChannelProbeRun, bool, error) {
	if !ChannelProbeEnabled(channel, kind) || (kind == ChannelProbeIntelligence && !slices.Contains(channelIntelligenceProbeModels(channel), modelName)) {
		return nil, false, nil
	}
	groups := ChannelProbeGroups(channel, kind)
	if len(groups) == 0 {
		return nil, false, nil
	}
	run := &ChannelProbeRun{ChannelID: channel.Id, SubsiteID: channel.SubsiteID, Kind: kind, Slot: slot, StartedAt: now, Status: "running", ModelName: modelName, Fingerprint: ChannelProbeIdentity(channel), DispatchID: common.GetUUID()}
	run.AvailabilityEligible = channel.Status == common.ChannelStatusEnabled && !HasChannelQualityPause(channel)
	claimed := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(run)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		var stored ChannelProbeRun
		if err := tx.Where("channel_id = ? AND kind = ? AND slot = ?", channel.Id, kind, slot).First(&stored).Error; err != nil {
			return err
		}
		if stored.DispatchID != run.DispatchID {
			return nil
		}
		claimed = true
		for _, name := range groups {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&ChannelProbeGroup{RunID: run.ID, GroupName: name}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return run, claimed && err == nil, err
}

// Public channels are routing groups. A shared physical route is probed once
// for all of its groups. Monitor switches belong to the physical channel.
func ChannelProbeGroups(channel *Channel, kind string) []string {
	groups := make([]string, 0)
	if !ChannelProbeEnabled(channel, kind) {
		return groups
	}
	for group := range strings.SplitSeq(channel.Group, ",") {
		group = strings.TrimSpace(group)
		if group == "" || group == "auto" {
			continue
		}
		if platform := system_setting.GetGroupPlatform(group); kind == ChannelProbeIntelligence && platform != "" && platform != "openai" {
			continue
		}
		groups = append(groups, group)
	}
	return groups
}

func FinishChannelProbe(ctx context.Context, run *ChannelProbeRun) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var channel Channel
		err := lockForUpdate(tx).First(&channel, run.ChannelID).Error
		if err != nil && err != gorm.ErrRecordNotFound {
			return err
		}
		if channel.Id == 0 || channel.SubsiteID != run.SubsiteID || channel.Status == common.ChannelStatusManuallyDisabled || ChannelProbeIdentity(&channel) != run.Fingerprint {
			run.Status, run.Reason = "inconclusive", "configuration_changed"
		}
		result := tx.Model(&ChannelProbeRun{}).Where("id = ? AND status = ?", run.ID, "running").Updates(map[string]any{
			"status": run.Status, "reason": run.Reason, "finished_at": run.FinishedAt,
			"model_name": run.ModelName,
			"latency_ms": run.LatencyMs, "first_token_ms": run.FirstTokenMs,
			"public_model_name": run.PublicModelName, "detection_method": run.DetectionMethod,
			"candidate_model": run.CandidateModel, "confidence": run.Confidence, "low_confidence": run.LowConfidence,
			"used_samples": run.UsedSamples, "probe_requests": run.ProbeRequests,
			"behavior_model": run.BehaviorModel, "behavior_similarity": run.BehaviorSimilarity, "reference_version": run.ReferenceVersion,
		})
		if result.Error != nil || result.RowsAffected == 0 || run.Kind != ChannelProbeAvailability || run.FinishedAt <= 0 || run.Reason == "configuration_changed" || run.Reason == "probe_cancelled" {
			return result.Error
		}
		updates := map[string]any{"test_time": run.FinishedAt}
		if run.Status == "available" {
			updates["response_time"] = run.LatencyMs
		}
		return tx.Model(&Channel{}).Where("id = ? AND (test_time IS NULL OR test_time <= ?)", channel.Id, run.FinishedAt).Updates(updates).Error
	})
}

type ChannelProbeSample struct {
	ChannelProbeRun
	GroupName string
}

// Walk bounds memory even for the 30-day report. Public serializers only see
// aggregate DTOs built by the caller, never these internal rows.
func WalkChannelProbeSamples(ctx context.Context, siteID int, groups []string, kind string, start, end int64, visit func(ChannelProbeSample)) error {
	if len(groups) == 0 {
		return nil
	}
	sites := []int{0}
	if siteID > 0 {
		sites = append(sites, siteID)
	}
	runs := DB.Model(&ChannelProbeRun{}).Where("subsite_id IN ? AND kind = ? AND started_at >= ? AND started_at <= ?", sites, kind, start, end)
	if kind == ChannelProbeAvailability {
		// Task interruption is diagnostic data, not a newer health measurement.
		runs = runs.Where("reason IS NULL OR reason <> ?", "probe_cancelled")
	}
	memberships := DB.Model(&ChannelProbeGroup{}).Where("group_name IN ?", groups)
	rows, err := DB.WithContext(ctx).Table("(?) AS probes", runs).
		Select("probes.*, memberships.group_name").
		Joins("JOIN (?) AS memberships ON memberships.run_id = probes.id", memberships).
		Order("probes.started_at DESC, probes.id DESC").Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sample ChannelProbeSample
		if err := DB.ScanRows(rows, &sample); err != nil {
			return err
		}
		visit(sample)
	}
	return rows.Err()
}

func CleanupChannelProbes(ctx context.Context, cutoff int64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		old := tx.Model(&ChannelProbeRun{}).Select("id").Where("started_at < ?", cutoff)
		if err := tx.Where("run_id IN (?)", old).Delete(&ChannelProbeGroup{}).Error; err != nil {
			return err
		}
		return tx.Where("started_at < ?", cutoff).Delete(&ChannelProbeRun{}).Error
	})
}

func CurrentProbeChannels(ctx context.Context, siteID int, groups []string) ([]Channel, error) {
	sites := []int{0}
	if siteID > 0 {
		sites = append(sites, siteID)
	}
	abilities := DB.Model(&Ability{}).Select("DISTINCT channel_id").Where(map[string]any{"group": groups})
	var channels []Channel
	err := DB.WithContext(ctx).Where("subsite_id IN ? AND status <> ?", sites, common.ChannelStatusManuallyDisabled).Where("id IN (?)", abilities).Find(&channels).Error
	return channels, err
}

func GroupProbeAvailability(ctx context.Context, siteID int, group string, now int64) (string, error) {
	availability, _, err := GroupProbeEvidence(ctx, siteID, group, now)
	return availability, err
}

// A restart does not erase a confirmed outage. Unknown results, changed
// configuration and missed probe intervals interrupt the failure streak;
// interrupted tasks do not replace an actual measurement.
func ChannelProbeFailureSince(ctx context.Context, channel *Channel, now int64) (int64, error) {
	gap := 2 * operation_setting.GetChannelProbeIntervalSeconds()
	var runs []ChannelProbeRun
	err := DB.WithContext(ctx).Select("started_at", "finished_at", "status", "probe_requests").
		Where("channel_id = ? AND kind = ? AND fingerprint = ?", channel.Id, ChannelProbeAvailability, ChannelProbeIdentity(channel)).
		Where("started_at >= ? AND started_at <= ? AND status <> ?", max(now-10*60-gap, channelProbeManualRecoveryAt(channel)), now, "running").
		Where("reason IS NULL OR reason <> ?", "probe_cancelled").
		Order("started_at DESC, id DESC").Find(&runs).Error
	if err != nil || len(runs) == 0 {
		return 0, err
	}
	models := len(ChannelAvailabilityProbeModels(channel))
	if runs[0].Status != "unavailable" || runs[0].FinishedAt < now-gap || (models > 1 && runs[0].ProbeRequests < models) {
		return 0, nil
	}
	since := runs[0].StartedAt
	for _, run := range runs[1:] {
		if run.Status != "unavailable" || since-run.StartedAt > gap || (models > 1 && run.ProbeRequests < models) {
			break
		}
		since = run.StartedAt
	}
	return since, nil
}

func channelProbeManualRecoveryAt(channel *Channel) int64 {
	var info struct {
		Reason string `json:"status_reason"`
		At     int64  `json:"status_time"`
	}
	if common.UnmarshalJsonStr(channel.OtherInfo, &info) == nil && strings.HasPrefix(info.Reason, "manual") {
		return info.At
	}
	return 0
}

func GroupProbeEvidence(ctx context.Context, siteID int, group string, now int64) (string, int64, error) {
	channels, err := CurrentProbeChannels(ctx, siteID, []string{group})
	if err != nil {
		return "", 0, err
	}
	identities := map[int]string{}
	for i := range channels {
		if ChannelProbeEnabled(&channels[i], ChannelProbeAvailability) {
			identities[channels[i].Id] = ChannelProbeIdentity(&channels[i])
		}
	}
	if len(identities) == 0 {
		return "disabled", now, nil
	}
	latest := map[int]ChannelProbeRun{}
	freshness := 2 * operation_setting.GetChannelProbeIntervalSeconds()
	err = WalkChannelProbeSamples(ctx, siteID, []string{group}, ChannelProbeAvailability, now-freshness-45, now, func(sample ChannelProbeSample) {
		if sample.Status == "running" || sample.FinishedAt < now-freshness || latest[sample.ChannelID].ID != 0 {
			return
		}
		if identities[sample.ChannelID] == sample.Fingerprint {
			latest[sample.ChannelID] = sample.ChannelProbeRun
		}
	})
	if err != nil {
		return "", 0, err
	}
	failed := 0
	var availableAt, unavailableAt int64
	for _, channel := range channels {
		value := latest[channel.Id]
		if value.StartedAt < channelProbeManualRecoveryAt(&channel) {
			continue
		}
		if value.Status == "available" && channel.Status == common.ChannelStatusEnabled {
			availableAt = max(availableAt, value.StartedAt)
		}
		if value.Status == "unavailable" {
			failed++
			if unavailableAt == 0 || value.StartedAt < unavailableAt {
				unavailableAt = value.StartedAt
			}
		}
	}
	if availableAt > 0 {
		return "available", availableAt, nil
	}
	if failed == len(identities) {
		return "unavailable", unavailableAt, nil
	}
	return "unknown", now, nil
}
