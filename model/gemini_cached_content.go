// Adapted from kiss-kedaya/sub2api@77003c18e57a67d0236a7d418f176df52feb1c98,
// including ranxi2001/sub2api@9620d315; LGPL-3.0-or-later.
package model

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"gorm.io/gorm"
)

var (
	ErrGeminiCachedContentNotFound = errors.New("cached content was not found")
	ErrGeminiCachedContentConflict = errors.New("another update to this cached content is in progress")
	ErrGeminiCachedContentInput    = errors.New("invalid cached content state")
)

type GeminiCacheOwner struct {
	UserID    int    `json:"user_id"`
	TokenID   int    `json:"token_id"`
	SubsiteID int    `json:"subsite_id"`
	Group     string `json:"group"`
}

// GeminiCachedContent exposes an opaque public ID. Upstream names and the
// credential fingerprint are server-only and never appear in its public view.
type GeminiCachedContent struct {
	ID                 int64          `json:"-"`
	PublicID           string         `json:"-" gorm:"type:varchar(64);uniqueIndex;not null"`
	UserID             int            `json:"-" gorm:"index;not null"`
	TokenID            int            `json:"-" gorm:"index:idx_gcache_owner,priority:1;not null"`
	SubsiteID          int            `json:"-" gorm:"index;not null"`
	GroupName          string         `json:"-" gorm:"type:varchar(191);index:idx_gcache_owner,priority:2;not null"`
	ChannelID          int            `json:"-" gorm:"index;not null"`
	CredentialHash     string         `json:"-" gorm:"type:varchar(64);not null"`
	UpstreamName       string         `json:"-" gorm:"type:varchar(512);not null"`
	Model              string         `json:"-" gorm:"type:varchar(255);not null"`
	UpstreamModel      string         `json:"-" gorm:"type:varchar(512);not null"`
	DisplayName        string         `json:"-" gorm:"type:varchar(512)"`
	TotalTokenCount    int64          `json:"-" gorm:"type:bigint;not null"`
	ExpireTime         time.Time      `json:"-" gorm:"index;not null"`
	Ready              bool           `json:"-" gorm:"not null"`
	PendingChargeID    int64          `json:"-" gorm:"index"`
	PendingExpireTime  *time.Time     `json:"-"`
	MutationToken      string         `json:"-" gorm:"type:varchar(64);index:idx_gcache_mutation,priority:1"`
	MutationLeaseUntil int64          `json:"-" gorm:"index:idx_gcache_mutation,priority:2"`
	Version            int64          `json:"-" gorm:"not null"`
	CreatedAt          time.Time      `json:"-"`
	UpdatedAt          time.Time      `json:"-"`
	DeletedAt          gorm.DeletedAt `json:"-" gorm:"index"`
}

// GeminiCachedContentCharge is an immutable, credential-free settlement intent.
// It is committed with the resource state before an unpaid cache becomes usable.
type GeminiCachedContentCharge struct {
	ID                int64
	RequestID         string `gorm:"type:varchar(128);uniqueIndex;not null"`
	ResourceID        int64  `gorm:"index;not null"`
	UserID            int
	TokenID           int
	SubsiteID         int
	GroupName         string `gorm:"type:varchar(191)"`
	Kind              string `gorm:"type:varchar(16)"`
	Quota             int
	Refund            bool
	InputTokens       int64
	StorageTokenHours float64
	FundingIntent     string `gorm:"type:text;not null"`
	UsageIntent       string `gorm:"type:text;not null"`
	Status            string `gorm:"type:varchar(16);index"`
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func GeminiCachedContentMigrationModels() []any {
	return []any{&GeminiCachedContent{}, &GeminiCachedContentCharge{}, &GeminiCachedContentSubmission{}, &GeminiCachedContentReconciliation{}}
}

func (r *GeminiCachedContent) Owner() GeminiCacheOwner {
	return GeminiCacheOwner{UserID: r.UserID, TokenID: r.TokenID, SubsiteID: r.SubsiteID, Group: r.GroupName}
}

func geminiCacheOwnerQuery(tx *gorm.DB, owner GeminiCacheOwner) *gorm.DB {
	return tx.Where("user_id = ? AND token_id = ? AND subsite_id = ? AND group_name = ?", owner.UserID, owner.TokenID, owner.SubsiteID, owner.Group)
}

func GetGeminiCachedContentForOwner(ctx context.Context, owner GeminiCacheOwner, publicID string, now time.Time) (*GeminiCachedContent, error) {
	var row GeminiCachedContent
	err := geminiCacheOwnerQuery(DB.WithContext(ctx), owner).Where("public_id = ? AND ready = ? AND pending_charge_id = 0 AND expire_time > ?", publicID, true, now).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrGeminiCachedContentNotFound
	}
	return &row, err
}

