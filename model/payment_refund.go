package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	PaymentRefundReview     = "pending_review"
	PaymentRefundSubmitting = "submitting"
	PaymentRefundPending    = "pending"
	PaymentRefundUnknown    = "unknown"
	PaymentRefundCompleted  = "completed"
	PaymentRefundFailed     = "failed"
	PaymentRefundRejected   = "rejected"
	PaymentRefundCancelled  = "cancelled"
)

type PaymentRefundConfig struct {
	ID                 int   `json:"-" gorm:"primaryKey"`
	Version            int64 `json:"version"`
	StripeEnabled      bool  `json:"stripe_enabled"`
	EpayEnabled        bool  `json:"epay_enabled"`
	AllowUserRefund    bool  `json:"allow_user_refund"`
	AllowSubsiteRefund bool  `json:"allow_subsite_refund"`
}

type PaymentRefund struct {
	ID                  int    `json:"id"`
	SubsiteID           int    `json:"subsite_id" gorm:"index"`
	UserID              int    `json:"user_id" gorm:"index"`
	RequestedBy         int    `json:"requested_by"`
	SourceKind          string `json:"source_kind" gorm:"type:varchar(16);index:idx_refund_source,priority:1"`
	SourceID            string `json:"source_id" gorm:"type:varchar(32);index:idx_refund_source,priority:2"`
	SourceKey           string `json:"-" gorm:"type:varchar(64)"`
	IdempotencyKey      string `json:"request_key" gorm:"type:varchar(64);uniqueIndex:idx_refund_request_key,priority:2"`
	IdempotencyOwner    int    `json:"-" gorm:"uniqueIndex:idx_refund_request_key,priority:1"`
	PayloadHash         string `json:"-" gorm:"type:varchar(64)"`
	Amount              string `json:"amount" gorm:"type:varchar(80)"`
	Currency            string `json:"currency" gorm:"type:varchar(8)"`
	AmountUnit          string `json:"amount_unit" gorm:"type:varchar(8)"`
	CurrencyExponent    int32  `json:"currency_exponent"`
	DisplayAmount       string `json:"display_amount" gorm:"-"`
	Reason              string `json:"reason" gorm:"type:varchar(500)"`
	State               string `json:"state" gorm:"type:varchar(24);index"`
	Version             int64  `json:"version"`
	Force               bool   `json:"force"`
	Deduct              bool   `json:"deduct"`
	ReservedQuota       int    `json:"reserved_quota"`
	ReservedSeconds     int64  `json:"reserved_seconds"`
	HandledQuota        int    `json:"-"`
	HandledSeconds      int64  `json:"-"`
	SubscriptionID      int    `json:"subscription_id,omitempty"`
	HoldStartedAt       int64  `json:"-"`
	PriorRefundedAmount string `json:"-" gorm:"type:varchar(80)"`
	Provider            string `json:"-" gorm:"type:varchar(24)"`
	ProviderBinding     string `json:"-" gorm:"type:varchar(64)"`
	PaymentID           string `json:"-" gorm:"type:varchar(255)"`
	TradeNo             string `json:"-" gorm:"type:varchar(255)"`
	SourceReceipt       string `json:"-" gorm:"type:text"`
	TopUpID             int    `json:"-"`
	AttemptKey          string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	ProviderRefundID    string `json:"-" gorm:"type:varchar(255)"`
	ProviderReceipt     string `json:"-" gorm:"type:text"`
	LeaseOwner          string `json:"-" gorm:"type:varchar(64)"`
	LeaseUntil          int64  `json:"-" gorm:"index"`
	ReviewedBy          int    `json:"reviewed_by"`
	ReviewNote          string `json:"review_note" gorm:"type:varchar(500)"`
	LastError           string `json:"last_error" gorm:"type:varchar(128)"`
	CreatedAt           int64  `json:"created_at"`
	UpdatedAt           int64  `json:"updated_at"`
	CompletedAt         int64  `json:"completed_at"`
}

type PaymentRefundPlan struct {
	Source          PaymentRefundSource `json:"source"`
	Amount          string              `json:"amount"`
	RequiredQuota   int                 `json:"required_quota"`
	RequiredSeconds int64               `json:"required_seconds"`
	RequireForce    bool                `json:"require_force"`
}

type PaymentRefundCreateInput struct {
	ActorID         int
	SubsiteID       int
	SourceKind      string
	SourceID        string
	Amount          string
	Reason          string
	IdempotencyKey  string
	Force           bool
	Deduct          bool
	ProviderBinding string
}

