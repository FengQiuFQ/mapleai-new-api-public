package model

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	InvoiceMaximumAmountCNY = "9999999999.99"

	InvoicePendingReview = "PENDING_REVIEW"
	InvoiceSubmitting    = "SUBMITTING"
	InvoiceUnknown       = "UNKNOWN"
	InvoiceQueued        = "QUEUED"
	InvoicePending       = "PENDING"
	InvoiceCompleted     = "COMPLETED"
	InvoiceRejected      = "REJECTED"
	InvoiceCancelled     = "CANCELLED"
)

var (
	ErrInvoiceInput    = errors.New("Invalid invoice parameters")
	ErrInvoiceConflict = errors.New("Invoice or its sources changed; refresh before retrying")
	ErrInvoiceDisabled = errors.New("Invoice service is not enabled")
)

type InvoiceConfig struct {
	ID                      int    `json:"-" gorm:"primaryKey"`
	Version                 int64  `json:"version"`
	Enabled                 bool   `json:"enabled"`
	APIBaseURL              string `json:"api_base_url" gorm:"type:varchar(512)"`
	APIKeyCiphertext        string `json:"-" gorm:"type:text"`
	WebhookSecretCiphertext string `json:"-" gorm:"type:text"`
	SurchargePercent        string `json:"surcharge_percent" gorm:"type:varchar(40)"`
	CNYToBalanceRate        string `json:"cny_to_balance_rate" gorm:"type:varchar(40)"`
	DefaultItem             string `json:"default_item" gorm:"type:varchar(200)"`
	MinAmountCNY            string `json:"min_amount_cny" gorm:"type:varchar(40)"`
	WebhookURL              string `json:"webhook_url" gorm:"type:varchar(1024)"`
	WebhookLeaseOwner       string `json:"-" gorm:"type:varchar(64)"`
	WebhookLeaseUntil       int64  `json:"-"`
}

type InvoiceRequest struct {
	ID                       int             `json:"id"`
	InvoiceNo                string          `json:"invoice_no" gorm:"type:varchar(64);uniqueIndex"`
	UserID                   int             `json:"user_id" gorm:"index;uniqueIndex:idx_invoice_user_idempotency,priority:1"`
	IdempotencyKey           string          `json:"-" gorm:"type:varchar(64);uniqueIndex:idx_invoice_user_idempotency,priority:2"`
	PayloadHash              string          `json:"-" gorm:"type:varchar(64)"`
	Status                   string          `json:"status" gorm:"type:varchar(24);index"`
	Version                  int64           `json:"version"`
	InvoiceAmountCNY         string          `json:"invoice_amount_cny" gorm:"type:varchar(80)"`
	FeeAmountCNY             string          `json:"fee_amount_cny" gorm:"type:varchar(80)"`
	FeeQuota                 int             `json:"fee_quota"`
	FeeRefunded              bool            `json:"fee_refunded"`
	BuyerName                string          `json:"buyer_name" gorm:"type:varchar(200)"`
	BuyerTaxID               string          `json:"buyer_tax_id" gorm:"type:varchar(64)"`
	Category                 string          `json:"category" gorm:"type:varchar(16)"`
	Seller                   string          `json:"seller" gorm:"type:varchar(16)"`
	TaxRate                  string          `json:"tax_rate" gorm:"type:varchar(24)"`
	ItemName                 string          `json:"item_name" gorm:"type:varchar(200)"`
	Specification            string          `json:"specification" gorm:"type:varchar(200)"`
	Unit                     string          `json:"unit" gorm:"type:varchar(32)"`
	Remark                   string          `json:"remark" gorm:"type:varchar(500)"`
	UpstreamID               string          `json:"-" gorm:"type:varchar(128)"`
	UpstreamOrigin           string          `json:"-" gorm:"type:varchar(512)"`
	UpstreamAPIKeyCiphertext string          `json:"-" gorm:"type:text"`
	Downloadable             bool            `json:"downloadable"`
	RedFlushStatus           string          `json:"red_flush_status" gorm:"type:varchar(24)"`
	UpstreamRefunded         bool            `json:"upstream_refunded"`
	LastWebhookSequence      int64           `json:"-"`
	ReviewedBy               int             `json:"reviewed_by"`
	LastError                string          `json:"last_error" gorm:"type:varchar(128)"`
	CreatedAt                int64           `json:"created_at"`
	UpdatedAt                int64           `json:"updated_at"`
	Sources                  []InvoiceSource `json:"sources,omitempty" gorm:"-"`
}

