package model

import (
	"context"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type PaymentRefundProviderReceipt struct {
	Status     string `json:"status"`
	RefundID   string `json:"refund_id,omitempty"`
	PaymentID  string `json:"payment_id"`
	AttemptKey string `json:"attempt_key"`
	Amount     string `json:"amount"`
	Currency   string `json:"currency"`
}

func paymentRefundRootTx(tx *gorm.DB, actorID int) error {
	var actor User
	if err := tx.Select("id", "subsite_id", "role", "status").First(&actor, actorID).Error; err != nil || actor.SubsiteID != 0 || actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled {
		return ErrSubsiteForbidden
	}
	return nil
}

// Every financial mutation follows customer -> source -> source reservation ->
// refund. Provider I/O always runs after this transaction has committed.
func lockPaymentRefundTx(tx *gorm.DB, id int) (PaymentRefund, error) {
	var row PaymentRefund
	if err := tx.First(&row, id).Error; err != nil {
		return row, err
	}
	var user User
	if err := lockForUpdate(tx).Unscoped().Select("id", "subsite_id").First(&user, row.UserID).Error; err != nil {
		return row, err
	}
	if user.SubsiteID != row.SubsiteID {
		return row, ErrPaymentRefundConflict
	}
	var topup TopUp
	if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", row.TopUpID, row.UserID).First(&topup).Error; err != nil {
		return row, err
	}
	if row.SourceKind == "subscription" {
		sourceID, _ := strconv.Atoi(row.SourceID)
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", sourceID, row.UserID).First(&order).Error; err != nil {
			return row, err
		}
	}
	var sourceLock PaymentRefundSourceLock
	if err := lockForUpdate(tx).Where("source_key = ?", row.SourceKey).First(&sourceLock).Error; err != nil {
		return row, err
	}
	if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
		return row, err
	}
	if row.State == PaymentRefundReview || row.State == PaymentRefundSubmitting || row.State == PaymentRefundPending || row.State == PaymentRefundUnknown {
		if sourceLock.ActiveRefundID != row.ID {
			return row, ErrPaymentRefundConflict
		}
	}
	return row, nil
}

func GetPaymentRefund(ctx context.Context, id int) (PaymentRefund, error) {
	var row PaymentRefund
	err := DB.WithContext(ctx).First(&row, id).Error
	return row, err
}

func ListPaymentRefunds(ctx context.Context, actorID, subsiteID int, kind, sourceID string) ([]PaymentRefund, error) {
	rows := []PaymentRefund{}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		root := paymentRefundRootTx(tx, actorID) == nil
		if subsiteID > 0 {
			if _, err := requireSubsiteActor(tx, subsiteID, actorID, false, false); err != nil {
				return err
			}
		} else if !root {
			var actor User
			if err := tx.Select("id", "subsite_id", "status").First(&actor, actorID).Error; err != nil || actor.SubsiteID != 0 || actor.Status != common.UserStatusEnabled {
				return ErrSubsiteForbidden
			}
		}
		q := tx.Order("id DESC").Limit(100)
		if subsiteID > 0 {
			q = q.Where("subsite_id = ?", subsiteID)
		} else if !root {
			q = q.Where("user_id = ? AND subsite_id = 0", actorID)
		}
		if kind != "" {
			if kind != "topup" && kind != "subscription" {
				return ErrPaymentRefundInput
			}
			q = q.Where("source_kind = ?", kind)
		}
		if sourceID != "" {
			id, err := strconv.Atoi(sourceID)
			if err != nil || id <= 0 || strconv.Itoa(id) != sourceID {
				return ErrPaymentRefundInput
			}
			q = q.Where("source_id = ?", sourceID)
		}
		return q.Find(&rows).Error
	})
	return rows, err
}

func ClaimPaymentRefundExecution(ctx context.Context, id int, version int64, actorID int, binding string, reconcile bool) (PaymentRefund, error) {
	return claimPaymentRefundExecution(ctx, id, version, actorID, binding, reconcile, false)
}

// Recovery can only query an already submitted attempt; this entry point never
// grants the system worker permission to create an external refund.
func ClaimPaymentRefundRecovery(ctx context.Context, id int, version int64, binding string) (PaymentRefund, error) {
	return claimPaymentRefundExecution(ctx, id, version, 0, binding, true, true)
}