func PaymentRefundMigrationModels() []any {
	return []any{&PaymentRefundConfig{}, &PaymentRefund{}, &PaymentRefundSourceLock{}, &ReferralRebate{}}
}

func ReadPaymentRefundConfig(ctx context.Context) (PaymentRefundConfig, error) {
	row := PaymentRefundConfig{ID: 1, Version: 1}
	if err := DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return row, err
	}
	err := DB.WithContext(ctx).First(&row, 1).Error
	return row, err
}

func SavePaymentRefundConfig(ctx context.Context, input PaymentRefundConfig) (PaymentRefundConfig, error) {
	result := DB.WithContext(ctx).Model(&PaymentRefundConfig{}).Where("id = 1 AND version = ?", input.Version).Updates(map[string]any{"version": input.Version + 1, "stripe_enabled": input.StripeEnabled, "epay_enabled": input.EpayEnabled, "allow_user_refund": input.AllowUserRefund, "allow_subsite_refund": input.AllowSubsiteRefund})
	if result.Error != nil {
		return input, result.Error
	}
	if result.RowsAffected != 1 {
		return input, ErrPaymentRefundConflict
	}
	input.ID, input.Version = 1, input.Version+1
	return input, nil
}

func paymentRefundAmount(raw string) (decimal.Decimal, error) {
	if raw == "" || len(raw) > 80 {
		return decimal.Zero, ErrPaymentRefundInput
	}
	value, err := decimal.NewFromString(raw)
	if err != nil || value.IsNegative() || value.Exponent() < -8 || value.Exponent() > 0 || value.Coefficient().BitLen() > 128 || value.String() != raw {
		return decimal.Zero, ErrPaymentRefundInput
	}
	return value, nil
}

func paymentRefundKey() (string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func paymentRefundActorTx(tx *gorm.DB, input PaymentRefundCreateInput, source PaymentRefundSource) (bool, error) {
	var actor User
	if err := tx.Select("id", "role", "status", "subsite_id").First(&actor, input.ActorID).Error; err != nil || actor.Status != common.UserStatusEnabled {
		return false, ErrSubsiteForbidden
	}
	root := actor.Role == common.RoleRootUser && actor.SubsiteID == 0 && input.SubsiteID == 0
	if input.SubsiteID > 0 {
		if _, err := requireSubsiteActor(tx, input.SubsiteID, input.ActorID, false, true); err != nil {
			return false, err
		}
		if source.SubsiteID != input.SubsiteID {
			return false, ErrSubsiteForbidden
		}
	} else if !root && (actor.Id != source.UserID || source.SubsiteID != 0 || actor.SubsiteID != 0) {
		return false, ErrSubsiteForbidden
	}
	if !root && (input.Force || !input.Deduct) {
		return false, ErrSubsiteForbidden
	}
	return root, nil
}

func lockPaymentRefundSourceTx(tx *gorm.DB, source PaymentRefundSource) (PaymentRefundSource, error) {
	var user User
	if err := lockForUpdate(tx).Select("id", "subsite_id", "status", "role").First(&user, source.UserID).Error; err != nil {
		return source, err
	}
	if user.SubsiteID != source.SubsiteID || user.Status != common.UserStatusEnabled || user.SubsiteID > 0 && user.Role != common.RoleCommonUser {
		return source, ErrPaymentRefundUnavailable
	}
	if source.SubsiteID == 0 && source.TopUpID > 0 {
		if err := InvoiceSourceRefundGuardTx(tx, source.UserID, "topup", source.TopUpID); err != nil {
			return source, err
		}
	} else if source.TopUpID > 0 {
		var topup TopUp
		if err := lockForUpdate(tx).First(&topup, source.TopUpID).Error; err != nil {
			return source, err
		}
	}
	if source.Kind == "subscription" {
		id, _ := strconv.Atoi(source.ID)
		var order SubscriptionOrder
		if err := lockForUpdate(tx).First(&order, id).Error; err != nil {
			return source, err
		}
	}
	return PaymentRefundSourceTx(lockForUpdate(tx), source.Kind, source.ID)
}

func paymentRefundPlanTx(tx *gorm.DB, source PaymentRefundSource, rawAmount string, deduct bool) (PaymentRefundPlan, error) {
	plan := PaymentRefundPlan{Source: source}
	if !source.RefundSupported {
		return plan, ErrPaymentRefundUnavailable
	}
	paid, err := paymentRefundAmount(source.PaidAmount)
	if err != nil {
		return plan, err
	}
	prior, err := paymentRefundAmount(source.RefundedAmount)
	if err != nil {
		return plan, err
	}
	if rawAmount == "" {
		rawAmount = paid.Sub(prior).String()
	}
	amount, err := paymentRefundAmount(rawAmount)
	if err != nil || !amount.IsPositive() || amount.Add(prior).GreaterThan(paid) {
		return plan, ErrPaymentRefundInput
	}
	if source.Provider == PaymentProviderStripe && !amount.Equal(amount.Truncate(0)) || source.Provider == PaymentProviderEpay && amount.Exponent() < -2 {
		return plan, ErrPaymentRefundInput
	}
	plan.Amount = amount.String()
	var settled PaymentRefundSourceLock
	err = lockForUpdate(tx).Where("source_key = ?", source.Kind+":"+source.ID).First(&settled).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return plan, err
	}
	if source.Kind == "subscription" {
		total := decimal.NewFromInt(source.PurchasedDurationSeconds).Mul(prior.Add(amount)).Div(paid).Ceil().IntPart()
		plan.RequiredSeconds = max(0, total-settled.SettledSeconds)
		plan.RequireForce = deduct && plan.RequiredSeconds > source.RemainingSeconds
	} else {
		total := decimal.NewFromInt(int64(source.CreditedQuota)).Mul(prior.Add(amount)).Div(paid).Ceil()
		quota, quotaErr := common.WalletQuotaFromDecimalStrict(total)
		if quotaErr != nil {
			return plan, quotaErr
		}
		plan.RequiredQuota = max(0, quota-settled.SettledQuota)
		var user User
		if err := lockForUpdate(tx).Select("quota").First(&user, source.UserID).Error; err != nil {
			return plan, err
		}
		plan.RequireForce = deduct && plan.RequiredQuota > user.Quota
	}
	return plan, nil
}

