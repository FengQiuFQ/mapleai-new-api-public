package model

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

type TeamInvitation struct {
	ID          int    `json:"id"`
	TeamID      int    `json:"team_id" gorm:"index"`
	InviterID   int    `json:"inviter_id"`
	InviteeID   int    `json:"invitee_id" gorm:"index"`
	Role        string `json:"role" gorm:"type:varchar(16)"`
	TokenHash   string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	Token       string `json:"token,omitempty" gorm:"-"`
	MaxUses     int    `json:"max_uses"`
	UsedCount   int    `json:"used_count"`
	Status      string `json:"status" gorm:"type:varchar(20);index"`
	ExpiresTime int64  `json:"expires_time" gorm:"bigint"`
	CreatedTime int64  `json:"created_time" gorm:"bigint"`
}

type TeamInviteInput struct {
	InviteeID int    `json:"invitee_id"`
	Role      string `json:"role"`
	MaxUses   int    `json:"max_uses"`
	TTLHours  int    `json:"ttl_hours"`
}

func teamInvitationHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func CreateTeamInvitation(teamID, actorID int, input TeamInviteInput) (*TeamInvitation, error) {
	if input.Role == "" {
		input.Role = TeamRoleMember
	}
	if input.MaxUses == 0 {
		input.MaxUses = 1
	}
	if input.TTLHours == 0 {
		input.TTLHours = 168
	}
	if input.Role != TeamRoleAdmin && input.Role != TeamRoleMember || input.MaxUses < 1 || input.MaxUses > 1000 || input.TTLHours < 1 || input.TTLHours > 720 || input.InviteeID < 0 || input.InviteeID != 0 && input.MaxUses != 1 {
		return nil, ErrTeamInput
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	raw := hex.EncodeToString(secret)
	invitation := TeamInvitation{TeamID: teamID, InviterID: actorID, InviteeID: input.InviteeID, Role: input.Role, TokenHash: teamInvitationHash(raw), MaxUses: input.MaxUses, Status: "pending", ExpiresTime: common.GetTimestamp() + int64(input.TTLHours)*3600, CreatedTime: common.GetTimestamp()}
	err := DB.Transaction(func(tx *gorm.DB) error {
		team, actor, err := lockedTeamMember(tx, teamID, actorID, true)
		if err != nil {
			return err
		}
		if actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin || actor.Role == TeamRoleAdmin && input.Role == TeamRoleAdmin {
			return ErrTeamForbidden
		}
		if input.InviteeID > 0 {
			var user User
			if err := tx.First(&user, input.InviteeID).Error; err != nil {
				return ErrTeamInput
			}
			if user.Status != common.UserStatusEnabled || user.SubsiteID != team.SubsiteID {
				return ErrTeamInput
			}
		}
		var count int64
		if err := tx.Model(&TeamInvitation{}).Where("team_id = ? AND status = ? AND expires_time > ?", teamID, "pending", common.GetTimestamp()).Count(&count).Error; err != nil {
			return err
		}
		if count >= 50 {
			return ErrTeamInput
		}
		return tx.Create(&invitation).Error
	})
	if err == nil {
		invitation.Token = raw
	}
	return &invitation, err
}

func AcceptTeamInvitation(rawToken string, userID int) (*TeamMember, error) {
	if len(rawToken) != 64 || userID <= 0 {
		return nil, ErrTeamInput
	}
	return acceptTeamInvitation(0, teamInvitationHash(rawToken), userID)
}

func acceptTeamInvitation(invitationID int, tokenHash string, userID int) (*TeamMember, error) {
	// Resolve only the immutable team ID before beginning the transaction. On
	// MySQL an earlier ordinary read would fix a repeatable-read snapshot before
	// the team lock and hide a concurrent accept's updated use count.
	var initial TeamInvitation
	query := DB.Where("token_hash = ?", tokenHash)
	if invitationID > 0 {
		query = DB.Where("id = ? AND invitee_id = ? AND invitee_id > 0", invitationID, userID)
	}
	if err := query.First(&initial).Error; err != nil {
		return nil, ErrTeamForbidden
	}
	var result TeamMember
	err := DB.Transaction(func(tx *gorm.DB) error {
		// Lock order is always team before member/invitation, including accepts.
		var team Team
		if err := lockForUpdate(tx).First(&team, initial.TeamID).Error; err != nil {
			return err
		}
		if team.Status != TeamActive || team.SubsiteID < 0 {
			return ErrTeamForbidden
		}
		var invitation TeamInvitation
		if err := tx.First(&invitation, initial.ID).Error; err != nil {
			return err
		}
		if invitation.Status != "pending" || invitation.ExpiresTime <= common.GetTimestamp() || invitation.UsedCount >= invitation.MaxUses || invitation.InviteeID != 0 && invitation.InviteeID != userID {
			return ErrTeamForbidden
		}
		var inviter TeamMember
		if err := tx.Where("team_id = ? AND user_id = ? AND status = ?", team.ID, invitation.InviterID, TeamMemberActive).First(&inviter).Error; err != nil {
			return ErrTeamForbidden
		}
		if inviter.Role != TeamRoleOwner && inviter.Role != TeamRoleAdmin || inviter.Role != TeamRoleOwner && invitation.Role == TeamRoleAdmin {
			return ErrTeamForbidden
		}
		var user User
		if err := tx.First(&user, userID).Error; err != nil {
			return err
		}
		if user.Status != common.UserStatusEnabled || user.SubsiteID != team.SubsiteID {
			return ErrTeamForbidden
		}
		var count int64
		if err := tx.Model(&TeamMember{}).Where("team_id = ? AND status <> ?", team.ID, TeamMemberRemoved).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(team.MaxMembers) {
			return ErrTeamInput
		}
		findErr := tx.Where("team_id = ? AND user_id = ?", team.ID, userID).First(&result).Error
		if findErr == nil && result.Status != TeamMemberRemoved {
			return ErrTeamConflict
		}
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		// Preserve earlier use and holds on rejoin; old keys stay revoked.
		result.TeamID, result.UserID, result.Role, result.Status, result.JoinedTime = team.ID, userID, invitation.Role, TeamMemberActive, common.GetTimestamp()
		if err := tx.Save(&result).Error; err != nil {
			return err
		}
		invitation.UsedCount++
		if invitation.UsedCount >= invitation.MaxUses {
			invitation.Status = "accepted"
		}
		return tx.Save(&invitation).Error
	})
	return &result, err
}

func ListTeamInvitations(teamID, actorID int) ([]TeamInvitation, error) {
	var invitations []TeamInvitation
	err := DB.Transaction(func(tx *gorm.DB) error {
		_, member, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
			return ErrTeamForbidden
		}
		return tx.Where("team_id = ?", teamID).Order("id DESC").Limit(100).Find(&invitations).Error
	})
	return invitations, err
}