func claimPaymentRefundExecution(ctx context.Context, id int, version int64, actorID int, binding string, reconcile, recovery bool) (PaymentRefund, error) {
	var row PaymentRefund
	token, err := paymentRefundKey()
	if err != nil {
		return row, err
	}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if !recovery {
			if err := paymentRefundRootTx(tx, actorID); err != nil {
				return err
			}
		}
		var err error
		row, err = lockPaymentRefundTx(tx, id)
		if err != nil {
			return err
		}
		if row.Version != version || binding == "" || row.ProviderBinding != binding {
			return ErrPaymentRefundConflict
		}
		now := time.Now().Unix()
		if reconcile {
			if row.State != PaymentRefundPending && row.State != PaymentRefundUnknown && (row.State != PaymentRefundSubmitting || row.LeaseUntil > now) {
				return ErrPaymentRefundConflict
			}
		} else if row.State != PaymentRefundReview {
			return ErrPaymentRefundConflict
		}
		row.State, row.Version, row.LeaseOwner, row.LeaseUntil, row.UpdatedAt = PaymentRefundSubmitting, row.Version+1, token, now+120, now
		if !reconcile {
			row.ReviewedBy = actorID
		}
		return tx.Save(&row).Error
	})
	return row, err
}

func releasePaymentRefundHoldTx(tx *gorm.DB, row *PaymentRefund) error {
	if row.ReservedQuota > 0 {
		if err := creditTopUpQuota(tx.Unscoped(), row.UserID, row.ReservedQuota, nil); err != nil {
			return err
		}
	}
	if row.Deduct && row.SourceKind == "subscription" {
		var sub UserSubscription
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ? AND refund_hold_id = ?", row.SubscriptionID, row.UserID, row.ID).First(&sub).Error; err != nil {
			return err
		}
		now := time.Now().Unix()
		end := sub.EndTime
		if row.ReservedSeconds > 0 {
			end = max(now, end) + row.ReservedSeconds
		}
		status := sub.Status
		if status == "refund_hold" {
			status = "active"
		}
		result := tx.Model(&sub).Where("refund_hold_id = ?", row.ID).Updates(map[string]any{"end_time": end, "status": status, "refund_hold_id": 0})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrPaymentRefundConflict
		}
	}
	return nil
}

func CancelPaymentRefund(ctx context.Context, id int, version int64, actorID, subsiteID int) (PaymentRefund, error) {
	return closePaymentRefundReview(ctx, id, version, actorID, subsiteID, "", false)
}

func RejectPaymentRefund(ctx context.Context, id int, version int64, actorID int, reason string) (PaymentRefund, error) {
	if reason == "" || len(reason) > 500 {
		return PaymentRefund{}, ErrPaymentRefundInput
	}
	return closePaymentRefundReview(ctx, id, version, actorID, 0, reason, true)
}

func closePaymentRefundReview(ctx context.Context, id int, version int64, actorID, subsiteID int, reason string, reject bool) (PaymentRefund, error) {
	var row PaymentRefund
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if reject {
			if err := paymentRefundRootTx(tx, actorID); err != nil {
				return err
			}
		} else if subsiteID > 0 {
			if _, err := requireSubsiteActor(tx, subsiteID, actorID, false, true); err != nil {
				return err
			}
		} else {
			var actor User
			if err := tx.Select("id", "subsite_id", "status").First(&actor, actorID).Error; err != nil || actor.SubsiteID != 0 || actor.Status != common.UserStatusEnabled {
				return ErrSubsiteForbidden
			}
		}
		var err error
		row, err = lockPaymentRefundTx(tx, id)
		if err != nil {
			return err
		}
		if row.Version != version || row.State != PaymentRefundReview {
			return ErrPaymentRefundConflict
		}
		if !reject && (row.SubsiteID != subsiteID || subsiteID == 0 && row.RequestedBy != actorID && paymentRefundRootTx(tx, actorID) != nil) {
			return ErrSubsiteForbidden
		}
		if err := releasePaymentRefundHoldTx(tx, &row); err != nil {
			return err
		}
		row.State = PaymentRefundCancelled
		if reject {
			row.State = PaymentRefundRejected
			row.ReviewedBy = actorID
			row.ReviewNote = reason
		}
		row.Version++
		row.UpdatedAt = time.Now().Unix()
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		if err := tx.Model(&PaymentRefundSourceLock{}).Where("source_key = ? AND active_refund_id = ?", row.SourceKey, row.ID).Update("active_refund_id", 0).Error; err != nil {
			return err
		}
		if row.SubsiteID > 0 {
			action := "refund_cancel"
			if reject {
				action = "refund_reject"
			}
			return recordSubsiteAudit(tx, row.SubsiteID, actorID, action, "payment_refund", strconv.Itoa(row.ID), "version="+strconv.FormatInt(row.Version, 10))
		}
		return nil
	})
	if err == nil {
		SyncCommittedUserWalletDelta(row.UserID, row.ReservedQuota, "payment_refund_release")
	}
	return row, err
}

