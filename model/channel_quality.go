package model

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/chanshui"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

var ErrChannelQualityChanged = errors.New("quality plan or channel changed; refresh before retrying")

const ChannelQualityPauseKey = "chanshui_quality_pauses"
const channelQualityStatusReason = "quality_audit"

// Audit responses are bounded at 2 MiB by the client. MySQL TEXT is only
// 64 KiB, so JSON evidence/state uses LONGTEXT there and TEXT on SQLite/PG.
type ChannelQualityJSON string

func (ChannelQualityJSON) GormDataType() string { return "text" }
func (ChannelQualityJSON) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "mysql" {
		return "longtext"
	}
	return "text"
}

type ChannelQualityPlan struct {
	ID              int64              `json:"id" gorm:"primaryKey"`
	ChannelID       int                `json:"channel_id" gorm:"index"`
	Name            string             `json:"name" gorm:"type:varchar(128)"`
	Model           string             `json:"model" gorm:"type:varchar(128)"`
	Enabled         bool               `json:"enabled" gorm:"index"`
	IntervalMinutes int                `json:"interval_minutes"`
	ConfigJSON      string             `json:"config_json" gorm:"type:text"`
	StateJSON       ChannelQualityJSON `json:"-"`
	Revision        int64              `json:"revision"`
	NextRunAt       int64              `json:"next_run_at" gorm:"index"`
	LeaseID         string             `json:"-" gorm:"type:varchar(36)"`
	LeaseUntil      int64              `json:"-"`
	LastStatus      string             `json:"last_status" gorm:"type:varchar(16)"`
	LastMessage     string             `json:"last_message" gorm:"type:varchar(512)"`
	CreatedAt       int64              `json:"created_at"`
	UpdatedAt       int64              `json:"updated_at"`
}

type ChannelQualityResult struct {
	ID         int64              `json:"id" gorm:"primaryKey"`
	PlanID     int64              `json:"plan_id" gorm:"index"`
	ChannelID  int                `json:"channel_id" gorm:"index"`
	Status     string             `json:"status" gorm:"type:varchar(16)"`
	Message    string             `json:"message" gorm:"type:varchar(512)"`
	Report     ChannelQualityJSON `json:"report"`
	StartedAt  int64              `json:"started_at"`
	FinishedAt int64              `json:"finished_at" gorm:"index"`
}

type ChannelQualityGate struct {
	ID            int `gorm:"primaryKey"`
	NextAllowedAt int64
}

func ChannelQualityMigrationModels() []any {
	return []any{&ChannelQualityPlan{}, &ChannelQualityResult{}, &ChannelQualityGate{}}
}

func (plan *ChannelQualityPlan) Config() (chanshui.Config, error) {
	var cfg chanshui.Config
	err := common.Unmarshal([]byte(plan.ConfigJSON), &cfg)
	if err == nil {
		err = cfg.Normalize(plan.Model)
	}
	return cfg, err
}

func (plan *ChannelQualityPlan) AuditState() (*chanshui.State, error) {
	if plan.StateJSON == "" || plan.StateJSON == "{}" {
		return nil, nil
	}
	var state chanshui.State
	if err := common.Unmarshal([]byte(plan.StateJSON), &state); err != nil {
		return nil, err
	}
	return &state, nil
}