func RevokeTeamInvitation(teamID, actorID, invitationID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		_, member, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if member.Role != TeamRoleOwner && member.Role != TeamRoleAdmin {
			return ErrTeamForbidden
		}
		return tx.Model(&TeamInvitation{}).Where("id = ? AND team_id = ? AND status = ?", invitationID, teamID, "pending").Update("status", "revoked").Error
	})
}

func ListPersonalTeamInvitations(userID int) ([]TeamInvitation, error) {
	var user User
	if err := DB.Select("id", "subsite_id", "status").First(&user, userID).Error; err != nil || user.Status != common.UserStatusEnabled {
		return nil, ErrTeamForbidden
	}
	var invitations []TeamInvitation
	teams := DB.Model(&Team{}).Select("id").Where("subsite_id = ?", user.SubsiteID)
	err := DB.Where("invitee_id = ? AND status = ? AND expires_time > ? AND team_id IN (?)", userID, "pending", common.GetTimestamp(), teams).Order("id DESC").Limit(100).Find(&invitations).Error
	return invitations, err
}

func AcceptTeamInvitationID(invitationID, userID int) (*TeamMember, error) {
	if invitationID <= 0 || userID <= 0 {
		return nil, ErrTeamInput
	}
	return acceptTeamInvitation(invitationID, "", userID)
}

func DeclineTeamInvitation(invitationID, userID int) error {
	if invitationID <= 0 || userID <= 0 {
		return ErrTeamForbidden
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var invitation TeamInvitation
		if err := tx.Where("id = ? AND invitee_id = ?", invitationID, userID).First(&invitation).Error; err != nil {
			return ErrTeamForbidden
		}
		var team Team
		if err := lockForUpdate(tx).First(&team, invitation.TeamID).Error; err != nil {
			return err
		}
		return tx.Model(&TeamInvitation{}).Where("id = ? AND invitee_id = ? AND status = ?", invitationID, userID, "pending").Update("status", "declined").Error
	})
}

func revokeTeamMemberTx(tx *gorm.DB, teamID, userID int) error {
	if err := tx.Model(&TeamToken{}).Where("team_id = ? AND user_id = ?", teamID, userID).Update("revoked", true).Error; err != nil {
		return err
	}
	return tx.Model(&TeamInvitation{}).Where("team_id = ? AND inviter_id = ? AND status = ?", teamID, userID, "pending").Update("status", "revoked").Error
}
