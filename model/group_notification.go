package model

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// These tables contain public routing group names and event metadata, never upstream credentials.
type GroupNotificationPreference struct {
	UserID       int   `json:"-" gorm:"primaryKey"`
	Enabled      bool  `json:"enabled"`
	PriceChanges bool  `json:"price_changes"`
	Availability bool  `json:"availability"`
	Email        bool  `json:"email"`
	Bark         bool  `json:"bark"`
	UpdatedAt    int64 `json:"-"`
}
type GroupNotificationSubscription struct {
	ID               int64  `json:"-" gorm:"primaryKey"`
	UserID           int    `json:"-" gorm:"uniqueIndex:group_watch_owner;index"`
	Group            string `json:"group" gorm:"type:varchar(128);uniqueIndex:group_watch_owner"`
	Active           bool   `json:"-" gorm:"index"`
	Generation       int64  `json:"-"`
	Sequence         int64  `json:"-"`
	Initialized      bool   `json:"-"`
	PriceFingerprint string `json:"-" gorm:"type:varchar(64)"`
	Availability     string `json:"-" gorm:"type:varchar(24)"`
	CreatedAt        int64  `json:"-"`
	UpdatedAt        int64  `json:"-"`
}
type GroupNotificationEvent struct {
	ID             int64  `json:"-" gorm:"primaryKey"`
	EventKey       string `json:"-" gorm:"type:varchar(128);uniqueIndex"`
	SubscriptionID int64  `json:"-" gorm:"index"`
	UserID         int    `json:"-" gorm:"index"`
	Generation     int64  `json:"-"`
	Kind           string `json:"kind" gorm:"type:varchar(32)"`
	CreatedAt      int64  `json:"created_at" gorm:"index"`
}
type GroupNotificationDelivery struct {
	ID              int64  `json:"-" gorm:"primaryKey"`
	EventID         int64  `json:"-" gorm:"uniqueIndex:group_delivery_channel"`
	UserID          int    `json:"-" gorm:"index"`
	Channel         string `json:"channel" gorm:"type:varchar(16);uniqueIndex:group_delivery_channel"`
	State           string `json:"state" gorm:"type:varchar(24);index"`
	ClaimToken      string `json:"-" gorm:"type:varchar(64)"`
	ClaimUntil      int64  `json:"-" gorm:"index"`
	NextAttemptAt   int64  `json:"-" gorm:"index"`
	CancelRequested bool   `json:"-" gorm:"not null;default:false"`
	LastError       string `json:"-" gorm:"type:varchar(64)"`
	CreatedAt       int64  `json:"created_at" gorm:"index"`
	UpdatedAt       int64  `json:"-"`
}

var ErrGroupNotificationClaimChanged = errors.New("group notification claim changed")

func DefaultGroupNotificationPreference(userID int) GroupNotificationPreference {
	return GroupNotificationPreference{UserID: userID, Enabled: true, PriceChanges: true, Availability: true, Email: true}
}
func GetGroupNotificationPreference(db *gorm.DB, userID int) (GroupNotificationPreference, error) {
	preference := DefaultGroupNotificationPreference(userID)
	err := db.Where("user_id = ?", userID).First(&preference).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DefaultGroupNotificationPreference(userID), nil
	}
	return preference, err
}
func SaveGroupNotificationPreference(ctx context.Context, userID int, changes map[string]any, now int64) (GroupNotificationPreference, error) {
	var result GroupNotificationPreference
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockGroupNotificationPreference(tx, userID); err != nil {
			return err
		}
		changes["updated_at"] = now
		if err := tx.Model(&GroupNotificationPreference{}).Where("user_id = ?", userID).Updates(changes).Error; err != nil {
			return err
		}
		var err error
		result, err = GetGroupNotificationPreference(tx, userID)
		if err != nil {
			return err
		}
		pending := tx.Model(&GroupNotificationDelivery{}).Where("user_id = ? AND state IN ?", userID, []string{"pending", "sending", "unknown"})
		cancellation := map[string]any{"state": gorm.Expr("CASE WHEN state = ? THEN ? ELSE state END", "pending", "cancelled"), "cancel_requested": true, "updated_at": now}
		if !result.Enabled {
			return pending.Updates(cancellation).Error
		}
		excluded := tx.Where("1 = 0")
		if !result.Email {
			excluded = excluded.Or("channel = ?", "email")
		}
		if !result.Bark {
			excluded = excluded.Or("channel = ?", "bark")
		}
		if !result.PriceChanges {
			excluded = excluded.Or("event_id IN (?)", tx.Model(&GroupNotificationEvent{}).Select("id").Where("user_id = ? AND kind = ?", userID, "price_changed"))
		}
		if !result.Availability {
			excluded = excluded.Or("event_id IN (?)", tx.Model(&GroupNotificationEvent{}).Select("id").Where("user_id = ? AND kind IN ?", userID, []string{"unavailable", "recovered"}))
		}
		return pending.Where(excluded).Updates(cancellation).Error
	})
	return result, err
}