func SaveChannelQualityPlan(ctx context.Context, plan *ChannelQualityPlan) error {
	plan.Name, plan.Model = strings.TrimSpace(plan.Name), strings.TrimSpace(plan.Model)
	if plan.ChannelID <= 0 || plan.Name == "" || len(plan.Name) > 128 || plan.Model == "" || len(plan.Model) > 128 || plan.IntervalMinutes < 1 || plan.IntervalMinutes > 10080 {
		return errors.New("invalid quality plan")
	}
	cfg, err := plan.Config()
	if err != nil {
		return err
	}
	raw, err := common.Marshal(cfg)
	if err != nil {
		return err
	}
	plan.ConfigJSON = string(raw)
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var channel Channel
		if err := MainChannelScope(tx).First(&channel, plan.ChannelID).Error; err != nil {
			return err
		}
		if !SupportsChannelQualityAudit(&channel) {
			return errors.New("quality plans require a single directly configured API key")
		}
		now := common.GetTimestamp()
		if plan.ID == 0 {
			plan.Revision, plan.CreatedAt, plan.UpdatedAt, plan.NextRunAt = 1, now, now, now
			plan.StateJSON, plan.LeaseID, plan.LeaseUntil = "", "", 0
			return tx.Create(plan).Error
		}
		var existing ChannelQualityPlan
		if err := lockForUpdate(tx).First(&existing, plan.ID).Error; err != nil {
			return err
		}
		if existing.ChannelID != plan.ChannelID || existing.Revision != plan.Revision {
			return ErrChannelQualityChanged
		}
		result := tx.Model(&ChannelQualityPlan{}).Where("id = ? AND revision = ?", plan.ID, plan.Revision).Updates(map[string]any{
			"name": plan.Name, "model": plan.Model, "enabled": plan.Enabled, "interval_minutes": plan.IntervalMinutes,
			"config_json": plan.ConfigJSON, "revision": plan.Revision + 1, "updated_at": now,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrChannelQualityChanged
		}
		plan.Revision++
		return nil
	})
}

func ListChannelQualityPlans(ctx context.Context) ([]ChannelQualityPlan, error) {
	var rows []ChannelQualityPlan
	err := DB.WithContext(ctx).Order("id DESC").Limit(500).Find(&rows).Error
	return rows, err
}

func ClaimDueChannelQualityPlan(ctx context.Context, now int64) (*ChannelQualityPlan, error) {
	var claimed *ChannelQualityPlan
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var plan ChannelQualityPlan
		err := lockForUpdate(tx).Where("enabled = ? AND next_run_at <= ? AND lease_until <= ?", true, now, now).Order("next_run_at, id").First(&plan).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		lease := common.GetUUID()
		result := tx.Model(&ChannelQualityPlan{}).Where("id = ? AND lease_until <= ? AND revision = ?", plan.ID, now, plan.Revision).Updates(map[string]any{"lease_id": lease, "lease_until": now + 120})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			plan.LeaseID, plan.LeaseUntil = lease, now+120
			claimed = &plan
		}
		return nil
	})
	return claimed, err
}

func StoreChannelQualityState(ctx context.Context, plan *ChannelQualityPlan, state *chanshui.State) error {
	var raw []byte
	if state != nil {
		var err error
		raw, err = common.Marshal(state)
		if err != nil {
			return err
		}
	}
	result := DB.WithContext(ctx).Model(&ChannelQualityPlan{}).Where("id = ? AND lease_id = ?", plan.ID, plan.LeaseID).Update("state_json", string(raw))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		var current ChannelQualityPlan
		if err := DB.WithContext(ctx).Select("lease_id", "state_json").First(&current, plan.ID).Error; err != nil {
			return err
		}
		if current.LeaseID != plan.LeaseID || string(current.StateJSON) != string(raw) {
			return ErrChannelQualityChanged
		}
	}
	plan.StateJSON = ChannelQualityJSON(raw)
	return nil
}

func DeferChannelQualityPlan(ctx context.Context, plan *ChannelQualityPlan, delay time.Duration) error {
	delay = min(max(delay, time.Second), 24*time.Hour)
	result := DB.WithContext(ctx).Model(&ChannelQualityPlan{}).Where("id = ? AND lease_id = ?", plan.ID, plan.LeaseID).Updates(map[string]any{"next_run_at": common.GetTimestamp() + int64(delay/time.Second), "lease_id": "", "lease_until": 0})
	if result.Error == nil && result.RowsAffected != 1 {
		return ErrChannelQualityChanged
	}
	return result.Error
}

