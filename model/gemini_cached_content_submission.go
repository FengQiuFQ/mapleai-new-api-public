package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"gorm.io/gorm"
)

// Submission records the send boundary before a non-idempotent provider call.
// A lost create response is retained for reconciliation; recovery never creates
// a second remote resource or guesses that the first request was free.
type GeminiCachedContentSubmission struct {
	ID               int64
	RequestID        string `gorm:"type:varchar(128);uniqueIndex;not null"`
	PublicID         string `gorm:"type:varchar(64);index;not null"`
	ResourceID       int64  `gorm:"index"`
	UserID           int
	TokenID          int
	SubsiteID        int
	GroupName        string `gorm:"type:varchar(191)"`
	Kind             string `gorm:"type:varchar(16)"`
	ChannelID        int
	CredentialHash   string `gorm:"type:varchar(64)"`
	FundingIntent    string `gorm:"type:text;not null"`
	State            string `gorm:"type:varchar(16);index;not null"`
	ChargeID         int64
	Version          int64
	ReconciliationID int64
	ResolutionState  string `gorm:"type:varchar(24)"`
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func BeginGeminiCachedContentSubmission(ctx context.Context, row *GeminiCachedContentSubmission) error {
	if row == nil || row.ID != 0 || row.UserID <= 0 || row.TokenID <= 0 || row.ChannelID <= 0 || row.RequestID == "" || len(row.RequestID) > 128 || row.PublicID == "" || row.GroupName == "" || row.GroupName == "auto" || len(row.CredentialHash) != 64 || !ojson.ValidBytes([]byte(row.FundingIntent)) || row.Kind != "create" && row.Kind != "patch" {
		return ErrGeminiCachedContentInput
	}
	row.State = "submitted"
	row.Version = 1
	return DB.WithContext(ctx).Create(row).Error
}

func MarkGeminiCachedContentSubmissionUncertain(ctx context.Context, requestID string) error {
	return DB.WithContext(ctx).Model(&GeminiCachedContentSubmission{}).Where("request_id = ? AND state = ?", requestID, "submitted").Updates(map[string]any{"state": "uncertain", "version": gorm.Expr("version + 1")}).Error
}

func attachGeminiCacheSubmissionCharge(tx *gorm.DB, charge *GeminiCachedContentCharge) error {
	var submission GeminiCachedContentSubmission
	err := lockForUpdate(tx).Where("request_id = ?", charge.RequestID).First(&submission).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // Model fixtures and migration tooling can import durable charges.
	}
	if err != nil {
		return err
	}
	if submission.UserID != charge.UserID || submission.TokenID != charge.TokenID || submission.SubsiteID != charge.SubsiteID || submission.GroupName != charge.GroupName || submission.FundingIntent != charge.FundingIntent || submission.ChargeID != 0 && submission.ChargeID != charge.ID {
		return ErrGeminiCachedContentConflict
	}
	return tx.Model(&submission).Updates(map[string]any{"state": "resolved", "charge_id": charge.ID, "version": submission.Version + 1}).Error
}

// SaveStandalone records a known refund or input-only settlement after cleanup.
// Its request identity is the same identity used for the original reservation.
func SaveStandaloneGeminiCachedContentCharge(ctx context.Context, charge *GeminiCachedContentCharge) error {
	if charge == nil || charge.ResourceID != 0 || charge.UserID <= 0 || charge.TokenID <= 0 || charge.Quota < 0 || charge.InputTokens < 0 || charge.RequestID == "" || !strings.HasPrefix(charge.RequestID, "gcache:") || !ojson.ValidBytes([]byte(charge.FundingIntent)) || !ojson.ValidBytes([]byte(charge.UsageIntent)) {
		return ErrGeminiCachedContentInput
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing GeminiCachedContentCharge
		err := tx.Where("request_id = ?", charge.RequestID).First(&existing).Error
		if err == nil {
			if existing.Quota != charge.Quota || existing.Refund != charge.Refund || existing.FundingIntent != charge.FundingIntent || existing.UsageIntent != charge.UsageIntent {
				return ErrGeminiCachedContentConflict
			}
			*charge = existing
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		charge.Status = "pending"
		if err := tx.Create(charge).Error; err != nil {
			return err
		}
		return attachGeminiCacheSubmissionCharge(tx, charge)
	})
}

func ListGeminiCachedContentMutationSubmissions(ctx context.Context, resourceID int64) ([]GeminiCachedContentSubmission, error) {
	var rows []GeminiCachedContentSubmission
	err := DB.WithContext(ctx).Where("resource_id = ? AND state IN ? AND kind = ?", resourceID, []string{"submitted", "uncertain"}, "patch").Order("id").Find(&rows).Error
	return rows, err
}

func ListUncertainGeminiCachedContentSubmissions(ctx context.Context, limit int) ([]GeminiCachedContentSubmission, error) {
	var rows []GeminiCachedContentSubmission
	err := DB.WithContext(ctx).Where("state IN ? AND kind = ? AND charge_id = 0 AND reconciliation_id = 0", []string{"submitted", "uncertain"}, "create").Order("id").Limit(min(max(limit, 1), 100)).Find(&rows).Error
	return rows, err
}
