package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// SubscriptionRequestIdentity contains only server-selected billing facts.
// No credential is persisted in a recoverable request or asynchronous task.
type SubscriptionRequestIdentity struct {
	RequestID string
	UserID    int
	TokenID   int
	Group     string
	Model     string
}

func validSubscriptionRequest(identity SubscriptionRequestIdentity) bool {
	return identity.UserID > 0 && identity.TokenID >= 0 && identity.RequestID != "" && len(identity.RequestID) <= 64 && strings.TrimSpace(identity.RequestID) == identity.RequestID && len(identity.Group) <= 64 && len(identity.Model) <= 255
}

func subscriptionRequestMatches(record *SubscriptionPreConsumeRecord, identity SubscriptionRequestIdentity) bool {
	return record.AccountingVersion == 1 && record.UserId == identity.UserID && record.TokenId == identity.TokenID && record.GroupName == identity.Group && record.ModelName == identity.Model
}

func subscriptionRequestSnapshot(sub *UserSubscription, record *SubscriptionPreConsumeRecord) {
	record.PoolResetTime, record.PoolGeneration = sub.LastResetTime, sub.PoolGeneration
	record.DailyWindowStart, record.DailyGeneration = sub.DailyWindowStart, sub.DailyGeneration
	record.WeeklyWindowStart, record.WeeklyGeneration = sub.WeeklyWindowStart, sub.WeeklyGeneration
	record.MonthlyWindowStart, record.MonthlyGeneration = sub.MonthlyWindowStart, sub.MonthlyGeneration
}

// applySubscriptionRequestDelta changes only the quota generations admitted by
// this receipt. A late refund never credits the next day's new allowance.
func applySubscriptionRequestDelta(sub *UserSubscription, record *SubscriptionPreConsumeRecord, delta int64, admission bool) error {
	for _, pool := range []struct {
		used                                                                      *int64
		limit, currentStart, admittedStart, currentGeneration, admittedGeneration int64
	}{
		{&sub.AmountUsed, sub.AmountTotal, sub.LastResetTime, record.PoolResetTime, sub.PoolGeneration, record.PoolGeneration},
		{&sub.DailyUsed, sub.DailyLimit, sub.DailyWindowStart, record.DailyWindowStart, sub.DailyGeneration, record.DailyGeneration},
		{&sub.WeeklyUsed, sub.WeeklyLimit, sub.WeeklyWindowStart, record.WeeklyWindowStart, sub.WeeklyGeneration, record.WeeklyGeneration},
		{&sub.MonthlyUsed, sub.MonthlyLimit, sub.MonthlyWindowStart, record.MonthlyWindowStart, sub.MonthlyGeneration, record.MonthlyGeneration},
	} {
		if pool.used != &sub.AmountUsed && pool.limit == 0 || pool.currentStart != pool.admittedStart || pool.currentGeneration != pool.admittedGeneration {
			continue
		}
		if delta > 0 && *pool.used > int64(common.MaxWalletQuota)-delta {
			return errors.New("subscription usage is out of range")
		}
		next := max(*pool.used+delta, 0)
		if admission && pool.limit > 0 && next > pool.limit {
			return fmt.Errorf("subscription quota insufficient, need=%d", delta)
		}
		*pool.used = next
	}
	return nil
}

func lockSubscriptionRequestToken(tx *gorm.DB, identity SubscriptionRequestIdentity) (*Token, error) {
	if identity.TokenID == 0 {
		return nil, nil
	}
	var token Token
	if err := lockForUpdate(tx.Unscoped()).Where("id = ? AND user_id = ?", identity.TokenID, identity.UserID).First(&token).Error; err != nil {
		return nil, err
	}
	return &token, nil
}

func adjustSubscriptionRequestTokenTx(tx *gorm.DB, token *Token, delta int64, admission bool) error {
	if token == nil || delta == 0 {
		return nil
	}
	if delta > int64(common.MaxWalletQuota) || delta < -int64(common.MaxWalletQuota) || admission && !token.UnlimitedQuota && int64(token.RemainQuota) < delta {
		return ErrSubscriptionTokenQuota
	}
	return tx.Unscoped().Model(token).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota - ?", delta), "used_quota": gorm.Expr("used_quota + ?", delta), "accessed_time": common.GetTimestamp()}).Error
}