// A row is permanently retained. ActiveInvoiceID is released only after an
// authoritative cancellation/rejection/red-flush; it is never inferred from a
// timeout or an absent upstream response.
type InvoiceSource struct {
	ID              string `json:"id" gorm:"primaryKey;type:varchar(64)"`
	Kind            string `json:"kind" gorm:"type:varchar(16)"`
	SourceID        int    `json:"source_id"`
	UserID          int    `json:"-" gorm:"index"`
	Reference       string `json:"reference" gorm:"type:varchar(255)"`
	AmountCNY       string `json:"amount_cny" gorm:"type:varchar(80)"`
	CreditedQuota   int    `json:"credited_quota"`
	ActiveInvoiceID int    `json:"active_invoice_id" gorm:"index"`
	Eligible        bool   `json:"eligible" gorm:"-"`
	Reason          string `json:"reason" gorm:"-"`
	CreatedAt       int64  `json:"created_at"`
}

type InvoiceRequestSource struct {
	ID        int    `json:"-"`
	InvoiceID int    `json:"invoice_id" gorm:"index;uniqueIndex:idx_invoice_source_snapshot,priority:1"`
	SourceKey string `json:"id" gorm:"type:varchar(64);uniqueIndex:idx_invoice_source_snapshot,priority:2"`
	Snapshot  string `json:"-" gorm:"type:text"`
}

type InvoiceFeeEntry struct {
	ID        int
	InvoiceID int    `gorm:"uniqueIndex:idx_invoice_fee_operation,priority:1"`
	Operation string `gorm:"type:varchar(16);uniqueIndex:idx_invoice_fee_operation,priority:2"`
	UserID    int    `gorm:"index"`
	Delta     int
	CreatedAt int64
}

type InvoiceWebhookEvent struct {
	EventID   string `gorm:"primaryKey;type:varchar(128)"`
	InvoiceID int    `gorm:"index"`
	CreatedAt int64
}

func InvoiceMigrationModels() []any {
	return []any{&InvoiceConfig{}, &InvoiceRequest{}, &InvoiceSource{}, &InvoiceRequestSource{}, &InvoiceFeeEntry{}, &InvoiceWebhookEvent{}}
}

func ReadInvoiceConfig(ctx context.Context) (InvoiceConfig, error) {
	row := InvoiceConfig{ID: 1, Version: 1, SurchargePercent: "1", CNYToBalanceRate: "1", DefaultItem: "技术服务费", MinAmountCNY: "0.01"}
	if err := DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return row, err
	}
	err := DB.WithContext(ctx).First(&row, 1).Error
	return row, err
}

func LockInvoiceConfig(tx *gorm.DB) (InvoiceConfig, error) {
	var row InvoiceConfig
	err := lockForUpdate(tx).First(&row, 1).Error
	return row, err
}

func NewInvoiceNo() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "INV-" + hex.EncodeToString(raw), nil
}

func GetInvoice(ctx context.Context, id, userID int) (InvoiceRequest, error) {
	var row InvoiceRequest
	q := DB.WithContext(ctx)
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	err := q.First(&row, id).Error
	if err == nil {
		var snapshots []InvoiceRequestSource
		err = DB.WithContext(ctx).Where("invoice_id = ?", id).Order("id").Find(&snapshots).Error
		for _, snapshot := range snapshots {
			var source InvoiceSource
			if common.Unmarshal([]byte(snapshot.Snapshot), &source) == nil {
				row.Sources = append(row.Sources, source)
			}
		}
	}
	return row, err
}

func ListInvoices(ctx context.Context, userID, before int) ([]InvoiceRequest, error) {
	rows := []InvoiceRequest{}
	q := DB.WithContext(ctx).Order("id DESC").Limit(100)
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	if before > 0 {
		q = q.Where("id < ?", before)
	}
	err := q.Find(&rows).Error
	return rows, err
}

// InvoiceFeeDeltaTx belongs to the same transaction as the state transition.
// The unique operation receipt prevents duplicate debits/refunds after restart.
func InvoiceFeeDeltaTx(tx *gorm.DB, row *InvoiceRequest, operation string, delta int) error {
	entry := InvoiceFeeEntry{InvoiceID: row.ID, Operation: operation, UserID: row.UserID, Delta: delta, CreatedAt: time.Now().Unix()}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&entry)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrInvoiceConflict
	}
	_, _, err := ApplyUserWalletDeltaTx(tx, row.UserID, delta)
	return err
}
