package model

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func invoiceLockOwnerTx(tx *gorm.DB, id int) (InvoiceRequest, error) {
	var row InvoiceRequest
	if err := tx.Select("id", "user_id").First(&row, id).Error; err != nil {
		return row, err
	}
	var user User
	if err := lockForUpdate(tx).Select("id").First(&user, row.UserID).Error; err != nil {
		return row, err
	}
	err := lockForUpdate(tx).First(&row, id).Error
	return row, err
}

func ClaimInvoiceSubmission(ctx context.Context, id int, version int64, operator int, origin string, configVersion int64, sealedKey string) (InvoiceRequest, error) {
	var row InvoiceRequest
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		cfg, err := LockInvoiceConfig(tx)
		if err != nil {
			return err
		}
		if cfg.APIBaseURL != origin || cfg.Version != configVersion || sealedKey == "" {
			return ErrInvoiceConflict
		}
		row, err = invoiceLockOwnerTx(tx, id)
		if err != nil {
			return err
		}
		if row.Version != version || row.Status != InvoicePendingReview {
			return ErrInvoiceConflict
		}
		result := tx.Model(&InvoiceRequest{}).Where("id = ? AND version = ? AND status = ?", id, version, InvoicePendingReview).Updates(map[string]any{"status": InvoiceSubmitting, "version": version + 1, "reviewed_by": operator, "upstream_origin": origin, "upstream_api_key_ciphertext": sealedKey, "last_error": "", "updated_at": time.Now().Unix()})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrInvoiceConflict
		}
		row.Status, row.Version, row.ReviewedBy, row.UpstreamOrigin = InvoiceSubmitting, version+1, operator, origin
		row.UpstreamAPIKeyCiphertext = sealedKey
		return nil
	})
	return row, err
}

func InvoiceSubmissionFailed(ctx context.Context, id int, version int64, definite bool) error {
	state, message := InvoiceUnknown, "Submission result is unknown; synchronize before any further action"
	if definite {
		state, message = InvoicePendingReview, "The provider rejected submission; review its configuration before retrying"
	}
	result := DB.WithContext(ctx).Model(&InvoiceRequest{}).Where("id = ? AND version = ? AND status = ?", id, version, InvoiceSubmitting).Updates(map[string]any{"status": state, "version": version + 1, "last_error": message, "updated_at": time.Now().Unix()})
	return result.Error
}

func releaseInvoiceSourcesTx(tx *gorm.DB, row *InvoiceRequest) error {
	if err := tx.Model(&InvoiceSource{}).Where("active_invoice_id = ?", row.ID).Update("active_invoice_id", 0).Error; err != nil {
		return err
	}
	if !row.FeeRefunded {
		if err := InvoiceFeeDeltaTx(tx, row, "refund", row.FeeQuota); err != nil {
			return err
		}
		row.FeeRefunded = true
	}
	return nil
}

func RejectInvoice(ctx context.Context, id int, version int64, operator int, reason string, cancel bool) (InvoiceRequest, error) {
	var row InvoiceRequest
	refunded := 0
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		row, err = invoiceLockOwnerTx(tx, id)
		if err != nil {
			return err
		}
		if row.Version != version || row.Status != InvoicePendingReview {
			return ErrInvoiceConflict
		}
		before := row.FeeRefunded
		if err := releaseInvoiceSourcesTx(tx, &row); err != nil {
			return err
		}
		if !before {
			refunded = row.FeeQuota
		}
		row.Status = InvoiceRejected
		if cancel {
			row.Status = InvoiceCancelled
		}
		row.Version++
		row.ReviewedBy = operator
		row.LastError = reason
		row.UpdatedAt = time.Now().Unix()
		return tx.Save(&row).Error
	})
	if err == nil && refunded > 0 {
		SyncCommittedUserWalletDelta(row.UserID, refunded, "invoice_fee_refund")
	}
	return row, err
}

type InvoiceSnapshotUpdate struct {
	InvoiceNo      string
	UpstreamID     string
	Status         string
	RedFlushStatus string
	Downloadable   bool
	Refunded       bool
	EventID        string
	Sequence       int64
}