// Materialize the default before locking so opt-out and enqueue serialize even
// for an account which has never saved explicit preferences.
func lockGroupNotificationPreference(tx *gorm.DB, userID int) (GroupNotificationPreference, error) {
	preference := DefaultGroupNotificationPreference(userID)
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&preference).Error; err != nil {
		return preference, err
	}
	err := lockForUpdate(tx).Where("user_id = ?", userID).First(&preference).Error
	return preference, err
}

// InitializeGroupNotificationBaseline only affects a fresh subscription. Repeated
// subscribe requests do not consume changes that the observer has yet to process.
func InitializeGroupNotificationBaseline(ctx context.Context, userID int, group, fingerprint, availability string, now int64) error {
	return initializeGroupNotificationBaseline(DB.WithContext(ctx), userID, group, fingerprint, availability, now)
}
func initializeGroupNotificationBaseline(tx *gorm.DB, userID int, group, fingerprint, availability string, now int64) error {
	if availability == "unknown" {
		availability = ""
	}
	return tx.Model(&GroupNotificationSubscription{}).
		Where(map[string]any{"user_id": userID, "group": group, "active": true, "initialized": false}).
		Updates(map[string]any{"initialized": true, "price_fingerprint": fingerprint, "availability": availability, "sequence": gorm.Expr("sequence + 1"), "updated_at": now}).Error
}

// PruneGroupNotificationHistory bounds terminal history without deleting work
// that is pending or currently claimed by a worker.
func PruneGroupNotificationHistory(ctx context.Context, cutoff int64) error {
	db := DB.WithContext(ctx)
	var deliveryIDs []int64
	if err := db.Model(&GroupNotificationDelivery{}).Where("state IN ? AND updated_at < ?", []string{"sent", "cancelled", "unknown"}, cutoff).Order("id").Limit(500).Pluck("id", &deliveryIDs).Error; err != nil {
		return err
	}
	if len(deliveryIDs) > 0 {
		if err := db.Where("id IN ? AND state IN ?", deliveryIDs, []string{"sent", "cancelled", "unknown"}).Delete(&GroupNotificationDelivery{}).Error; err != nil {
			return err
		}
	}
	var eventIDs []int64
	if err := db.Model(&GroupNotificationEvent{}).Where("created_at < ? AND id NOT IN (?)", cutoff, db.Model(&GroupNotificationDelivery{}).Select("event_id")).Order("id").Limit(500).Pluck("id", &eventIDs).Error; err != nil {
		return err
	}
	if len(eventIDs) > 0 {
		return db.Where("id IN ? AND id NOT IN (?)", eventIDs, db.Model(&GroupNotificationDelivery{}).Select("event_id")).Delete(&GroupNotificationEvent{}).Error
	}
	return nil
}
func SetGroupNotificationSubscription(ctx context.Context, userID int, group string, active bool, now int64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return setGroupNotificationSubscription(tx, userID, group, active, now) })
}

// Activation and its initial observation commit together. Repeated follows keep
// the current cursor instead of consuming an unprocessed change.
func ActivateGroupNotificationSubscription(ctx context.Context, userID int, group, fingerprint, availability string, now int64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := setGroupNotificationSubscription(tx, userID, group, true, now); err != nil {
			return err
		}
		return initializeGroupNotificationBaseline(tx, userID, group, fingerprint, availability, now)
	})
}

func setGroupNotificationSubscription(tx *gorm.DB, userID int, group string, active bool, now int64) error {
	if !active {
		var sub GroupNotificationSubscription
		if err := lockForUpdate(tx).Where(map[string]any{"user_id": userID, "group": group}).First(&sub).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		return deactivateGroupNotificationSubscription(tx, sub, now)
	}
	sub := GroupNotificationSubscription{UserID: userID, Group: group, Active: true, Generation: 1, CreatedAt: now, UpdatedAt: now}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&sub).Error; err != nil {
		return err
	}
	return tx.Model(&GroupNotificationSubscription{}).Where(map[string]any{"user_id": userID, "group": group, "active": false}).Updates(map[string]any{"active": true, "generation": gorm.Expr("generation + 1"), "initialized": false, "availability": "", "price_fingerprint": "", "updated_at": now}).Error
}

// An obsolete access observation cannot retire a later follow generation.
func DeactivateObservedGroupNotificationSubscription(ctx context.Context, sub GroupNotificationSubscription, now int64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return deactivateGroupNotificationSubscription(tx, sub, now) })
}
func deactivateGroupNotificationSubscription(tx *gorm.DB, sub GroupNotificationSubscription, now int64) error {
	result := tx.Model(&GroupNotificationSubscription{}).Where("id = ? AND generation = ? AND active = ?", sub.ID, sub.Generation, true).Updates(map[string]any{"active": false, "updated_at": now})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return nil
	}
	return tx.Model(&GroupNotificationDelivery{}).Where("user_id = ? AND state IN ? AND event_id IN (?)", sub.UserID, []string{"pending", "sending", "unknown"}, tx.Model(&GroupNotificationEvent{}).Select("id").Where("subscription_id = ? AND generation = ?", sub.ID, sub.Generation)).Updates(map[string]any{"state": gorm.Expr("CASE WHEN state = ? THEN ? ELSE state END", "pending", "cancelled"), "cancel_requested": true, "updated_at": now}).Error
}