func ReserveChannelQualityCreate(ctx context.Context, delay time.Duration) (bool, error) {
	now := common.GetTimestamp()
	if err := DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&ChannelQualityGate{ID: 1}).Error; err != nil {
		return false, err
	}
	result := DB.WithContext(ctx).Model(&ChannelQualityGate{}).Where("id = ? AND next_allowed_at <= ?", 1, now).Update("next_allowed_at", now+int64(min(max(delay, time.Minute), 24*time.Hour)/time.Second))
	return result.RowsAffected == 1, result.Error
}

func DelayChannelQualityCreate(ctx context.Context, delay time.Duration) error {
	next := common.GetTimestamp() + int64(min(max(delay, time.Minute), 24*time.Hour)/time.Second)
	return DB.WithContext(ctx).Model(&ChannelQualityGate{}).Where("id = ? AND next_allowed_at < ?", 1, next).Update("next_allowed_at", next).Error
}

func RunChannelQualityPlanNow(ctx context.Context, id, revision int64) error {
	now := common.GetTimestamp()
	result := DB.WithContext(ctx).Model(&ChannelQualityPlan{}).Where("id = ? AND revision = ? AND enabled = ? AND lease_until <= ?", id, revision, true, now).Update("next_run_at", now)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		var count int64
		if err := DB.WithContext(ctx).Model(&ChannelQualityPlan{}).Where("id = ? AND revision = ? AND enabled = ? AND lease_until <= ? AND next_run_at = ?", id, revision, true, now, now).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return ErrChannelQualityChanged
		}
	}
	return nil
}

func DeleteChannelQualityPlan(ctx context.Context, id, revision int64) error {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		var plan ChannelQualityPlan
		if err := DB.WithContext(ctx).Select("channel_id").First(&plan, id).Error; err != nil {
			return err
		}
		lock := sqliteChannelKeyLock(plan.ChannelID)
		lock.Lock()
		defer lock.Unlock()
	}
	changed := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var plan ChannelQualityPlan
		if err := lockForUpdate(tx).First(&plan, id).Error; err != nil {
			return err
		}
		if plan.Revision != revision || plan.LeaseUntil > common.GetTimestamp() {
			return ErrChannelQualityChanged
		}
		var channel Channel
		if err := lockForUpdate(MainChannelScope(tx)).First(&channel, plan.ChannelID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if channel.Id != 0 {
			var err error
			changed, err = applyChannelQualityPause(tx, &channel, strconv.FormatInt(plan.ID, 10), false)
			if err != nil {
				return err
			}
		}
		return tx.Delete(&plan).Error
	})
	if err == nil && changed {
		BumpSyncTopic(SyncTopicChannels)
	}
	return err
}

func HasChannelQualityPause(channel *Channel) bool {
	if channel == nil {
		return false
	}
	pauses, _ := channel.GetOtherInfo()[ChannelQualityPauseKey].(map[string]any)
	return len(pauses) > 0
}

func SupportsChannelQualityAudit(channel *Channel) bool {
	if channel == nil || channel.ChannelInfo.IsMultiKey || strings.TrimSpace(channel.Key) == "" || strings.ContainsAny(channel.Key, "\r\n") || strings.HasPrefix(strings.TrimSpace(channel.Key), "{") {
		return false
	}
	switch channel.Type {
	case constant.ChannelTypeOpenAI, constant.ChannelTypeAnthropic, constant.ChannelTypeOpenRouter,
		constant.ChannelTypeMoonshot, constant.ChannelTypePerplexity, constant.ChannelTypeSiliconFlow,
		constant.ChannelTypeMistral, constant.ChannelTypeDeepSeek, constant.ChannelTypeXai, constant.ChannelTypeNewAPI:
		return true
	default:
		return false
	}
}