// ReserveSubscriptionRequest selects the actual route's subscription and holds
// all quota windows and the API key quota in one database transaction.
func ReserveSubscriptionRequest(identity SubscriptionRequestIdentity, amount int64) (*SubscriptionPreConsumeResult, error) {
	if !validSubscriptionRequest(identity) || amount <= 0 || amount > int64(common.MaxWalletQuota) {
		return nil, errors.New("invalid subscription request")
	}
	result := &SubscriptionPreConsumeResult{}
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		// Serialize initial requests for the same user, including request-ID
		// insertions, without relying on a failed unique insert in PostgreSQL.
		var user User
		if err := lockForUpdate(tx).First(&user, identity.UserID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled {
			return ErrSubscriptionRequestConflict
		}
		var existing SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).Where("request_id = ?", identity.RequestID).First(&existing).Error; err == nil {
			if !subscriptionRequestMatches(&existing, identity) || existing.PreConsumed != amount || existing.Status == "refunded" {
				return ErrSubscriptionRequestConflict
			}
			var sub UserSubscription
			if err := tx.First(&sub, existing.UserSubscriptionId).Error; err != nil {
				return err
			}
			*result = SubscriptionPreConsumeResult{UserSubscriptionId: sub.Id, PreConsumed: existing.Charged, AmountTotal: sub.AmountTotal, AmountUsedBefore: sub.AmountUsed, AmountUsedAfter: sub.AmountUsed}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now := getDBTimestampTx(tx)
		var candidates []UserSubscription
		if err := subscriptionRouteQuery(lockForUpdate(tx).Where("user_id = ? AND status = ? AND start_time <= ? AND end_time > ?", identity.UserID, "active", now, now), identity.Group).Order("end_time, id").Find(&candidates).Error; err != nil {
			return err
		}
		if len(candidates) == 0 {
			return errors.New("no active subscription")
		}
		for _, candidate := range candidates {
			sub := candidate
			if err := maybeResetUserSubscriptionTx(tx, &sub, now); err != nil {
				return err
			}
			maintainSubscriptionWindows(&sub, now, true)
			record := SubscriptionPreConsumeRecord{RequestId: identity.RequestID, UserId: identity.UserID, TokenId: identity.TokenID, GroupName: identity.Group, ModelName: identity.Model, UserSubscriptionId: sub.Id, PreConsumed: amount, Charged: amount, AccountingVersion: 1, Status: "consumed"}
			subscriptionRequestSnapshot(&sub, &record)
			before := sub.AmountUsed
			if err := applySubscriptionRequestDelta(&sub, &record, amount, true); err != nil {
				continue
			}
			token, err := lockSubscriptionRequestToken(tx, identity)
			if err != nil {
				return err
			}
			if err := adjustSubscriptionRequestTokenTx(tx, token, amount, true); err != nil {
				return err
			}
			if token != nil {
				tokenKey = token.Key
			}
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
			if err := tx.Create(&record).Error; err != nil {
				return err
			}
			*result = SubscriptionPreConsumeResult{UserSubscriptionId: sub.Id, PreConsumed: amount, AmountTotal: sub.AmountTotal, AmountUsedBefore: before, AmountUsedAfter: sub.AmountUsed}
			return nil
		}
		return fmt.Errorf("subscription quota insufficient, need=%d", amount)
	})
	if err == nil {
		invalidateTeamBillingToken(tokenKey)
	}
	return result, err
}

// ResizeSubscriptionRequest adjusts a cumulative hold; repeating the same
// target is harmless and does not make a second token or subscription charge.
func ResizeSubscriptionRequest(identity SubscriptionRequestIdentity, target int64) error {
	if !validSubscriptionRequest(identity) || target < 0 || target > int64(common.MaxWalletQuota) {
		return errors.New("invalid subscription request")
	}
	var tokenKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).First(&user, identity.UserID).Error; err != nil {
			return err
		}
		var record SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).Where("request_id = ?", identity.RequestID).First(&record).Error; err != nil {
			return err
		}
		if !subscriptionRequestMatches(&record, identity) || record.Status != "consumed" {
			return ErrSubscriptionRequestConflict
		}
		var sub UserSubscription
		if err := lockForUpdate(tx).First(&sub, record.UserSubscriptionId).Error; err != nil {
			return err
		}
		delta := target - record.Charged
		if err := applySubscriptionRequestDelta(&sub, &record, delta, true); err != nil {
			return err
		}
		token, err := lockSubscriptionRequestToken(tx, identity)
		if err != nil {
			return err
		}
		if err := adjustSubscriptionRequestTokenTx(tx, token, delta, true); err != nil {
			return err
		}
		if token != nil {
			tokenKey = token.Key
		}
		record.Charged = target
		if err := tx.Save(&sub).Error; err != nil {
			return err
		}
		return tx.Save(&record).Error
	})
	if err == nil {
		invalidateTeamBillingToken(tokenKey)
	}
	return err
}