func FinishPaymentRefundAttempt(ctx context.Context, claim PaymentRefund, receipt PaymentRefundProviderReceipt) (PaymentRefund, error) {
	var row PaymentRefund
	if receipt.AttemptKey != claim.AttemptKey || receipt.PaymentID != claim.PaymentID || receipt.Amount != claim.Amount || receipt.Currency != claim.Currency || len(receipt.RefundID) > 255 {
		return row, ErrPaymentRefundConflict
	}
	if receipt.Status != PaymentRefundCompleted && receipt.Status != PaymentRefundFailed && receipt.Status != PaymentRefundPending && receipt.Status != PaymentRefundUnknown {
		return row, ErrPaymentRefundInput
	}
	if receipt.Status == PaymentRefundCompleted && receipt.RefundID == "" {
		return row, ErrPaymentRefundConflict
	}
	encoded, err := common.Marshal(receipt)
	if err != nil {
		return row, err
	}
	var restoredQuota, referralInviterID, referralWalletDelta int
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		row, err = lockPaymentRefundTx(tx, claim.ID)
		if err != nil {
			return err
		}
		if row.Version != claim.Version || row.LeaseOwner != claim.LeaseOwner || row.State != PaymentRefundSubmitting {
			return ErrPaymentRefundConflict
		}
		if row.AttemptKey != claim.AttemptKey || row.PaymentID != claim.PaymentID || row.Amount != claim.Amount || row.Currency != claim.Currency || row.Provider != claim.Provider || row.ProviderBinding != claim.ProviderBinding {
			return ErrPaymentRefundConflict
		}
		if row.ProviderRefundID != "" && receipt.RefundID != "" && row.ProviderRefundID != receipt.RefundID {
			return ErrPaymentRefundConflict
		}
		if receipt.Status == PaymentRefundCompleted {
			var topup TopUp
			if err := tx.First(&topup, row.TopUpID).Error; err != nil {
				return err
			}
			if topup.RefundedPaymentAmount != row.PriorRefundedAmount {
				return ErrPaymentRefundConflict
			}
			prior, err := paymentRefundAmount(row.PriorRefundedAmount)
			if err != nil {
				return err
			}
			amount, err := paymentRefundAmount(row.Amount)
			if err != nil {
				return err
			}
			if err := tx.Model(&topup).Where("refunded_payment_amount = ?", row.PriorRefundedAmount).Update("refunded_payment_amount", prior.Add(amount).String()).Error; err != nil {
				return err
			}
			if row.SourceKind == "topup" {
				referralInviterID, referralWalletDelta, err = reverseReferralRebateTx(tx, topup.Id, prior.Add(amount))
				if err != nil {
					return err
				}
			}
			if row.Deduct && row.SourceKind == "subscription" {
				var sub UserSubscription
				if err := lockForUpdate(tx).Where("id = ? AND refund_hold_id = ?", row.SubscriptionID, row.ID).First(&sub).Error; err != nil {
					return err
				}
				status := sub.Status
				if status == "refund_hold" {
					status = "cancelled"
				}
				if err := tx.Model(&sub).Updates(map[string]any{"refund_hold_id": 0, "status": status}).Error; err != nil {
					return err
				}
				if sub.EndTime <= time.Now().Unix() {
					if _, err := downgradeUserGroupForSubscriptionTx(tx, &sub, time.Now().Unix()); err != nil {
						return err
					}
				}
			}
			row.CompletedAt = time.Now().Unix()
			if err := tx.Model(&PaymentRefundSourceLock{}).Where("source_key = ? AND active_refund_id = ?", row.SourceKey, row.ID).Updates(map[string]any{"active_refund_id": 0, "settled_quota": gorm.Expr("settled_quota + ?", row.HandledQuota), "settled_seconds": gorm.Expr("settled_seconds + ?", row.HandledSeconds)}).Error; err != nil {
				return err
			}
		} else if receipt.Status == PaymentRefundFailed {
			if err := releasePaymentRefundHoldTx(tx, &row); err != nil {
				return err
			}
			restoredQuota = row.ReservedQuota
			if err := tx.Model(&PaymentRefundSourceLock{}).Where("source_key = ? AND active_refund_id = ?", row.SourceKey, row.ID).Update("active_refund_id", 0).Error; err != nil {
				return err
			}
		}
		row.State, row.Version, row.LeaseOwner, row.LeaseUntil, row.UpdatedAt = receipt.Status, row.Version+1, "", 0, time.Now().Unix()
		if receipt.RefundID != "" {
			row.ProviderRefundID = receipt.RefundID
		}
		row.ProviderReceipt = string(encoded)
		row.LastError = ""
		if receipt.Status == PaymentRefundUnknown {
			row.LastError = "Provider result is unknown; reconcile the original attempt"
		}
		return tx.Save(&row).Error
	})
	if err == nil && restoredQuota > 0 {
		SyncCommittedUserWalletDelta(row.UserID, restoredQuota, "payment_refund_failed_release")
	}
	if err == nil && referralWalletDelta != 0 {
		SyncCommittedUserWalletDelta(referralInviterID, referralWalletDelta, "referral_refund_reversal")
	}
	if err == nil && row.SourceKind == "subscription" {
		refreshSubscriptionUserGroupCache(row.UserID, "payment_refund")
	}
	return row, err
}
