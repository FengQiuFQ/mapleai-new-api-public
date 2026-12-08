package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TeamRequestFee struct {
	ID        int    `json:"id"`
	TeamID    int    `json:"team_id" gorm:"uniqueIndex:idx_team_request_fee"`
	RequestID string `json:"request_id" gorm:"type:varchar(128);uniqueIndex:idx_team_request_fee"`
	UserID    int    `json:"user_id"`
	TokenID   int    `json:"token_id"`
	Quota     int    `json:"quota" gorm:"type:bigint"`
	CreatedAt int64  `json:"created_at" gorm:"bigint"`
}

// ChargeTeamRequestFee adds one server-configured fee to an already admitted
// request. Its receipt owns token and wallet changes in one transaction,
// including after the original request hold was refunded.
func ChargeTeamRequestFee(teamID, userID, tokenID int, requestID string, quota int) (applied bool, err error) {
	if teamID <= 0 || userID <= 0 || tokenID <= 0 || requestID == "" || quota <= 0 || !teamQuotaValid(quota) {
		return false, ErrTeamInput
	}
	var tokenKey string
	err = DB.Transaction(func(tx *gorm.DB) error {
		var team Team
		if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
			return err
		}
		var admission TeamReservation
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ? AND user_id = ? AND token_id = ?", teamID, requestID, userID, tokenID).First(&admission).Error; err != nil {
			return err
		}
		var prior TeamRequestFee
		if err := lockForUpdate(tx).Where("team_id = ? AND request_id = ?", teamID, requestID).First(&prior).Error; err == nil {
			if prior.UserID != userID || prior.TokenID != tokenID || prior.Quota != quota {
				return ErrTeamConflict
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var member TeamMember
		if err := lockForUpdate(tx).Where("team_id = ? AND user_id = ?", teamID, userID).First(&member).Error; err != nil {
			return err
		}
		if team.Quota < -common.MaxWalletQuota+quota || team.UsedQuota > common.MaxWalletQuota-quota || admission.MemberGeneration == member.QuotaGeneration && member.UsedQuota > common.MaxWalletQuota-quota {
			return ErrTeamQuota
		}
		if err := tx.Model(&team).Updates(map[string]any{"quota": team.Quota - quota, "used_quota": team.UsedQuota + quota}).Error; err != nil {
			return err
		}
		if admission.MemberGeneration == member.QuotaGeneration {
			if err := tx.Model(&member).Update("used_quota", member.UsedQuota+quota).Error; err != nil {
				return err
			}
		}
		var token Token
		if err := lockForUpdate(tx.Unscoped()).Where("id = ? AND user_id = ?", tokenID, userID).First(&token).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if token.Id > 0 {
			if err := tx.Unscoped().Model(&token).Updates(map[string]any{"remain_quota": gorm.Expr("remain_quota - ?", quota), "used_quota": gorm.Expr("used_quota + ?", quota), "accessed_time": common.GetTimestamp()}).Error; err != nil {
				return err
			}
			tokenKey = token.Key
		}
		if err := RecordTokenAdmissionCharge(tx, tokenID, int64(quota), fmt.Sprintf("team:%d:%s:fee", teamID, requestID)); err != nil {
			return err
		}
		if err := tx.Create(&TeamRequestFee{TeamID: teamID, RequestID: requestID, UserID: userID, TokenID: tokenID, Quota: quota, CreatedAt: common.GetTimestamp()}).Error; err != nil {
			return err
		}
		applied = true
		return nil
	})
	if err == nil && applied && tokenKey != "" && common.RedisEnabled {
		if cacheErr := invalidateTokenCacheForMutation(tokenKey); cacheErr != nil {
			common.SysError(common.LogText("failed to invalidate token after team request fee: %s", cacheErr))
		}
	}
	return applied && err == nil, err
}