func queueSubscriptionRequestIntent(identity SubscriptionRequestIdentity, actual int64, refund bool, logs ...*Log) error {
	if !validSubscriptionRequest(identity) || actual < 0 || actual > int64(common.MaxWalletQuota) || refund && actual != 0 {
		return errors.New("invalid subscription request")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).Where("request_id = ?", identity.RequestID).First(&record).Error; err != nil {
			return err
		}
		if !subscriptionRequestMatches(&record, identity) {
			return ErrSubscriptionRequestConflict
		}
		if len(logs) > 0 {
			if record.Status != "consumed" && record.Status != "pending" && record.ConsumeLogSnapshot == "" {
				return ErrSubscriptionRequestConflict
			}
			var user User
			if err := tx.Select("id", "subsite_id").First(&user, identity.UserID).Error; err != nil {
				return err
			}
			encoded, err := prepareFundingUsageSnapshot(record.ConsumeLogSnapshot, logs[0], subscriptionUsageEvent(record.RequestId, "consume"), record.UserId, record.TokenId, user.SubsiteID)
			if err != nil {
				return err
			}
			record.ConsumeLogSnapshot = encoded
		}
		if record.Status != "consumed" {
			if record.Actual != actual || record.Refund != refund {
				return ErrSubscriptionRequestConflict
			}
			return nil
		}
		record.Status, record.Actual, record.Refund = "pending", actual, refund
		return tx.Save(&record).Error
	})
}

func applySubscriptionRequestIntentWithReceipt(requestID string) (replay bool, err error) {
	var tokenKey string
	err = DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := tx.Where("request_id = ?", requestID).First(&record).Error; err != nil {
			return err
		}
		identity := SubscriptionRequestIdentity{RequestID: requestID, UserID: record.UserId, TokenID: record.TokenId, Group: record.GroupName, Model: record.ModelName}
		var user User
		if err := lockForUpdate(tx).First(&user, record.UserId).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&record, record.Id).Error; err != nil {
			return err
		}
		if record.Status == "settled" || record.Status == "refunded" {
			replay = true
			return nil
		}
		if record.Status != "pending" || record.AccountingVersion != 1 {
			return ErrSubscriptionRequestConflict
		}
		chargedDelta := record.Actual - record.Charged
		var sub UserSubscription
		if err := lockForUpdate(tx).First(&sub, record.UserSubscriptionId).Error; err != nil {
			return err
		}
		if err := applySubscriptionRequestDelta(&sub, &record, record.Actual-record.Charged, false); err != nil {
			return err
		}
		token, err := lockSubscriptionRequestToken(tx, identity)
		if err != nil {
			return err
		}
		if err := adjustSubscriptionRequestTokenTx(tx, token, record.Actual-record.Charged, false); err != nil {
			return err
		}
		if token != nil {
			tokenKey = token.Key
		}
		if err := RecordTokenAdmissionCharge(tx, identity.TokenID, record.Actual, "subscription:"+record.RequestId+":settle"); err != nil {
			return err
		}
		record.Charged, record.Status = record.Actual, "settled"
		if record.Refund {
			record.Status = "refunded"
		}
		if err := tx.Save(&sub).Error; err != nil {
			return err
		}
		if record.TaskId > 0 {
			var task Task
			if err := lockForUpdate(tx).First(&task, record.TaskId).Error; err != nil {
				return err
			}
			if task.UserId != record.UserId || task.PrivateData.SubscriptionRequestID != record.RequestId || task.PrivateData.TokenId != record.TokenId {
				return ErrSubscriptionRequestConflict
			}
			if err := tx.Model(&task).Update("quota", record.Actual).Error; err != nil {
				return err
			}
			if err := enqueueTerminalFundingUsageTx(tx, subscriptionUsageEvent(record.RequestId, "terminal"), record.TerminalLogSnapshot, int(chargedDelta)); err != nil {
				return err
			}
		} else if !record.Refund {
			if err := enqueueFundingUsageTx(tx, subscriptionUsageEvent(record.RequestId, "consume"), record.ConsumeLogSnapshot, int(record.Actual)); err != nil {
				return err
			}
		}
		return tx.Save(&record).Error
	})
	if err == nil {
		invalidateTeamBillingToken(tokenKey)
	}
	return replay, err
}

func applySubscriptionRequestIntent(requestID string) error {
	_, err := applySubscriptionRequestIntentWithReceipt(requestID)
	return err
}

func FinishSubscriptionRequest(identity SubscriptionRequestIdentity, actual int64, refund bool, logs ...*Log) error {
	_, err := FinishSubscriptionRequestWithReceipt(identity, actual, refund, logs...)
	return err
}

// FinishSubscriptionRequestWithReceipt reports replay only from the locked,
// committed terminal receipt; a failed commit never claims an applied charge.
func FinishSubscriptionRequestWithReceipt(identity SubscriptionRequestIdentity, actual int64, refund bool, logs ...*Log) (bool, error) {
	if err := queueSubscriptionRequestIntent(identity, actual, refund, logs...); err != nil {
		return false, err
	}
	return applySubscriptionRequestIntentWithReceipt(identity.RequestID)
}

func RecoverSubscriptionRequests(ctx context.Context, limit int) error {
	var records []SubscriptionPreConsumeRecord
	if err := DB.WithContext(ctx).Where("accounting_version = ? AND status = ?", 1, "pending").Order("id").Limit(min(max(limit, 1), 1000)).Find(&records).Error; err != nil {
		return err
	}
	var failures []error
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		if err := applySubscriptionRequestIntent(record.RequestId); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
