package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Pointer presence is the update contract: zero/false are real writes; omitted
// fields are never copied from a stale browser snapshot.
type TokenFieldPatch struct {
	Group          *string `json:"group"`
	Status         *int    `json:"status"`
	RemainQuota    *int    `json:"remain_quota"`
	UnlimitedQuota *bool   `json:"unlimited_quota"`
	ExpiredTime    *int64  `json:"expired_time"`
	AllowIPs       *string `json:"allow_ips"`
	Quota5h        *int64  `json:"quota_5h"`
	Quota1d        *int64  `json:"quota_1d"`
	Quota7d        *int64  `json:"quota_7d"`
}

var ErrTokenPatch = errors.New("invalid API key field patch")

func PatchPersonalToken(ctx context.Context, id, userID, subsiteID int, patch TokenFieldPatch) (*Token, error) {
	if id <= 0 || userID <= 0 || subsiteID < 0 {
		return nil, ErrTokenPatch
	}
	var updated Token
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ? AND subsite_id = ?", id, userID, subsiteID).First(&updated).Error; err != nil {
			return err
		}
		var bindings int64
		if err := tx.Model(&TeamToken{}).Where("token_id = ?", id).Count(&bindings).Error; err != nil {
			return err
		}
		if updated.TeamID != 0 || bindings != 0 {
			return ErrTeamForbidden
		}
		fields := map[string]any{}
		if patch.Group != nil {
			updated.Group = *patch.Group
			fields["group"] = updated.Group
			if updated.Group != "auto" {
				updated.AutoGroups, updated.CrossGroupRetry = "", false
				fields["auto_groups"], fields["cross_group_retry"] = "", false
			}
		}
		if patch.Status != nil {
			if *patch.Status != common.TokenStatusEnabled && *patch.Status != common.TokenStatusDisabled {
				return ErrTokenPatch
			}
			updated.Status = *patch.Status
			fields["status"] = updated.Status
		}
		if patch.RemainQuota != nil {
			if *patch.RemainQuota < 0 || *patch.RemainQuota > common.MaxWalletQuota {
				return ErrTokenPatch
			}
			updated.RemainQuota = *patch.RemainQuota
			fields["remain_quota"] = updated.RemainQuota
		}
		if patch.UnlimitedQuota != nil {
			updated.UnlimitedQuota = *patch.UnlimitedQuota
			fields["unlimited_quota"] = updated.UnlimitedQuota
		}
		if patch.ExpiredTime != nil {
			if *patch.ExpiredTime < -1 {
				return ErrTokenPatch
			}
			updated.ExpiredTime = *patch.ExpiredTime
			fields["expired_time"] = updated.ExpiredTime
		}
		if patch.AllowIPs != nil {
			if len(*patch.AllowIPs) > 65536 {
				return ErrTokenPatch
			}
			updated.AllowIps = patch.AllowIPs
			fields["allow_ips"] = *patch.AllowIPs
		}
		for _, field := range []struct {
			value *int64
			name  string
		}{
			{patch.Quota5h, "admission_quota5h"}, {patch.Quota1d, "admission_quota1d"}, {patch.Quota7d, "admission_quota7d"},
		} {
			if field.value != nil {
				if *field.value < 0 || *field.value > int64(common.MaxWalletQuota) {
					return ErrTokenPatch
				}
				fields[field.name] = *field.value
			}
		}
		if len(fields) == 0 {
			return ErrTokenPatch
		}
		if patch.Status != nil && *patch.Status == common.TokenStatusEnabled &&
			(updated.ExpiredTime != -1 && updated.ExpiredTime <= common.GetTimestamp() || !updated.UnlimitedQuota && updated.RemainQuota <= 0) {
			return ErrTokenPatch
		}
		if err := invalidateTokenCacheForMutation(updated.Key); err != nil {
			return err
		}
		if err := tx.Model(&updated).Updates(fields).Error; err != nil {
			return err
		}
		return tx.First(&updated, id).Error
	})
	if err != nil {
		return nil, err
	}
	// Fence readers which began before the transaction, in addition to the
	// existing pre-mutation cache fence.
	if err := invalidateTokenCacheForMutation(updated.Key); err != nil {
		common.SysError(common.LogText("failed to invalidate patched API key cache: %s", err.Error()))
	}
	return &updated, nil
}

type TokenUsage24h struct {
	TokenID int   `json:"token_id"`
	Quota   int64 `json:"quota"`
}

// Exact event timestamps from stored consumption logs, not hourly buckets or
// settlement receipts. Delayed log delivery remains delayed observation.
func GetPersonalTokenUsage24h(ctx context.Context, userID, siteID int, asOf int64) ([]TokenUsage24h, error) {
	var ids []int
	tokens := DB.WithContext(ctx).Model(&Token{}).Where("user_id = ? AND subsite_id = ? AND team_id = 0", userID, siteID)
	bindings := DB.WithContext(ctx).Model(&TeamToken{}).Select("token_id")
	if err := tokens.Where("id NOT IN (?)", bindings).Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	rows := []TokenUsage24h{}
	if len(ids) == 0 {
		return rows, nil
	}
	err := LOG_DB.WithContext(ctx).Model(&Log{}).Select("token_id, SUM(quota) AS quota").
		Where("user_id = ? AND subsite_id = ? AND type = ? AND token_id IN ?", userID, siteID, LogTypeConsume, ids).
		Where("created_at > ? AND created_at <= ?", asOf-86400, asOf).Group("token_id").Scan(&rows).Error
	return rows, err
}