// ObserveGroupNotification atomically advances one subscription cursor and creates a
// unique event/outbox pair. Concurrent observers of the same sequence cannot enqueue twice.
func ObserveGroupNotification(ctx context.Context, sub GroupNotificationSubscription, fingerprint, availability string, now int64) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		preference, err := lockGroupNotificationPreference(tx, sub.UserID)
		if err != nil {
			return err
		}
		nextAvailability := availability
		if availability == "" || availability == "unknown" {
			nextAvailability = sub.Availability
		}
		result := tx.Model(&GroupNotificationSubscription{}).Where("id = ? AND active = ? AND generation = ? AND sequence = ?", sub.ID, true, sub.Generation, sub.Sequence).
			Updates(map[string]any{"price_fingerprint": fingerprint, "availability": nextAvailability, "initialized": true, "sequence": sub.Sequence + 1, "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		if !sub.Initialized || !preference.Enabled {
			return nil
		}
		kinds := []string{}
		if preference.PriceChanges && fingerprint != sub.PriceFingerprint {
			kinds = append(kinds, "price_changed")
		}
		if preference.Availability && sub.Availability != "" && nextAvailability != sub.Availability {
			if nextAvailability == "unavailable" {
				kinds = append(kinds, "unavailable")
			} else if nextAvailability == "available" {
				kinds = append(kinds, "recovered")
			}
		}
		for _, kind := range kinds {
			event := GroupNotificationEvent{EventKey: fmt.Sprintf("%d:%d:%d:%s", sub.ID, sub.Generation, sub.Sequence+1, kind), SubscriptionID: sub.ID, UserID: sub.UserID, Generation: sub.Generation, Kind: kind, CreatedAt: now}
			created := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event)
			if created.Error != nil {
				return created.Error
			}
			if created.RowsAffected == 0 {
				continue
			}
			for _, channel := range []struct {
				name    string
				enabled bool
			}{{"email", preference.Email}, {"bark", preference.Bark}} {
				if !channel.enabled {
					continue
				}
				delivery := GroupNotificationDelivery{EventID: event.ID, UserID: sub.UserID, Channel: channel.name, State: "pending", CreatedAt: now, UpdatedAt: now}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&delivery).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func ClaimGroupNotificationDelivery(ctx context.Context, id int64, claim string, now int64) (bool, error) {
	result := DB.WithContext(ctx).Model(&GroupNotificationDelivery{}).Where("id = ? AND state = ? AND next_attempt_at <= ? AND cancel_requested = ?", id, "pending", now, false).
		Updates(map[string]any{"state": "sending", "claim_token": claim, "claim_until": now + 120, "updated_at": now})
	return result.RowsAffected == 1, result.Error
}
func FinishGroupNotificationDelivery(ctx context.Context, id int64, claim, state, errorCode string, now int64) error {
	err := updateGroupNotificationClaim(ctx, id, claim, map[string]any{"state": state, "last_error": errorCode, "claim_until": 0, "updated_at": gorm.Expr("CASE WHEN updated_at > ? THEN updated_at ELSE ? END", now, now)})
	if !errors.Is(err, ErrGroupNotificationClaimChanged) {
		return err
	}
	var recorded GroupNotificationDelivery
	if readErr := DB.WithContext(ctx).First(&recorded, id).Error; readErr != nil {
		return readErr
	}
	if recorded.ClaimToken == claim && recorded.State == state && recorded.LastError == errorCode && recorded.ClaimUntil == 0 {
		return nil
	}
	return err
}

// RetryGroupNotificationDelivery only releases work known not to have entered
// transport. The original claim remains the fence even after its lease expires.
func RetryGroupNotificationDelivery(ctx context.Context, id int64, claim, errorCode string, nextAttemptAt, now int64) error {
	return updateGroupNotificationClaim(ctx, id, claim, map[string]any{"state": gorm.Expr("CASE WHEN cancel_requested = ? THEN ? ELSE ? END", true, "cancelled", "pending"), "last_error": errorCode, "claim_token": "", "claim_until": 0, "next_attempt_at": nextAttemptAt, "updated_at": gorm.Expr("CASE WHEN updated_at > ? THEN updated_at ELSE ? END", now, now)})
}

func updateGroupNotificationClaim(ctx context.Context, id int64, claim string, changes map[string]any) error {
	// Expiry preserves the original claim token. A late result from that sender
	// can settle it without replaying transport; already settled work is immutable.
	result := DB.WithContext(ctx).Model(&GroupNotificationDelivery{}).
		Where("id = ? AND claim_token = ? AND (state = ? OR (state = ? AND last_error = ? AND claim_until > 0))", id, claim, "sending", "unknown", "DELIVERY_UNCERTAIN").
		Updates(changes)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrGroupNotificationClaimChanged
	}
	return nil
}
