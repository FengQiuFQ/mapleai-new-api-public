package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CyberPolicyEvent stores only confirmed policy metadata, never prompts or responses.
// The notification intent is committed together with the account decision.
type CyberPolicyEvent struct {
	ID            int64  `gorm:"primaryKey"`
	EventKey      string `gorm:"type:varchar(64);uniqueIndex"`
	SubsiteID     int    `gorm:"index:idx_cyber_account_window,priority:1;index:idx_cyber_account_ban,priority:1"`
	UserID        int    `gorm:"index:idx_cyber_account_window,priority:2;index:idx_cyber_account_ban,priority:2"`
	RouteGroup    string `gorm:"type:varchar(128);index:idx_cyber_account_window,priority:3"`
	AuthVersion   int64
	CreatedAt     int64 `gorm:"index:idx_cyber_account_window,priority:4"`
	ChannelID     int
	Model         string `gorm:"type:varchar(128)"`
	Category      string `gorm:"type:varchar(32)"`
	TriggerCount  int64
	BanThreshold  int
	WindowMinutes int
	Banned        bool   `gorm:"index:idx_cyber_account_ban,priority:3"`
	DeliveryState string `gorm:"type:varchar(16);index:idx_cyber_mail_ready,priority:1"`
	NextAttemptAt int64  `gorm:"index:idx_cyber_mail_ready,priority:2"`
	LeaseUntil    int64
	LeaseOwner    string `gorm:"type:varchar(64)"`
	Attempts      int

	RequestAuthVersion int64 `gorm:"-" json:"-"`
}

func RecordCyberPolicyEvent(ctx context.Context, event CyberPolicyEvent, policy types.CyberPolicySettings) (*CyberPolicyEvent, error) {
	if !policy.Enabled {
		return nil, nil
	}
	if event.UserID <= 0 || len(event.EventKey) != 64 || event.RouteGroup == "" || event.Category != "cyber_policy" || policy.BanThreshold < 1 || policy.WindowMinutes < 1 || policy.NotifyEvery < 0 {
		return nil, errors.New("invalid Cyber policy event")
	}
	var sessions []UserSession
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", event.UserID, event.SubsiteID).First(&user).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled {
			return nil
		}
		// The user lock serializes decisions even when requests finish out of order.
		event.CreatedAt = time.Now().Unix()
		var lastBan CyberPolicyEvent
		if err := tx.Select("id", "auth_version").Where("subsite_id = ? AND user_id = ? AND banned = ?", event.SubsiteID, event.UserID, true).Order("id DESC").Limit(1).Find(&lastBan).Error; err != nil {
			return err
		}
		if lastBan.ID > 0 && event.RequestAuthVersion > 0 && event.RequestAuthVersion <= lastBan.AuthVersion {
			return nil
		}
		event.AuthVersion = user.AuthVersion
		event.BanThreshold, event.WindowMinutes = policy.BanThreshold, policy.WindowMinutes
		event.DeliveryState = "none"
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected == 0 {
			event.ID = 0
			return nil
		}
		// A restored account starts a new policy cycle. Ordinary credential
		// rotation must not let an enabled account reset its trigger budget.
		if err := tx.Model(&CyberPolicyEvent{}).Where("subsite_id = ? AND user_id = ? AND route_group = ? AND id > ? AND created_at >= ? AND created_at <= ?", event.SubsiteID, event.UserID, event.RouteGroup, lastBan.ID, event.CreatedAt-int64(policy.WindowMinutes)*60, event.CreatedAt).Count(&event.TriggerCount).Error; err != nil {
			return err
		}
		event.Banned = event.TriggerCount >= int64(policy.BanThreshold) && user.Role < common.RoleAdminUser
		if event.Banned {
			if _, err := IncrementUserAuthVersionWithTx(tx, user.Id); err != nil {
				return err
			}
			if err := tx.Model(&User{}).Where("id = ?", user.Id).Updates(map[string]any{"status": common.UserStatusDisabled, "access_token": nil}).Error; err != nil {
				return err
			}
			if err := tx.Where("user_id = ? AND status = ?", user.Id, UserSessionStatusActive).Find(&sessions).Error; err != nil {
				return err
			}
			if err := tx.Model(&UserSession{}).Where("user_id = ? AND status = ?", user.Id, UserSessionStatusActive).Updates(map[string]any{"status": UserSessionStatusRevoked, "revoked_at": event.CreatedAt, "revoked_reason": "cyber_policy"}).Error; err != nil {
				return err
			}
			if err := tx.Where("user_id = ?", user.Id).Delete(&UserAccessToken{}).Error; err != nil {
				return err
			}
		}
		if (event.Banned && policy.NotifyOnBan) || (!event.Banned && policy.NotifyEvery > 0 && event.TriggerCount%int64(policy.NotifyEvery) == 0) {
			event.DeliveryState, event.NextAttemptAt = "pending", event.CreatedAt
		}
		return tx.Save(&event).Error
	})
	if err != nil || event.ID == 0 {
		return nil, err
	}
	if event.Banned {
		for _, err := range []error{PublishUserAuthCache(event.UserID), InvalidateUserTokensCache(event.UserID)} {
			if err != nil {
				common.SysError(fmt.Sprintf("Cyber policy account cache invalidation failed: %v", err))
			}
		}
		for i := range sessions {
			sessions[i].Status, sessions[i].RevokedAt, sessions[i].RevokedReason = UserSessionStatusRevoked, event.CreatedAt, "cyber_policy"
			if err := writeUserSessionCache(sessions[i].cacheEntry(), time.Time{}); err != nil {
				common.SysError(fmt.Sprintf("Cyber policy session cache invalidation failed: %v", err))
			}
		}
	}
	return &event, nil
}