// ResolveIdentity is used only before the auto-group authorizer. Its caller
// must authorize the returned GroupName before channel selection or dispatch.
func GetGeminiCachedContentForIdentity(ctx context.Context, owner GeminiCacheOwner, publicID string, now time.Time) (*GeminiCachedContent, error) {
	var row GeminiCachedContent
	err := DB.WithContext(ctx).Where("user_id = ? AND token_id = ? AND subsite_id = ? AND public_id = ? AND ready = ? AND pending_charge_id = 0 AND expire_time > ?", owner.UserID, owner.TokenID, owner.SubsiteID, publicID, true, now).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrGeminiCachedContentNotFound
	}
	return &row, err
}

func ListGeminiCachedContentsForOwner(ctx context.Context, owner GeminiCacheOwner, before int64, limit int, now time.Time) ([]GeminiCachedContent, error) {
	if limit < 1 || limit > 1001 {
		return nil, ErrGeminiCachedContentInput
	}
	query := geminiCacheOwnerQuery(DB.WithContext(ctx), owner).Where("ready = ? AND pending_charge_id = 0 AND expire_time > ?", true, now)
	if before > 0 {
		query = query.Where("id < ?", before)
	}
	var rows []GeminiCachedContent
	err := query.Order("id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

func validGeminiCacheCharge(row *GeminiCachedContent, charge *GeminiCachedContentCharge) bool {
	return row != nil && charge != nil && charge.RequestID != "" && len(charge.RequestID) <= 128 && charge.UserID == row.UserID && charge.TokenID == row.TokenID && charge.SubsiteID == row.SubsiteID && charge.GroupName == row.GroupName && charge.Quota >= 0 && charge.InputTokens >= 0 && charge.StorageTokenHours >= 0 && !math.IsInf(charge.StorageTokenHours, 0) && !math.IsNaN(charge.StorageTokenHours) && ojson.ValidBytes([]byte(charge.FundingIntent)) && ojson.ValidBytes([]byte(charge.UsageIntent))
}

func CreateGeminiCachedContentCharged(ctx context.Context, row *GeminiCachedContent, charge *GeminiCachedContentCharge) error {
	if !validGeminiCacheCharge(row, charge) || row.ID != 0 || row.UserID <= 0 || row.TokenID <= 0 || row.ChannelID <= 0 || row.PublicID == "" || len(row.CredentialHash) != 64 || row.TotalTokenCount <= 0 || strings.TrimSpace(row.GroupName) == "" {
		return ErrGeminiCachedContentInput
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row.Ready = false
		row.Version = 1
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		charge.ResourceID = row.ID
		charge.Status = "pending"
		if err := tx.Create(charge).Error; err != nil {
			return err
		}
		if err := attachGeminiCacheSubmissionCharge(tx, charge); err != nil {
			return err
		}
		row.PendingChargeID = charge.ID
		target := row.ExpireTime
		row.PendingExpireTime = &target
		return tx.Model(row).Updates(map[string]any{"pending_charge_id": charge.ID, "pending_expire_time": target}).Error
	})
}

type GeminiCachedContentMutation struct {
	Record GeminiCachedContent
	Token  string
}

func BeginGeminiCachedContentMutation(ctx context.Context, row *GeminiCachedContent, token string, lease time.Duration) (*GeminiCachedContentMutation, error) {
	if row == nil || token == "" || len(token) > 64 || lease < time.Second {
		return nil, ErrGeminiCachedContentInput
	}
	var result *GeminiCachedContentMutation
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current GeminiCachedContent
		if err := lockForUpdate(tx).First(&current, row.ID).Error; err != nil {
			return err
		}
		if !current.Ready || current.PendingChargeID != 0 || current.Version != row.Version || current.MutationToken != "" {
			return ErrGeminiCachedContentConflict
		}
		now, err := getDBTimestampTxStrict(tx)
		if err != nil {
			return err
		}
		until := now + int64(lease/time.Second)
		changed := tx.Model(&GeminiCachedContent{}).Where("id = ? AND version = ? AND mutation_token = ? AND ready = ? AND pending_charge_id = 0", current.ID, current.Version, "", true).Updates(map[string]any{"mutation_token": token, "mutation_lease_until": until})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrGeminiCachedContentConflict
		}
		current.MutationToken, current.MutationLeaseUntil = token, until
		result = &GeminiCachedContentMutation{Record: current, Token: token}
		return nil
	})
	return result, err
}

func CommitGeminiCachedContentMutation(ctx context.Context, mutation *GeminiCachedContentMutation, target time.Time, charge *GeminiCachedContentCharge) error {
	if mutation == nil || mutation.Token == "" || charge != nil && !validGeminiCacheCharge(&mutation.Record, charge) {
		return ErrGeminiCachedContentInput
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row GeminiCachedContent
		if err := lockForUpdate(tx).First(&row, mutation.Record.ID).Error; err != nil {
			return err
		}
		if row.MutationToken != mutation.Token || row.Version != mutation.Record.Version || row.PendingChargeID != 0 || !row.Ready {
			return ErrGeminiCachedContentConflict
		}
		updates := map[string]any{"mutation_token": "", "mutation_lease_until": 0, "version": row.Version + 1}
		if charge == nil {
			updates["expire_time"] = target
		} else {
			charge.ResourceID = row.ID
			charge.Status = "pending"
			if err := tx.Create(charge).Error; err != nil {
				return err
			}
			if err := attachGeminiCacheSubmissionCharge(tx, charge); err != nil {
				return err
			}
			updates["ready"] = false
			updates["pending_charge_id"] = charge.ID
			updates["pending_expire_time"] = target
		}
		changed := tx.Model(&GeminiCachedContent{}).Where("id = ? AND version = ? AND mutation_token = ?", row.ID, row.Version, mutation.Token).Updates(updates)
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return ErrGeminiCachedContentConflict
		}
		return nil
	})
}

func ReleaseGeminiCachedContentMutation(ctx context.Context, mutation *GeminiCachedContentMutation) error {
	if mutation == nil {
		return ErrGeminiCachedContentInput
	}
	return DB.WithContext(ctx).Model(&GeminiCachedContent{}).Where("id = ? AND mutation_token = ?", mutation.Record.ID, mutation.Token).Updates(map[string]any{"mutation_token": "", "mutation_lease_until": 0}).Error
}