func PreviewPaymentRefund(ctx context.Context, input PaymentRefundCreateInput) (PaymentRefundPlan, error) {
	var plan PaymentRefundPlan
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		source, err := PaymentRefundSourceTx(tx, input.SourceKind, input.SourceID)
		if err != nil {
			return err
		}
		if _, err = paymentRefundActorTx(tx, input, source); err != nil {
			return err
		}
		if source.Binding != input.ProviderBinding || input.ProviderBinding == "" {
			return ErrPaymentRefundUnavailable
		}
		plan, err = paymentRefundPlanTx(tx, source, input.Amount, input.Deduct)
		return err
	})
	return plan, err
}

func CreatePaymentRefund(ctx context.Context, input PaymentRefundCreateInput) (PaymentRefund, bool, error) {
	row := PaymentRefund{}
	if input.ActorID <= 0 || len(input.Reason) > 500 || len(input.IdempotencyKey) < 16 || len(input.IdempotencyKey) > 64 || strings.TrimSpace(input.Reason) == "" {
		return row, false, ErrPaymentRefundInput
	}
	for _, r := range input.IdempotencyKey {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return row, false, ErrPaymentRefundInput
		}
	}
	raw, err := common.Marshal(input)
	if err != nil {
		return row, false, err
	}
	hash := sha256.Sum256(raw)
	payloadHash := hex.EncodeToString(hash[:])
	attempt, err := paymentRefundKey()
	if err != nil {
		return row, false, err
	}
	replayed := false
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var config PaymentRefundConfig
		if err := lockForUpdate(tx).First(&config, 1).Error; err != nil {
			return err
		}
		source, err := PaymentRefundSourceTx(tx, input.SourceKind, input.SourceID)
		if err != nil {
			return err
		}
		root, err := paymentRefundActorTx(tx, input, source)
		if err != nil {
			return err
		}
		if !root && input.SubsiteID == 0 && !config.AllowUserRefund || input.SubsiteID > 0 && !config.AllowSubsiteRefund || source.Provider == PaymentProviderStripe && !config.StripeEnabled || source.Provider == PaymentProviderEpay && !config.EpayEnabled {
			return ErrPaymentRefundUnavailable
		}
		var previous PaymentRefund
		if err := tx.Where("idempotency_owner = ? AND idempotency_key = ?", input.ActorID, input.IdempotencyKey).First(&previous).Error; err == nil {
			if previous.PayloadHash != payloadHash {
				return ErrPaymentRefundConflict
			}
			row, replayed = previous, true
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		source, err = lockPaymentRefundSourceTx(tx, source)
		if err != nil {
			return err
		}
		if source.Binding != input.ProviderBinding || input.ProviderBinding == "" {
			return ErrPaymentRefundUnavailable
		}
		lock := PaymentRefundSourceLock{SourceKey: source.Kind + ":" + source.ID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&lock).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("source_key = ?", lock.SourceKey).First(&lock).Error; err != nil {
			return err
		}
		if lock.ActiveRefundID != 0 {
			return ErrPaymentRefundConflict
		}
		plan, err := paymentRefundPlanTx(tx, source, input.Amount, input.Deduct)
		if err != nil {
			return err
		}
		if plan.RequireForce && !input.Force {
			return ErrPaymentRefundUnavailable
		}
		now := time.Now().Unix()
		snapshot, err := common.Marshal(source)
		if err != nil {
			return err
		}
		row = PaymentRefund{SubsiteID: source.SubsiteID, UserID: source.UserID, RequestedBy: input.ActorID, SourceKind: source.Kind, SourceID: source.ID, SourceKey: lock.SourceKey, IdempotencyKey: input.IdempotencyKey, IdempotencyOwner: input.ActorID, PayloadHash: payloadHash, Amount: plan.Amount, Currency: source.Currency, Reason: input.Reason, State: PaymentRefundReview, Version: 1, Force: input.Force, Deduct: input.Deduct, PriorRefundedAmount: source.RefundedAmount, Provider: source.Provider, ProviderBinding: source.Binding, PaymentID: source.PaymentID, TradeNo: source.TradeNo, SourceReceipt: string(snapshot), TopUpID: source.TopUpID, AttemptKey: "maple-refund-" + attempt, CreatedAt: now, UpdatedAt: now, SubscriptionID: source.SubscriptionID, HoldStartedAt: now}
		row.HandledQuota, row.HandledSeconds = plan.RequiredQuota, plan.RequiredSeconds
		row.AmountUnit, row.CurrencyExponent = source.AmountUnit, source.CurrencyExponent
		row.DisplayAmount = decimal.RequireFromString(row.Amount).Shift(-row.CurrencyExponent).String()
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if input.Deduct && source.Kind == "topup" {
			var user User
			if err := tx.Select("quota").First(&user, source.UserID).Error; err != nil {
				return err
			}
			row.ReservedQuota = min(plan.RequiredQuota, max(0, user.Quota))
			if row.ReservedQuota > 0 {
				result := tx.Model(&User{}).Where("id = ? AND quota >= ?", source.UserID, row.ReservedQuota).Update("quota", gorm.Expr("quota - ?", row.ReservedQuota))
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
					return ErrPaymentRefundConflict
				}
			}
		}
		if input.Deduct && source.Kind == "subscription" {
			var sub UserSubscription
			if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", source.SubscriptionID, source.UserID).First(&sub).Error; err != nil {
				return err
			}
			if sub.RefundHoldID != 0 || sub.Status != "active" && !input.Force {
				return ErrPaymentRefundConflict
			}
			row.ReservedSeconds = min(plan.RequiredSeconds, max(0, sub.EndTime-now))
			status := sub.Status
			if sub.EndTime-row.ReservedSeconds <= now {
				status = "refund_hold"
			}
			result := tx.Model(&sub).Where("refund_hold_id = 0").Updates(map[string]any{"end_time": sub.EndTime - row.ReservedSeconds, "refund_hold_id": row.ID, "status": status})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrPaymentRefundConflict
			}
		}
		if err := tx.Model(&row).Updates(map[string]any{"reserved_quota": row.ReservedQuota, "reserved_seconds": row.ReservedSeconds}).Error; err != nil {
			return err
		}
		if err := tx.Model(&lock).Update("active_refund_id", row.ID).Error; err != nil {
			return err
		}
		if row.SubsiteID > 0 {
			return recordSubsiteAudit(tx, row.SubsiteID, input.ActorID, "refund_request", "payment_refund", strconv.Itoa(row.ID), fmt.Sprintf("%s:%s amount=%s currency=%s version=%d", row.SourceKind, row.SourceID, row.Amount, row.Currency, row.Version))
		}
		return nil
	})
	if err == nil && !replayed {
		SyncCommittedUserWalletDelta(row.UserID, -row.ReservedQuota, "payment_refund_hold")
	}
	return row, replayed, err
}

func (row *PaymentRefund) AfterFind(*gorm.DB) error {
	amount, err := decimal.NewFromString(row.Amount)
	if err == nil {
		row.DisplayAmount = amount.Shift(-row.CurrencyExponent).String()
	}
	return nil
}
