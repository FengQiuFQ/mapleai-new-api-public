package model

import (
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var ErrPaymentRefundInput = errors.New("Invalid refund parameters")
var ErrPaymentRefundConflict = errors.New("Refund or its source changed; refresh before retrying")
var ErrPaymentRefundUnavailable = errors.New("Verified refund is not available for this order")

// PaymentRefundSource carries verified financial facts. Provider identities and
// merchant bindings remain private even when a tenant receives the projection.
type PaymentRefundSource struct {
	Kind                     string `json:"kind"`
	ID                       string `json:"id"`
	UserID                   int    `json:"user_id"`
	SubsiteID                int    `json:"subsite_id"`
	Status                   string `json:"status"`
	CreditedQuota            int    `json:"credited_quota"`
	PaidAmount               string `json:"paid_amount"`
	RefundedAmount           string `json:"refunded_amount"`
	Currency                 string `json:"currency"`
	AmountUnit               string `json:"amount_unit"`
	CurrencyExponent         int32  `json:"currency_exponent"`
	DisplayPaidAmount        string `json:"display_paid_amount"`
	DisplayRefundedAmount    string `json:"display_refunded_amount"`
	Provider                 string `json:"-"`
	RefundSupported          bool   `json:"refund_supported"`
	SubscriptionID           int    `json:"subscription_id,omitempty"`
	RemainingSeconds         int64  `json:"remaining_seconds,omitempty"`
	PurchasedDurationSeconds int64  `json:"-"`
	PaymentID                string `json:"-"`
	TradeNo                  string `json:"-"`
	Binding                  string `json:"-"`
	TopUpID                  int    `json:"-"`
}

type PaymentRefundSourceLock struct {
	SourceKey      string `gorm:"primaryKey;type:varchar(64)"`
	ActiveRefundID int    `gorm:"index"`
	SettledQuota   int
	SettledSeconds int64
}

func HasActivePaymentRefundTx(tx *gorm.DB, kind string, sourceID int) (bool, error) {
	var count int64
	err := tx.Model(&PaymentRefundSourceLock{}).Where("source_key = ? AND active_refund_id <> 0", kind+":"+strconv.Itoa(sourceID)).Count(&count).Error
	return count > 0, err
}

// Reads pending/failed orders as well; only signed fulfilled receipts expose a
// paid amount. Request/hold operations apply stricter eligibility under locks.
func PaymentRefundSourceTx(tx *gorm.DB, kind, sourceID string) (PaymentRefundSource, error) {
	// The caller may pass a locking chain. Clone its statement for each read so
	// source, user, and subscription queries retain locks without sharing a table.
	tx = tx.Session(&gorm.Session{})
	source := PaymentRefundSource{Kind: kind, ID: sourceID}
	id, err := strconv.Atoi(sourceID)
	if err != nil || id <= 0 || strconv.Itoa(id) != sourceID || kind != "topup" && kind != "subscription" {
		return source, ErrPaymentRefundInput
	}
	var topup TopUp
	var order SubscriptionOrder
	if kind == "subscription" {
		if err = tx.First(&order, id).Error; err != nil {
			return source, err
		}
		source.UserID, source.Status, source.TradeNo = order.UserId, order.Status, order.TradeNo
		source.Provider, source.Binding = order.PaymentProvider, order.RefundProviderBinding
		source.SubscriptionID, source.PurchasedDurationSeconds = order.UserSubscriptionID, order.PurchasedDurationSeconds
		if err = tx.Where("trade_no = ? AND user_id = ?", order.TradeNo, order.UserId).First(&topup).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return source, err
		}
	} else {
		if err = tx.First(&topup, id).Error; err != nil {
			return source, err
		}
		source.UserID, source.Status, source.TradeNo = topup.UserId, topup.Status, topup.TradeNo
		source.Provider, source.Binding = topup.PaymentProvider, topup.RefundProviderBinding
	}
	var user User
	if err = tx.Unscoped().Select("id", "subsite_id").First(&user, source.UserID).Error; err != nil {
		return source, err
	}
	source.SubsiteID, source.TopUpID = user.SubsiteID, topup.Id
	if source.Status != common.TopUpStatusSuccess {
		return source, nil
	}
	if kind == "topup" {
		var shadow SubscriptionOrder
		err = tx.Select("id").Where("trade_no = ?", topup.TradeNo).Take(&shadow).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return source, err
		}
		if err == nil {
			return source, nil
		} // A subscription shadow is not another refundable purchase.
	}
	raw := topup.VerifiedEventReceipt
	if kind == "subscription" {
		raw = order.VerifiedEventReceipt
	}
	var receipt VerifiedPaymentEvent
	if common.Unmarshal([]byte(raw), &receipt) != nil || receipt.Validate() != nil || receipt.Provider != source.Provider || receipt.OrderNo != source.TradeNo {
		return source, nil
	}
	source.PaidAmount, source.Currency, source.PaymentID = receipt.Amount, receipt.Currency, receipt.PaymentID
	source.AmountUnit = "major"
	if source.Provider == PaymentProviderStripe || source.Provider == PaymentProviderCreem {
		source.AmountUnit = "minor"
		source.CurrencyExponent = common.PaymentCurrencyMinorUnit(source.Currency)
	}
	source.RefundedAmount = topup.RefundedPaymentAmount
	refunded, parseErr := decimal.NewFromString(source.RefundedAmount)
	paid, _ := decimal.NewFromString(source.PaidAmount)
	if parseErr != nil || refunded.IsNegative() || refunded.GreaterThan(paid) {
		return source, nil
	}
	source.DisplayPaidAmount = paid.Shift(-source.CurrencyExponent).String()
	source.DisplayRefundedAmount = refunded.Shift(-source.CurrencyExponent).String()
	if kind == "subscription" {
		if source.SubscriptionID <= 0 || source.PurchasedDurationSeconds <= 0 {
			return source, nil
		}
		var subscription UserSubscription
		if err = tx.Where("id = ? AND user_id = ?", source.SubscriptionID, source.UserID).First(&subscription).Error; err != nil {
			return source, err
		}
		source.RemainingSeconds = max(0, subscription.EndTime-time.Now().Unix())
	} else {
		quota := decimal.NewFromInt(topup.Amount)
		if source.Provider == PaymentProviderStripe {
			quota = decimal.NewFromFloat(topup.Money)
		}
		if source.Provider != PaymentProviderCreem {
			quota = quota.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		}
		if source.CreditedQuota, err = common.WalletQuotaFromDecimalStrict(quota); err != nil {
			return source, err
		}
	}
	source.RefundSupported = source.Binding != "" && paid.IsPositive() && refunded.LessThan(paid) && (source.Provider == PaymentProviderStripe || source.Provider == PaymentProviderEpay)
	return source, nil
}