func invoiceStatusRank(status string) int {
	switch status {
	case InvoicePendingReview:
		return 0
	case InvoiceSubmitting, InvoiceUnknown:
		return 1
	case InvoiceQueued:
		return 2
	case InvoicePending:
		return 3
	case InvoiceCompleted:
		return 4
	case InvoiceRejected, InvoiceCancelled:
		return 5
	}
	return -1
}

func ApplyInvoiceSnapshot(ctx context.Context, input InvoiceSnapshotUpdate) (InvoiceRequest, error) {
	var row InvoiceRequest
	refunded := 0
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("invoice_no = ?", input.InvoiceNo).First(&row).Error; err != nil {
			return err
		}
		var err error
		row, err = invoiceLockOwnerTx(tx, row.ID)
		if err != nil {
			return err
		}
		if row.Status == InvoicePendingReview || row.UpstreamOrigin == "" {
			return ErrInvoiceConflict
		}
		if input.UpstreamID == "" || len(input.UpstreamID) > 128 || row.UpstreamID != "" && row.UpstreamID != input.UpstreamID {
			return ErrInvoiceConflict
		}
		if input.EventID != "" {
			if len(input.EventID) > 128 || input.Sequence < 1 {
				return ErrInvoiceInput
			}
			event := InvoiceWebhookEvent{EventID: input.EventID, InvoiceID: row.ID, CreatedAt: time.Now().Unix()}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&event)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				var old InvoiceWebhookEvent
				if err := tx.First(&old, "event_id = ?", input.EventID).Error; err != nil {
					return err
				}
				if old.InvoiceID != row.ID {
					return ErrInvoiceConflict
				}
				return nil
			}
			if row.LastWebhookSequence >= input.Sequence {
				return nil
			}
		}
		if invoiceStatusRank(input.Status) < 0 {
			return ErrInvoiceInput
		}
		if invoiceStatusRank(input.Status) >= invoiceStatusRank(row.Status) {
			row.Status = input.Status
		}
		if row.RedFlushStatus != "COMPLETED" && input.RedFlushStatus != "" {
			row.RedFlushStatus = input.RedFlushStatus
		}
		row.UpstreamID = input.UpstreamID
		row.UpstreamRefunded = row.UpstreamRefunded || input.Refunded
		row.Downloadable = row.Downloadable || input.Downloadable
		if input.Sequence > row.LastWebhookSequence {
			row.LastWebhookSequence = input.Sequence
		}
		if row.Status == InvoiceRejected || row.Status == InvoiceCancelled || row.RedFlushStatus == "COMPLETED" {
			row.Downloadable = false
			before := row.FeeRefunded
			if err := releaseInvoiceSourcesTx(tx, &row); err != nil {
				return err
			}
			if !before {
				refunded = row.FeeQuota
			}
		}
		row.Version++
		row.UpdatedAt = time.Now().Unix()
		row.LastError = ""
		return tx.Save(&row).Error
	})
	if err == nil && refunded > 0 {
		SyncCommittedUserWalletDelta(row.UserID, refunded, "invoice_fee_refund")
	}
	return row, err
}

func ListRecoverableInvoices(ctx context.Context) ([]InvoiceRequest, error) {
	rows := []InvoiceRequest{}
	// Completed documents can later be red-flushed by the issuer. Recheck them
	// at a slower cadence, including after an issuer configuration change when
	// only their frozen credential can receive the authoritative final state.
	now := time.Now()
	if err := DB.WithContext(ctx).Where("status IN ? AND updated_at <= ?", []string{InvoiceSubmitting, InvoiceUnknown, InvoiceQueued, InvoicePending}, now.Add(-2*time.Minute).Unix()).Order("updated_at,id").Limit(15).Find(&rows).Error; err != nil {
		return nil, err
	}
	var completed []InvoiceRequest
	if err := DB.WithContext(ctx).Where("status = ? AND red_flush_status <> ? AND updated_at <= ?", InvoiceCompleted, "COMPLETED", now.Add(-6*time.Hour).Unix()).Order("updated_at,id").Limit(20 - len(rows)).Find(&completed).Error; err != nil {
		return nil, err
	}
	return append(rows, completed...), nil
}

func InvoiceIsNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }
