package model

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	CryptoPaymentCreating  = "creating"
	CryptoPaymentPending   = "pending"
	CryptoPaymentPaid      = "paid"
	CryptoPaymentCompleted = "completed"
	CryptoPaymentExpired   = "expired"
	CryptoPaymentCancelled = "cancelled"
	CryptoPaymentReview    = "manual_review"
)

var ErrCryptoPaymentConflict = errors.New("Crypto payment order changed concurrently")

// Merchant orders remain separate from chain deposits. Snapshot includes only
// sealed configuration, and never leaves the authenticated administration API.
type CryptoPaymentOrder struct {
	ID               string `json:"id" gorm:"primaryKey;type:varchar(32)"`
	UserID           int    `json:"user_id" gorm:"index:idx_crypto_user_status,priority:1"`
	RequestKey       string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	Provider         string `json:"provider" gorm:"type:varchar(32)"`
	ProviderTradeNo  string `json:"provider_trade_no" gorm:"type:varchar(128);index"`
	ProviderSnapshot string `json:"-" gorm:"type:text"`
	Amount           string `json:"amount" gorm:"type:varchar(40)"`
	Currency         string `json:"currency" gorm:"type:varchar(8)"`
	Token            string `json:"token" gorm:"type:varchar(32)"`
	Network          string `json:"network" gorm:"type:varchar(32)"`
	CreditQuota      int    `json:"credit_quota" gorm:"type:bigint"`
	CreditUSD        string `json:"credit_usd" gorm:"type:varchar(40)"`
	Status           string `json:"status" gorm:"type:varchar(32);index:idx_crypto_user_status,priority:2;index:idx_crypto_recovery,priority:1"`
	PaymentURL       string `json:"payment_url" gorm:"type:text"`
	PaidAt           int64  `json:"paid_at" gorm:"type:bigint"`
	CompletedAt      int64  `json:"completed_at" gorm:"type:bigint"`
	ExpiresAt        int64  `json:"expires_at" gorm:"type:bigint;index"`
	CreatedAt        int64  `json:"created_at" gorm:"type:bigint"`
	UpdatedAt        int64  `json:"updated_at" gorm:"type:bigint"`
	RecoveryAttempts int    `json:"recovery_attempts"`
	NextRetryAt      int64  `json:"next_retry_at" gorm:"type:bigint;index:idx_crypto_recovery,priority:2"`
	LastError        string `json:"last_error,omitempty" gorm:"type:varchar(160)"`
}

// A provider receipt can fund exactly one merchant order. Its unique key does
// not depend on mutable credentials or a callback nonce.
type CryptoPaymentReceipt struct {
	ID         int    `json:"id"`
	ReceiptKey string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	OrderID    string `json:"order_id" gorm:"type:varchar(32);uniqueIndex"`
	CreatedAt  int64  `json:"created_at" gorm:"type:bigint"`
}

func CreateCryptoPaymentOrder(order *CryptoPaymentOrder) (*CryptoPaymentOrder, bool, error) {
	if order.UserID <= 0 || len(order.ID) != 32 || len(order.RequestKey) != 64 || order.CreditQuota <= 0 || order.CreditQuota > common.MaxWalletQuota || order.Provider != "epusdt" {
		return nil, false, errors.New("Invalid crypto payment order")
	}
	created := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id", "status").First(&user, order.UserID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled {
			return errors.New("User account is disabled")
		}
		var existing CryptoPaymentOrder
		err := tx.Where("request_key = ?", order.RequestKey).First(&existing).Error
		if err == nil {
			if existing.UserID != order.UserID || existing.Amount != order.Amount {
				return errors.New("Crypto payment request key was already used for another amount")
			}
			*order = existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var pending int64
		if err := tx.Model(&CryptoPaymentOrder{}).Where("user_id = ? AND status IN ?", order.UserID, []string{CryptoPaymentCreating, CryptoPaymentPending, CryptoPaymentReview}).Count(&pending).Error; err != nil {
			return err
		}
		if pending >= 3 {
			return errors.New("Too many pending crypto payment orders")
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	return order, created, err
}

func AttachCryptoPaymentCheckout(id, tradeNo, paymentURL string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var order CryptoPaymentOrder
		if err := lockForUpdate(tx).Where("id = ?", id).First(&order).Error; err != nil {
			return err
		}
		if order.ProviderTradeNo != "" && order.ProviderTradeNo != tradeNo {
			return errors.New("Crypto payment trade number mismatch")
		}
		updates := map[string]any{"provider_trade_no": tradeNo, "payment_url": paymentURL, "updated_at": time.Now().Unix()}
		if order.Status == CryptoPaymentCreating {
			updates["status"] = CryptoPaymentPending
		}
		return tx.Model(&order).Updates(updates).Error
	})
}

func MarkCryptoPaymentCreateUncertain(id string) error {
	return DB.Model(&CryptoPaymentOrder{}).Where("id = ? AND status = ?", id, CryptoPaymentCreating).
		Updates(map[string]any{"status": CryptoPaymentReview, "last_error": "Payment creation requires provider reconciliation", "updated_at": time.Now().Unix()}).Error
}

func CloseUnpaidCryptoPaymentOrder(id string, userID int, status string) error {
	if status != CryptoPaymentExpired && status != CryptoPaymentCancelled {
		return ErrCryptoPaymentConflict
	}
	query := DB.Model(&CryptoPaymentOrder{}).Where("id = ? AND status = ?", id, CryptoPaymentPending)
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}
	result := query.Updates(map[string]any{"status": status, "updated_at": time.Now().Unix()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrCryptoPaymentConflict
	}
	return nil
}

func HasUnfinishedCryptoPayments() (bool, error) {
	var order CryptoPaymentOrder
	result := DB.Select("id").Where("provider = ? AND status IN ?", "epusdt", []string{CryptoPaymentCreating, CryptoPaymentPending, CryptoPaymentPaid, CryptoPaymentReview}).Limit(1).Find(&order)
	return result.RowsAffected > 0, result.Error
}

func CryptoPaymentRecoveryBatch(ctx context.Context, now int64) ([]CryptoPaymentOrder, error) {
	orders := make([]CryptoPaymentOrder, 0, 20)
	err := DB.WithContext(ctx).Where("provider = ? AND status = ? AND recovery_attempts < ? AND next_retry_at <= ?", "epusdt", CryptoPaymentPaid, 5, now).
		Order("next_retry_at ASC, id ASC").Limit(20).Find(&orders).Error
	return orders, err
}

func ClaimCryptoPaymentRecovery(ctx context.Context, id string, expectedAttempts int, now int64) (bool, error) {
	result := DB.WithContext(ctx).Model(&CryptoPaymentOrder{}).Where("id = ? AND status = ? AND recovery_attempts = ? AND next_retry_at <= ?", id, CryptoPaymentPaid, expectedAttempts, now).
		Updates(map[string]any{"recovery_attempts": expectedAttempts + 1, "next_retry_at": now + 120, "updated_at": now})
	return result.RowsAffected == 1, result.Error
}

func RecordCryptoPaymentRecoveryFailure(id string) error {
	return DB.Model(&CryptoPaymentOrder{}).Where("id = ? AND status = ?", id, CryptoPaymentPaid).
		Updates(map[string]any{"last_error": "Verified payment credit is awaiting recovery", "updated_at": time.Now().Unix()}).Error
}

func ExpireCryptoPaymentOrders(ctx context.Context, now int64) error {
	if err := DB.WithContext(ctx).Model(&CryptoPaymentOrder{}).Where("status = ? AND created_at <= ?", CryptoPaymentCreating, now-120).
		Updates(map[string]any{"status": CryptoPaymentReview, "last_error": "Payment creation requires provider reconciliation", "updated_at": now}).Error; err != nil {
		return err
	}
	return DB.WithContext(ctx).Model(&CryptoPaymentOrder{}).Where("status = ? AND expires_at <= ?", CryptoPaymentPending, now).
		Updates(map[string]any{"status": CryptoPaymentExpired, "updated_at": now}).Error
}

