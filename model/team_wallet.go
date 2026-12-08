package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TeamWalletEntry struct {
	ID             int    `json:"id"`
	TeamID         int    `json:"team_id" gorm:"uniqueIndex:idx_team_wallet_ref;index"`
	RefID          string `json:"ref_id" gorm:"type:varchar(128);uniqueIndex:idx_team_wallet_ref"`
	ActorID        int    `json:"actor_id"`
	Action         string `json:"action" gorm:"type:varchar(20)"`
	Amount         int    `json:"amount" gorm:"type:bigint"`
	TeamQuotaAfter int    `json:"team_quota_after" gorm:"type:bigint"`
	UserQuotaAfter *int   `json:"user_quota_after,omitempty" gorm:"type:bigint"`
	Note           string `json:"note" gorm:"type:varchar(500)"`
	CreatedTime    int64  `json:"created_time" gorm:"bigint"`
}

type TeamTransferResult struct {
	Entry  TeamWalletEntry `json:"entry"`
	Replay bool            `json:"idempotent_replay"`
}

func TransferTeamWallet(teamID, actorID, amount int, action, refID, note string) (*TeamTransferResult, error) {
	if amount <= 0 || !teamQuotaValid(amount) || strings.TrimSpace(refID) == "" || len(refID) > 128 || len(note) > 500 || action != "deposit" && action != "withdraw" {
		return nil, ErrTeamInput
	}
	result := TeamTransferResult{}
	userDelta := -amount
	if action == "withdraw" {
		userDelta = amount
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		team, actor, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if action == "withdraw" && actor.Role != TeamRoleOwner || action == "deposit" && actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin {
			return ErrTeamForbidden
		}
		findErr := tx.Where("team_id = ? AND ref_id = ?", teamID, refID).First(&result.Entry).Error
		if findErr == nil {
			if result.Entry.ActorID != actorID || result.Entry.Action != action || result.Entry.Amount != amount || result.Entry.Note != note {
				return ErrTeamConflict
			}
			result.Replay = true
			return nil
		}
		if !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		if action == "withdraw" {
			var pending int64
			if err := tx.Model(&TeamReservation{}).Where("team_id = ? AND status = ?", teamID, "reserved").Count(&pending).Error; err != nil {
				return err
			}
			if pending > 0 {
				return ErrTeamBusy
			}
		}
		teamDelta := -userDelta
		if team.Quota < -common.MaxWalletQuota || team.Quota > common.MaxWalletQuota || teamDelta < 0 && team.Quota < -teamDelta || teamDelta > 0 && team.Quota > common.MaxWalletQuota-team.ReservedQuota-teamDelta {
			return ErrTeamQuota
		}
		_, after, err := ApplyUserWalletDeltaTx(tx, actorID, userDelta)
		if err != nil {
			return err
		}
		team.Quota += teamDelta
		if err := tx.Model(team).Update("quota", team.Quota).Error; err != nil {
			return err
		}
		result.Entry = TeamWalletEntry{TeamID: teamID, RefID: refID, ActorID: actorID, Action: action, Amount: amount, TeamQuotaAfter: team.Quota, UserQuotaAfter: &after, Note: note, CreatedTime: common.GetTimestamp()}
		return tx.Create(&result.Entry).Error
	})
	if err == nil && !result.Replay {
		SyncCommittedUserWalletDelta(actorID, userDelta, "team:"+refID)
	}
	return &result, err
}

func ListTeamWalletEntries(teamID, actorID, offset, limit int, refIDs ...string) ([]TeamWalletEntry, error) {
	refID := ""
	if len(refIDs) > 0 {
		refID = strings.TrimSpace(refIDs[0])
		if len(refID) > 128 {
			return nil, ErrTeamInput
		}
	}
	entries := make([]TeamWalletEntry, 0)
	err := DB.Transaction(func(tx *gorm.DB) error {
		_, actor, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin {
			return ErrTeamForbidden
		}
		query := tx.Where("team_id = ?", teamID)
		if refID != "" {
			query = query.Where("ref_id = ?", refID)
		}
		if err := query.Order("id DESC").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&entries).Error; err != nil {
			return err
		}
		for i := range entries {
			if entries[i].ActorID != actorID {
				entries[i].UserQuotaAfter = nil
			}
		}
		return nil
	})
	return entries, err
}