// Finish commits the redacted result, state retirement, schedule and all
// per-plan pause owners in the same transaction. Changed credentials/configs
// retain an unknown result and never resume a channel from old audit evidence.
func FinishChannelQualityPlan(ctx context.Context, plan *ChannelQualityPlan, fingerprint string, result *ChannelQualityResult) error {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(plan.ChannelID)
		lock.Lock()
		defer lock.Unlock()
	}
	changed := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current ChannelQualityPlan
		if err := lockForUpdate(tx).First(&current, plan.ID).Error; err != nil {
			return err
		}
		if current.LeaseID != plan.LeaseID {
			return ErrChannelQualityChanged
		}
		var channel Channel
		if err := lockForUpdate(tx).First(&channel, plan.ChannelID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if channel.Id == 0 || channel.SubsiteID != 0 || current.Revision != plan.Revision || !current.Enabled || fingerprint == "" || fingerprint != ChannelQualityIdentity(&channel) {
			result.Status, result.Message = "unknown", "The channel or quality policy changed during this audit"
		}
		if result.Status == "audit_fail" || result.Status == "audit_pass" {
			var err error
			changed, err = applyChannelQualityPause(tx, &channel, strconv.FormatInt(plan.ID, 10), result.Status == "audit_fail")
			if err != nil {
				return err
			}
		}
		result.PlanID, result.ChannelID = plan.ID, plan.ChannelID
		if err := tx.Create(result).Error; err != nil {
			return err
		}
		updated := tx.Model(&ChannelQualityPlan{}).Where("id = ? AND lease_id = ?", plan.ID, plan.LeaseID).Updates(map[string]any{
			"state_json": "", "lease_id": "", "lease_until": 0, "last_status": result.Status, "last_message": result.Message,
			"next_run_at": common.GetTimestamp() + int64(current.IntervalMinutes)*60, "updated_at": common.GetTimestamp(),
		})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return ErrChannelQualityChanged
		}
		return nil
	})
	if err == nil && changed {
		BumpSyncTopic(SyncTopicChannels)
	}
	return err
}

func applyChannelQualityPause(tx *gorm.DB, channel *Channel, owner string, paused bool) (bool, error) {
	info := channel.GetOtherInfo()
	pauses, _ := info[ChannelQualityPauseKey].(map[string]any)
	if pauses == nil {
		pauses = map[string]any{}
	}
	if paused {
		pauses[owner] = common.GetTimestamp()
	} else {
		delete(pauses, owner)
	}
	info[ChannelQualityPauseKey] = pauses
	oldStatus := channel.Status
	if len(pauses) > 0 && channel.Status == common.ChannelStatusEnabled {
		channel.Status = common.ChannelStatusAutoDisabled
		info["status_reason"], info["status_time"] = channelQualityStatusReason, common.GetTimestamp()
	} else if len(pauses) == 0 && channel.Status == common.ChannelStatusAutoDisabled && info["status_reason"] == channelQualityStatusReason {
		channel.Status = common.ChannelStatusEnabled
		info["status_reason"], info["status_time"] = "", common.GetTimestamp()
	}
	channel.SetOtherInfo(info)
	if err := tx.Model(&Channel{}).Where("id = ?", channel.Id).Updates(map[string]any{"status": channel.Status, "other_info": channel.OtherInfo}).Error; err != nil {
		return false, err
	}
	if oldStatus != channel.Status {
		if err := tx.Model(&Ability{}).Where("channel_id = ?", channel.Id).Update("enabled", channel.Status == common.ChannelStatusEnabled).Error; err != nil {
			return false, err
		}
	}
	return oldStatus != channel.Status, nil
}

func ChannelQualityIdentity(channel *Channel) string {
	if channel == nil {
		return ""
	}
	value := struct {
		ChannelID, Type, SubsiteID        int
		Key, Base, Other, Settings, Extra string
		Header, Mapping                   *string
	}{channel.Id, channel.Type, channel.SubsiteID, channel.Key, channel.GetBaseURL(), channel.Other, channel.OtherSettings, pointerValue(channel.Setting), channel.HeaderOverride, channel.ModelMapping}
	raw, err := common.Marshal(value)
	if err != nil {
		return ""
	}
	return chanshui.Fingerprint(string(raw))
}

func pointerValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