func CloseCryptoPaymentReview(id string) error {
	result := DB.Model(&CryptoPaymentOrder{}).Where("id = ? AND status = ?", id, CryptoPaymentReview).
		Updates(map[string]any{"status": CryptoPaymentCancelled, "last_error": "Provider reconciliation closed this checkout", "updated_at": time.Now().Unix()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrCryptoPaymentConflict
	}
	return nil
}

func GetCryptoPaymentOrder(id string, userID int) (*CryptoPaymentOrder, error) {
	var order CryptoPaymentOrder
	query := DB.Where("id = ?", id)
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}
	err := query.First(&order).Error
	return &order, err
}

func ListCryptoPaymentOrders(userID, limit int) ([]CryptoPaymentOrder, error) {
	orders := make([]CryptoPaymentOrder, 0)
	query := DB.Order("created_at DESC, id DESC").Limit(min(max(limit, 1), 100))
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}
	err := query.Find(&orders).Error
	return orders, err
}

func MarkCryptoPaymentPaid(id, tradeNo, receiptKey string) error {
	if len(id) != 32 || tradeNo == "" || len(tradeNo) > 128 || len(receiptKey) != 64 {
		return errors.New("Invalid crypto payment receipt")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var order CryptoPaymentOrder
		if err := lockForUpdate(tx).Where("id = ?", id).First(&order).Error; err != nil {
			return err
		}
		if order.Provider != "epusdt" {
			return errors.New("Chain deposits do not accept merchant callbacks")
		}
		if order.ProviderTradeNo != "" && order.ProviderTradeNo != tradeNo {
			return errors.New("Crypto payment trade number mismatch")
		}
		if order.Status == CryptoPaymentCompleted || order.Status == CryptoPaymentPaid {
			return nil
		}
		if err := tx.Create(&CryptoPaymentReceipt{ReceiptKey: receiptKey, OrderID: id, CreatedAt: time.Now().Unix()}).Error; err != nil {
			return err
		}
		return tx.Model(&order).Updates(map[string]any{"status": CryptoPaymentPaid, "paid_at": time.Now().Unix(), "provider_trade_no": tradeNo, "next_retry_at": time.Now().Unix() + 120, "last_error": ""}).Error
	})
}

func FulfillCryptoPaymentOrder(id string) (bool, error) {
	return FulfillCryptoPaymentOrderContext(context.Background(), id)
}

func FulfillCryptoPaymentOrderContext(ctx context.Context, id string) (bool, error) {
	var credited *CryptoPaymentOrder
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var order CryptoPaymentOrder
		if err := lockForUpdate(tx).Where("id = ?", id).First(&order).Error; err != nil {
			return err
		}
		if order.Status == CryptoPaymentCompleted {
			return nil
		}
		if order.Status != CryptoPaymentPaid || order.PaidAt <= 0 || order.Provider != "epusdt" || order.CreditQuota <= 0 {
			return errors.New("Crypto order is not a verified merchant payment")
		}
		var receipt CryptoPaymentReceipt
		if err := tx.Where("order_id = ?", id).First(&receipt).Error; err != nil {
			return errors.New("Crypto order has no verified merchant receipt")
		}
		result := tx.Model(&CryptoPaymentOrder{}).Where("id = ? AND status = ?", id, CryptoPaymentPaid).Updates(map[string]any{"status": CryptoPaymentCompleted, "completed_at": time.Now().Unix(), "last_error": ""})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrCryptoPaymentConflict
		}
		if _, _, err := ApplyUserWalletDeltaTx(tx, order.UserID, order.CreditQuota); err != nil {
			return err
		}
		if err := accrueReferralRebateTx(tx, "crypto:"+order.ID, order.UserID, order.Amount, order.Currency, 0); err != nil {
			return err
		}
		credited = &order
		return nil
	})
	if err != nil {
		return false, err
	}
	if credited != nil {
		SyncCommittedUserWalletDelta(credited.UserID, credited.CreditQuota, "crypto_payment")
		if LOG_DB != nil {
			RecordTopupLog(credited.UserID, common.NewMessage("Crypto payment completed, wallet credit: ${{credit}}, payment amount: {{amount}} {{currency}}", map[string]any{"credit": credited.CreditUSD, "amount": credited.Amount, "currency": credited.Currency}), "", "crypto", "crypto_merchant")
		}
		return true, nil
	}
	return false, nil
}
