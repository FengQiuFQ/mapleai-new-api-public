package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrPaymentEventConflict = errors.New("Payment event changed; refresh before retrying")
var ErrPaymentEventReceipt = errors.New("Verified payment receipt does not match the local order")

const PaymentEventMaxAttempts = 5

// VerifiedPaymentEvent is a minimal receipt produced only after provider signature
// verification. Raw bodies, signatures, card data, names and email are discarded.
type VerifiedPaymentEvent struct {
	Provider      string `json:"provider"`
	EventID       string `json:"event_id"`
	PaymentID     string `json:"payment_id"`
	OrderNo       string `json:"order_no"`
	Amount        string `json:"amount"`
	Currency      string `json:"currency"`
	CustomerID    string `json:"customer_id,omitempty"`
	PaymentMethod string `json:"payment_method,omitempty"`
}

type PaymentEventInbox struct {
	ID               int    `json:"id"`
	Provider         string `json:"provider" gorm:"type:varchar(24);index"`
	EventID          string `json:"event_id" gorm:"type:varchar(255)"`
	PaymentID        string `json:"payment_id" gorm:"type:varchar(255)"`
	OrderNo          string `json:"order_no" gorm:"type:varchar(255);index"`
	Amount           string `json:"amount" gorm:"type:varchar(80)"`
	Currency         string `json:"currency" gorm:"type:varchar(8)"`
	EventKey         string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	PaymentKey       string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	OrderKey         string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	ReceiptHash      string `json:"-" gorm:"type:varchar(64)"`
	Payload          string `json:"-" gorm:"type:text"`
	State            string `json:"state" gorm:"type:varchar(24);index:idx_payment_event_work,priority:1"`
	Attempts         int    `json:"attempts"`
	RecoveryAttempts int    `json:"recovery_attempts"`
	Version          int64  `json:"version"`
	RetryAt          int64  `json:"retry_at" gorm:"index:idx_payment_event_work,priority:2"`
	LeaseUntil       int64  `json:"-" gorm:"index"`
	LeaseOwner       string `json:"-" gorm:"type:varchar(64)"`
	LastError        string `json:"last_error" gorm:"type:varchar(128)"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	CompletedAt      int64  `json:"completed_at"`
}

type PaymentEventAlias struct {
	EventKey string `gorm:"primaryKey;type:varchar(64)"`
	InboxID  int    `gorm:"index"`
}

func MigratePaymentEventInbox(db *gorm.DB) error {
	return db.AutoMigrate(&PaymentEventInbox{}, &PaymentEventAlias{})
}

func paymentEventKey(provider, value string) string {
	sum := sha256.Sum256([]byte(provider + "|" + value))
	return hex.EncodeToString(sum[:])
}

func (e VerifiedPaymentEvent) Validate() error {
	if e.Provider != PaymentProviderStripe && e.Provider != PaymentProviderCreem && e.Provider != PaymentProviderWaffo && e.Provider != PaymentProviderEpay && e.Provider != PaymentProviderWaffoPancake {
		return ErrPaymentEventReceipt
	}
	for _, s := range []string{e.EventID, e.PaymentID, e.OrderNo} {
		if s == "" || len(s) > 255 || strings.TrimSpace(s) != s {
			return ErrPaymentEventReceipt
		}
		for _, c := range s {
			if c < 32 || c == 127 {
				return ErrPaymentEventReceipt
			}
		}
	}
	if len(e.CustomerID) > 255 || len(e.PaymentMethod) > 50 || strings.TrimSpace(e.PaymentMethod) != e.PaymentMethod || len(e.Currency) != 3 || e.Currency != strings.ToUpper(e.Currency) {
		return ErrPaymentEventReceipt
	}
	for _, c := range e.Currency {
		if c < 'A' || c > 'Z' {
			return ErrPaymentEventReceipt
		}
	}
	amount, err := decimal.NewFromString(e.Amount)
	if err != nil || len(e.Amount) > 80 || amount.IsNegative() || amount.Exponent() < -8 || amount.Exponent() > 0 || amount.Coefficient().BitLen() > 128 || amount.String() != e.Amount {
		return ErrPaymentEventReceipt
	}
	if (e.Provider == PaymentProviderStripe || e.Provider == PaymentProviderCreem) && !amount.Equal(amount.Truncate(0)) {
		return ErrPaymentEventReceipt
	}
	return nil
}

// Stored receipts omit the event ID so different notifications for the same
// paid order have one stable identity. They are not incoming provider events.
func decodeStoredPaymentReceipt(raw string) (VerifiedPaymentEvent, error) {
	var receipt VerifiedPaymentEvent
	if common.Unmarshal([]byte(raw), &receipt) != nil {
		return receipt, ErrPaymentEventReceipt
	}
	check := receipt
	if check.EventID == "" {
		check.EventID = check.PaymentID
	}
	return receipt, check.Validate()
}

func RecordVerifiedPaymentEvent(ctx context.Context, event VerifiedPaymentEvent) (PaymentEventInbox, error) {
	var row PaymentEventInbox
	if err := event.Validate(); err != nil {
		return row, err
	}
	raw, err := common.Marshal(event)
	if err != nil {
		return row, err
	}
	stable := event
	stable.EventID = ""
	canonical, err := common.Marshal(stable)
	if err != nil {
		return row, err
	}
	sum := sha256.Sum256(canonical)
	now := time.Now().Unix()
	row = PaymentEventInbox{Provider: event.Provider, EventID: event.EventID, PaymentID: event.PaymentID, OrderNo: event.OrderNo, Amount: event.Amount, Currency: event.Currency,
		EventKey: paymentEventKey(event.Provider, event.EventID), PaymentKey: paymentEventKey(event.Provider, event.PaymentID), OrderKey: paymentEventKey(event.Provider, event.OrderNo),
		ReceiptHash: hex.EncodeToString(sum[:]), Payload: string(raw), State: "pending", Version: 1, RetryAt: now, CreatedAt: now, UpdatedAt: now}
	candidate := row
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate).Error; err != nil {
			return err
		}
		var existing PaymentEventInbox
		if err := tx.Where("event_key = ? OR payment_key = ? OR order_key = ?", row.EventKey, row.PaymentKey, row.OrderKey).Order("id").First(&existing).Error; err != nil {
			return err
		}
		if existing.ReceiptHash != row.ReceiptHash || existing.PaymentKey != row.PaymentKey || existing.OrderKey != row.OrderKey {
			return ErrPaymentEventReceipt
		}
		alias := PaymentEventAlias{EventKey: row.EventKey, InboxID: existing.ID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&alias).Error; err != nil {
			return err
		}
		var previous PaymentEventAlias
		if err := tx.Where("event_key = ?", row.EventKey).First(&previous).Error; err != nil {
			return err
		}
		if previous.InboxID != existing.ID {
			return ErrPaymentEventReceipt
		}
		row = existing
		return nil
	})
	return row, err
}

func ReadPaymentEvent(ctx context.Context, id int) (PaymentEventInbox, error) {
	var row PaymentEventInbox
	err := DB.WithContext(ctx).First(&row, id).Error
	return row, err
}

func ClaimPaymentEvent(ctx context.Context, id int, source string, expected int64) (PaymentEventInbox, bool, error) {
	var row PaymentEventInbox
	claimed := false
	if source != "callback" && source != "automatic" && source != "manual" {
		return row, false, ErrPaymentEventConflict
	}
	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		return row, false, err
	}
	now := time.Now().Unix()
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		if expected >= 0 && row.Version != expected {
			return ErrPaymentEventConflict
		}
		if row.State == "completed" {
			return nil
		}
		if row.State == "processing" && row.LeaseUntil > now {
			return ErrPaymentEventConflict
		}
		if source == "automatic" && (row.RecoveryAttempts >= PaymentEventMaxAttempts || row.State == "manual_review" || row.RetryAt > now) {
			return ErrPaymentEventConflict
		}
		if row.State == "manual_review" && source != "manual" {
			return ErrPaymentEventConflict
		}
		if row.State != "pending" && row.State != "processing" && row.State != "manual_review" {
			return ErrPaymentEventConflict
		}
		old := row.Version
		row.State = "processing"
		row.Attempts++
		if source == "automatic" {
			row.RecoveryAttempts++
		}
		row.Version++
		row.LeaseOwner = hex.EncodeToString(token)
		row.LeaseUntil = now + 120
		row.UpdatedAt = now
		result := tx.Model(&PaymentEventInbox{}).Where("id = ? AND version = ?", id, old).Updates(map[string]any{"state": row.State, "attempts": row.Attempts, "recovery_attempts": row.RecoveryAttempts, "version": row.Version, "lease_owner": row.LeaseOwner, "lease_until": row.LeaseUntil, "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrPaymentEventConflict
		}
		claimed = true
		return nil
	})
	return row, claimed, err
}

func FinishPaymentEvent(ctx context.Context, row PaymentEventInbox, success bool, receiptMismatch bool) error {
	now := time.Now().Unix()
	state, message := "pending", "Verified payment fulfillment requires retry"
	if success {
		state, message = "completed", ""
	} else if receiptMismatch || row.RecoveryAttempts >= PaymentEventMaxAttempts {
		state = "manual_review"
	}
	if receiptMismatch {
		message = "Verified payment receipt requires reconciliation"
	}
	updates := map[string]any{"state": state, "last_error": message, "version": row.Version + 1, "retry_at": now + 120, "lease_owner": "", "lease_until": 0, "updated_at": now}
	if success {
		updates["completed_at"] = now
	}
	result := DB.WithContext(ctx).Model(&PaymentEventInbox{}).Where("id = ? AND version = ? AND state = ? AND lease_owner = ?", row.ID, row.Version, "processing", row.LeaseOwner).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrPaymentEventConflict
	}
	return nil
}

func ListPaymentEvents(ctx context.Context, provider, state string, before, limit int) ([]PaymentEventInbox, error) {
	rows := []PaymentEventInbox{}
	q := DB.WithContext(ctx).Order("id DESC").Limit(min(max(limit, 1), 100))
	if provider != "" {
		q = q.Where("provider = ?", provider)
	}
	if state != "" {
		q = q.Where("state = ?", state)
	}
	if before > 0 {
		q = q.Where("id < ?", before)
	}
	err := q.Find(&rows).Error
	return rows, err
}
func ListRecoverablePaymentEvents(ctx context.Context) ([]PaymentEventInbox, error) {
	var rows []PaymentEventInbox
	now := time.Now().Unix()
	if err := DB.WithContext(ctx).Model(&PaymentEventInbox{}).Where("state = ? AND lease_until <= ? AND recovery_attempts >= ?", "processing", now, PaymentEventMaxAttempts).Updates(map[string]any{"state": "manual_review", "lease_until": 0, "lease_owner": "", "version": gorm.Expr("version + 1"), "last_error": "Verified payment fulfillment requires reconciliation", "updated_at": now}).Error; err != nil {
		return rows, err
	}
	err := DB.WithContext(ctx).Where("recovery_attempts < ? AND ((state = ? AND retry_at <= ?) OR (state = ? AND lease_until <= ?))", PaymentEventMaxAttempts, "pending", now, "processing", now).Order("updated_at,id").Limit(20).Find(&rows).Error
	return rows, err
}
func HasRecoverablePaymentEvents() (bool, error) {
	var count int64
	err := DB.Model(&PaymentEventInbox{}).Where("state IN ?", []string{"pending", "processing"}).Count(&count).Error
	return count > 0, err
}

// PreparePaymentEventOrder rearms only a signature-proven late paid receipt. It
// never creates an order and never infers payment from checkout return or status.
func PreparePaymentEventOrder(ctx context.Context, event VerifiedPaymentEvent) (string, bool, error) {
	kind, done := "", false
	stable := event
	stable.EventID = ""
	raw, err := common.Marshal(stable)
	if err != nil || event.Validate() != nil {
		return kind, done, ErrPaymentEventReceipt
	}
	verify := func(expectedAmount, expectedCurrency, previous string, money float64, success bool) error {
		if previous != "" && previous != string(raw) {
			return ErrPaymentEventReceipt
		}
		if expectedAmount != "" && expectedAmount != event.Amount || expectedCurrency != "" && expectedCurrency != event.Currency {
			return ErrPaymentEventReceipt
		}
		// Legacy non-Stripe orders have a face value but no currency snapshot.
		// The original paid receipt still proves the currency; never invent one
		// for an already-successful historical order.
		if !success && event.Provider != PaymentProviderStripe && expectedAmount == "" {
			amount := decimal.NewFromFloat(money)
			if event.Provider == PaymentProviderCreem {
				amount = amount.Mul(decimal.NewFromInt(100))
			}
			if amount.String() != event.Amount {
				return ErrPaymentEventReceipt
			}
		}
		return nil
	}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if event.Provider != PaymentProviderWaffo {
			var sub SubscriptionOrder
			err := lockForUpdate(tx).Where("trade_no = ?", event.OrderNo).First(&sub).Error
			if err == nil {
				if sub.PaymentProvider != event.Provider {
					return ErrPaymentEventReceipt
				}
				if event.Provider == PaymentProviderStripe && sub.StripeSessionID != "" && sub.StripeSessionID != event.PaymentID {
					return ErrPaymentEventReceipt
				}
				if event.Provider == PaymentProviderWaffoPancake && event.CustomerID != fmt.Sprintf("new-api-user-%d", sub.UserId) {
					return ErrPaymentEventReceipt
				}
				kind, done = "subscription", sub.Status == common.TopUpStatusSuccess
				if err := verify(sub.ExpectedPaymentAmount, sub.ExpectedPaymentCurrency, sub.VerifiedEventReceipt, sub.Money, done); err != nil {
					return err
				}
				if !done && sub.VerifiedEventReceipt == "" {
					if err := tx.Model(&sub).Update("verified_event_receipt", string(raw)).Error; err != nil {
						return err
					}
				}
				if sub.Status == common.TopUpStatusFailed || sub.Status == common.TopUpStatusExpired {
					return tx.Model(&sub).Where("status = ?", sub.Status).Update("status", common.TopUpStatusPending).Error
				}
				if sub.Status != common.TopUpStatusPending && !done {
					return ErrPaymentEventReceipt
				}
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		var topup TopUp
		if err := lockForUpdate(tx).Where("trade_no = ?", event.OrderNo).First(&topup).Error; err != nil {
			return err
		}
		if topup.PaymentProvider != event.Provider {
			return ErrPaymentEventReceipt
		}
		if event.Provider == PaymentProviderWaffoPancake && event.CustomerID != fmt.Sprintf("new-api-user-%d", topup.UserId) {
			return ErrPaymentEventReceipt
		}
		if event.Provider == PaymentProviderStripe && topup.StripeSessionID != "" && topup.StripeSessionID != event.PaymentID {
			return ErrPaymentEventReceipt
		}
		kind, done = "topup", topup.Status == common.TopUpStatusSuccess
		if err := verify(topup.ExpectedPaymentAmount, topup.ExpectedPaymentCurrency, topup.VerifiedEventReceipt, topup.Money, done); err != nil {
			return err
		}
		if !done && topup.VerifiedEventReceipt == "" {
			if err := tx.Model(&topup).Update("verified_event_receipt", string(raw)).Error; err != nil {
				return err
			}
		}
		if topup.Status == common.TopUpStatusFailed || topup.Status == common.TopUpStatusExpired {
			return tx.Model(&topup).Where("status = ?", topup.Status).Update("status", common.TopUpStatusPending).Error
		}
		if topup.Status != common.TopUpStatusPending && !done {
			return ErrPaymentEventReceipt
		}
		return nil
	})
	return kind, done, err
}

func DecodePaymentEvent(row PaymentEventInbox) (VerifiedPaymentEvent, error) {
	var event VerifiedPaymentEvent
	if common.Unmarshal([]byte(row.Payload), &event) != nil || event.Validate() != nil {
		return event, ErrPaymentEventReceipt
	}
	stable := event
	stable.EventID = ""
	encoded, err := common.Marshal(stable)
	if err != nil {
		return event, err
	}
	sum := sha256.Sum256(encoded)
	if hex.EncodeToString(sum[:]) != row.ReceiptHash || event.Provider != row.Provider || event.PaymentID != row.PaymentID || event.OrderNo != row.OrderNo || event.Amount != row.Amount || event.Currency != row.Currency {
		return event, ErrPaymentEventReceipt
	}
	return event, nil
}
