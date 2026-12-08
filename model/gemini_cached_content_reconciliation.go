package model

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type GeminiCachedContentReconciliation struct {
	ID                int64     `json:"id"`
	SubmissionID      int64     `json:"submission_id" gorm:"uniqueIndex;not null"`
	SubmissionVersion int64     `json:"submission_version"`
	OriginalState     string    `json:"original_state" gorm:"type:varchar(16)"`
	ActorID           int       `json:"actor_id"`
	Action            string    `json:"action" gorm:"type:varchar(32)"`
	Reason            string    `json:"reason" gorm:"type:varchar(512)"`
	BodyDigest        string    `json:"body_digest" gorm:"type:varchar(64)"`
	ChargeID          int64     `json:"charge_id" gorm:"uniqueIndex;not null"`
	Status            string    `json:"status" gorm:"type:varchar(16)"`
	CreatedAt         time.Time `json:"created_at"`
}

// An administrator explicitly releases a hold whose provider result remains
// unknown. The original submission state remains unchanged for the audit trail.
// The decision and the exact refund intent commit together; their financial
// request identity is the original hold, never a caller-supplied amount.
func ReleaseGeminiCachedContentUnknownHold(ctx context.Context, id, version int64, actorID int, reason string, rawBody []byte) (*GeminiCachedContentReconciliation, *GeminiCachedContentCharge, error) {
	if id <= 0 || version <= 0 || actorID <= 0 || strings.TrimSpace(reason) == "" || len(reason) > 512 {
		return nil, nil, ErrGeminiCachedContentInput
	}
	var decision *GeminiCachedContentReconciliation
	var charge *GeminiCachedContentCharge
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var actor User
		if err := lockForUpdate(tx).First(&actor, actorID).Error; err != nil {
			return err
		}
		if actor.Role != common.RoleRootUser || actor.Status != common.UserStatusEnabled || actor.SubsiteID != 0 {
			return ErrGeminiCachedContentInput
		}
		var row GeminiCachedContentSubmission
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		if row.Version != version || row.Kind != "create" || row.ChargeID != 0 || row.ReconciliationID != 0 || row.State != "uncertain" && row.State != "submitted" {
			return ErrGeminiCachedContentConflict
		}
		// A prepared request still inside the provider's five-minute deadline
		// must finish before a manual decision can race its response.
		now, err := getDBTimestampTxStrict(tx)
		if err != nil {
			return err
		}
		if row.CreatedAt.Add(6 * time.Minute).After(time.Unix(now, 0).UTC()) {
			return ErrGeminiCachedContentConflict
		}
		charge = &GeminiCachedContentCharge{RequestID: row.RequestID, UserID: row.UserID, TokenID: row.TokenID, SubsiteID: row.SubsiteID, GroupName: row.GroupName, Kind: "admin_release", Quota: 0, Refund: true, FundingIntent: row.FundingIntent, UsageIntent: "null", Status: "pending"}
		if err := tx.Create(charge).Error; err != nil {
			return err
		}
		digest := sha256.Sum256(rawBody)
		decision = &GeminiCachedContentReconciliation{SubmissionID: id, SubmissionVersion: version, OriginalState: row.State, ActorID: actorID, Action: "release_hold", Reason: strings.TrimSpace(reason), BodyDigest: fmt.Sprintf("%x", digest), ChargeID: charge.ID, Status: "pending"}
		if err := tx.Create(decision).Error; err != nil {
			return err
		}
		result := tx.Model(&row).Where("version = ? AND charge_id = 0 AND reconciliation_id = 0", version).Updates(map[string]any{"charge_id": charge.ID, "reconciliation_id": decision.ID, "resolution_state": "release_pending", "version": version + 1})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrGeminiCachedContentConflict
		}
		return nil
	})
	return decision, charge, err
}