// TakeOver uses database time and a token fence. A stale worker cannot publish
// an expiration after another instance has acquired recovery ownership.
func TakeOverGeminiCachedContentMutation(ctx context.Context, id int64, token string, lease time.Duration) (*GeminiCachedContentMutation, error) {
	if id <= 0 || token == "" || len(token) > 64 || lease < time.Second {
		return nil, ErrGeminiCachedContentInput
	}
	var result *GeminiCachedContentMutation
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row GeminiCachedContent
		if err := lockForUpdate(tx).First(&row, id).Error; err != nil {
			return err
		}
		now, err := getDBTimestampTxStrict(tx)
		if err != nil {
			return err
		}
		if row.MutationToken == "" || row.MutationLeaseUntil >= now || row.PendingChargeID != 0 {
			return nil
		}
		changed := tx.Model(&GeminiCachedContent{}).Where("id = ? AND mutation_token = ? AND mutation_lease_until < ?", id, row.MutationToken, now).Updates(map[string]any{"mutation_token": token, "mutation_lease_until": now + int64(lease/time.Second)})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return nil
		}
		row.MutationToken = token
		result = &GeminiCachedContentMutation{Record: row, Token: token}
		return nil
	})
	return result, err
}

func ListStaleGeminiCachedContentMutations(ctx context.Context, limit int) ([]int64, error) {
	var ids []int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now, err := getDBTimestampTxStrict(tx)
		if err != nil {
			return err
		}
		return tx.Model(&GeminiCachedContent{}).Where("mutation_token <> ? AND mutation_lease_until < ? AND pending_charge_id = 0", "", now).Order("mutation_lease_until").Limit(min(max(limit, 1), 100)).Pluck("id", &ids).Error
	})
	return ids, err
}

func ForgetGeminiCachedContent(ctx context.Context, id int64, mutationToken string) error {
	query := DB.WithContext(ctx).Where("id = ? AND pending_charge_id = 0", id)
	if mutationToken != "" {
		query = query.Where("mutation_token = ?", mutationToken)
	} else {
		query = query.Where("mutation_token = ?", "")
	}
	result := query.Delete(&GeminiCachedContent{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrGeminiCachedContentConflict
	}
	return nil
}

func ListPendingGeminiCachedContentCharges(ctx context.Context, limit int) ([]GeminiCachedContentCharge, error) {
	var rows []GeminiCachedContentCharge
	err := DB.WithContext(ctx).Where("status = ?", "pending").Order("id").Limit(min(max(limit, 1), 100)).Find(&rows).Error
	return rows, err
}

func GetGeminiCachedContentCharge(ctx context.Context, id int64) (*GeminiCachedContentCharge, error) {
	var row GeminiCachedContentCharge
	err := DB.WithContext(ctx).First(&row, id).Error
	return &row, err
}

func CompleteGeminiCachedContentCharge(ctx context.Context, chargeID int64, requestID string) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var charge GeminiCachedContentCharge
		if err := lockForUpdate(tx).First(&charge, chargeID).Error; err != nil {
			return err
		}
		if charge.RequestID != requestID {
			return ErrGeminiCachedContentConflict
		}
		if charge.Status == "settled" {
			return nil
		}
		if charge.ResourceID == 0 {
			if err := tx.Model(&charge).Update("status", "settled").Error; err != nil {
				return err
			}
			if err := tx.Model(&GeminiCachedContentReconciliation{}).Where("charge_id = ?", charge.ID).Update("status", "completed").Error; err != nil {
				return err
			}
			return tx.Model(&GeminiCachedContentSubmission{}).Where("charge_id = ? AND reconciliation_id > 0", charge.ID).Update("resolution_state", "released").Error
		}
		var row GeminiCachedContent
		if err := lockForUpdate(tx).First(&row, charge.ResourceID).Error; err != nil {
			return err
		}
		if row.PendingChargeID != charge.ID || row.Owner() != (GeminiCacheOwner{UserID: charge.UserID, TokenID: charge.TokenID, SubsiteID: charge.SubsiteID, Group: charge.GroupName}) || row.PendingExpireTime == nil {
			return ErrGeminiCachedContentConflict
		}
		if err := tx.Model(&row).Updates(map[string]any{"ready": true, "pending_charge_id": 0, "pending_expire_time": nil, "expire_time": *row.PendingExpireTime, "version": row.Version + 1}).Error; err != nil {
			return err
		}
		return tx.Model(&charge).Update("status", "settled").Error
	})
}
