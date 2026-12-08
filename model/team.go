package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	TeamRoleOwner       = "owner"
	TeamRoleAdmin       = "admin"
	TeamRoleMember      = "member"
	TeamActive          = "active"
	TeamDisabled        = "disabled"
	TeamDissolved       = "dissolved"
	TeamMemberActive    = "active"
	TeamMemberSuspended = "suspended"
	TeamMemberRemoved   = "removed"
)

var (
	ErrTeamForbidden = errors.New("Insufficient team permissions")
	ErrTeamInput     = errors.New("Invalid team parameters")
	ErrTeamQuota     = errors.New("Team balance or quota is insufficient")
	ErrTeamConflict  = errors.New("Team operation conflicts with an earlier request")
	ErrTeamBusy      = errors.New("Team has pending requests")
	ErrTeamFunded    = errors.New("Withdraw the team balance before dissolving the team")
)

// All amounts use the same integer quota unit as User and Token. Quota is
// spendable; ReservedQuota is held by durable TeamReservation records.
type Team struct {
	ID              int    `json:"id"`
	SubsiteID       int    `json:"subsite_id" gorm:"not null;default:0;index"`
	Name            string `json:"name" gorm:"type:varchar(100);not null"`
	Description     string `json:"description" gorm:"type:text"`
	OwnerID         int    `json:"owner_id" gorm:"index;not null"`
	Status          string `json:"status" gorm:"type:varchar(20);not null"`
	Quota           int    `json:"quota" gorm:"type:bigint;not null"`
	ReservedQuota   int    `json:"reserved_quota" gorm:"type:bigint;not null"`
	UsedQuota       int    `json:"used_quota" gorm:"type:bigint;not null"`
	MaxMembers      int    `json:"max_members"`
	MaxKeys         int    `json:"max_keys"`
	AllowMemberKeys bool   `json:"allow_member_keys"`
	DailyLimit      int    `json:"daily_limit" gorm:"type:bigint"`
	MonthlyLimit    int    `json:"monthly_limit" gorm:"type:bigint"`
	CreatedTime     int64  `json:"created_time" gorm:"bigint"`
	UpdatedTime     int64  `json:"updated_time" gorm:"bigint"`
}

type TeamMember struct {
	ID              int    `json:"id"`
	TeamID          int    `json:"team_id" gorm:"uniqueIndex:idx_team_member_pair;index;not null"`
	UserID          int    `json:"user_id" gorm:"uniqueIndex:idx_team_member_pair;index;not null"`
	Role            string `json:"role" gorm:"type:varchar(16);not null"`
	Status          string `json:"status" gorm:"type:varchar(20);not null"`
	QuotaLimit      int    `json:"quota_limit" gorm:"type:bigint"`
	UsedQuota       int    `json:"used_quota" gorm:"type:bigint"`
	ReservedQuota   int    `json:"reserved_quota" gorm:"type:bigint"`
	QuotaGeneration int64  `json:"quota_generation" gorm:"bigint"`
	JoinedTime      int64  `json:"joined_time" gorm:"bigint"`
}

type TeamCreate struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	MaxMembers      int    `json:"max_members"`
	MaxKeys         int    `json:"max_keys"`
	AllowMemberKeys bool   `json:"allow_member_keys"`
}

type TeamUpdate struct {
	Name            *string `json:"name"`
	Description     *string `json:"description"`
	MaxMembers      *int    `json:"max_members"`
	MaxKeys         *int    `json:"max_keys"`
	AllowMemberKeys *bool   `json:"allow_member_keys"`
	DailyLimit      *int    `json:"daily_limit"`
	MonthlyLimit    *int    `json:"monthly_limit"`
	Status          *string `json:"status"`
}

type TeamMemberUpdate struct {
	Role       *string `json:"role"`
	Status     *string `json:"status"`
	QuotaLimit *int    `json:"quota_limit"`
}

func MigrateTeams(db *gorm.DB) error {
	if db.Migrator().HasTable(&Team{}) && !db.Migrator().HasColumn(&Team{}, "SubsiteID") {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(&Team{}); err != nil {
			return err
		}
		legacyColumn := &struct {
			SubsiteID int `gorm:"not null;default:-1"`
		}{}
		if err := db.Table(statement.Schema.Table).Migrator().AddColumn(legacyColumn, "SubsiteID"); err != nil {
			return err
		}
	}
	if err := db.AutoMigrate(&Team{}, &TeamMember{}, &TeamInvitation{}, &TeamToken{}, &TeamWalletEntry{}, &TeamReservation{}, &TeamRequestFee{}, &TeamRequestBilling{}); err != nil {
		return err
	}
	// Existing rows retain the negative migration marker after AutoMigrate sets
	// the new-row default to zero. A failed backfill is retried on next startup.
	return db.Transaction(func(tx *gorm.DB) error {
		var teams []Team
		if err := lockForUpdate(tx).Where("subsite_id < 0").Find(&teams).Error; err != nil {
			return err
		}
		for _, team := range teams {
			var owner User
			if err := tx.Unscoped().Select("id", "subsite_id").First(&owner, team.OwnerID).Error; err != nil {
				return err
			}
			if owner.SubsiteID < 0 {
				return ErrTeamInput
			}
			var members []TeamMember
			if err := tx.Where("team_id = ?", team.ID).Find(&members).Error; err != nil {
				return err
			}
			for _, member := range members {
				var user User
				if err := tx.Unscoped().Select("id", "subsite_id").First(&user, member.UserID).Error; err != nil {
					return err
				}
				if user.SubsiteID == owner.SubsiteID {
					continue
				}
				if err := tx.Model(&member).Update("status", TeamMemberRemoved).Error; err != nil {
					return err
				}
				if err := revokeTeamMemberTx(tx, team.ID, member.UserID); err != nil {
					return err
				}
			}
			var invitations []TeamInvitation
			if err := tx.Where("team_id = ? AND invitee_id > 0 AND status = ?", team.ID, "pending").Find(&invitations).Error; err != nil {
				return err
			}
			for _, invitation := range invitations {
				var user User
				if err := tx.Unscoped().Select("id", "subsite_id").First(&user, invitation.InviteeID).Error; err != nil {
					return err
				}
				if user.SubsiteID != owner.SubsiteID {
					if err := tx.Model(&invitation).Update("status", "revoked").Error; err != nil {
						return err
					}
				}
			}
			if err := tx.Model(&team).Update("subsite_id", owner.SubsiteID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func teamQuotaValid(amount int) bool { return amount >= 0 && amount <= common.MaxWalletQuota }

// The team row is the common serialization point for members, credentials,
// wallet mutations, and request admission on every database dialect.
func lockedTeamMember(tx *gorm.DB, teamID, userID int, activeTeam bool) (*Team, *TeamMember, error) {
	var team Team
	if err := lockForUpdate(tx).First(&team, teamID).Error; err != nil {
		return nil, nil, err
	}
	if team.Status == TeamDissolved || activeTeam && team.Status != TeamActive {
		return nil, nil, ErrTeamForbidden
	}
	var user User
	if err := tx.Select("id", "subsite_id", "status").First(&user, userID).Error; err != nil || user.Status != common.UserStatusEnabled || user.SubsiteID != team.SubsiteID || team.SubsiteID < 0 {
		return nil, nil, ErrTeamForbidden
	}
	var member TeamMember
	if err := tx.Where("team_id = ? AND user_id = ?", teamID, userID).First(&member).Error; err != nil {
		return nil, nil, ErrTeamForbidden
	}
	if member.Status != TeamMemberActive {
		return nil, nil, ErrTeamForbidden
	}
	return &team, &member, nil
}

func CreateTeam(ownerID int, input TeamCreate) (*Team, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 100 || len(input.Description) > 2000 || ownerID <= 0 {
		return nil, ErrTeamInput
	}
	if input.MaxMembers == 0 {
		input.MaxMembers = 20
	}
	if input.MaxKeys == 0 {
		input.MaxKeys = 50
	}
	if input.MaxMembers < 1 || input.MaxMembers > 10000 || input.MaxKeys < 1 || input.MaxKeys > 10000 {
		return nil, ErrTeamInput
	}
	team := Team{Name: input.Name, Description: input.Description, OwnerID: ownerID, Status: TeamActive, MaxMembers: input.MaxMembers, MaxKeys: input.MaxKeys, AllowMemberKeys: input.AllowMemberKeys, CreatedTime: common.GetTimestamp(), UpdatedTime: common.GetTimestamp()}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var owner User
		if err := lockForUpdate(tx).First(&owner, ownerID).Error; err != nil {
			return err
		}
		if owner.Status != common.UserStatusEnabled {
			return ErrTeamForbidden
		}
		if owner.SubsiteID < 0 {
			return ErrTeamInput
		}
		team.SubsiteID = owner.SubsiteID
		var count int64
		if err := tx.Model(&Team{}).Where("owner_id = ? AND status <> ?", ownerID, TeamDissolved).Count(&count).Error; err != nil {
			return err
		}
		if count >= 10 {
			return ErrTeamInput
		}
		if err := tx.Create(&team).Error; err != nil {
			return err
		}
		return tx.Create(&TeamMember{TeamID: team.ID, UserID: ownerID, Role: TeamRoleOwner, Status: TeamMemberActive, JoinedTime: common.GetTimestamp()}).Error
	})
	return &team, err
}

func ListUserTeams(userID int) ([]Team, error) {
	var user User
	if err := DB.Select("id", "subsite_id", "status").First(&user, userID).Error; err != nil || user.Status != common.UserStatusEnabled {
		return nil, ErrTeamForbidden
	}
	var members []TeamMember
	if err := DB.Where("user_id = ? AND status = ?", userID, TeamMemberActive).Find(&members).Error; err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(members))
	for _, member := range members {
		ids = append(ids, member.TeamID)
	}
	teams := make([]Team, 0)
	if len(ids) == 0 {
		return teams, nil
	}
	err := DB.Where("id IN ? AND subsite_id = ? AND status <> ?", ids, user.SubsiteID, TeamDissolved).Order("id DESC").Find(&teams).Error
	return teams, err
}

func GetTeam(teamID, userID int) (*Team, error) {
	var result *Team
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		result, _, err = lockedTeamMember(tx, teamID, userID, false)
		return err
	})
	return result, err
}

func UpdateTeam(teamID, actorID int, input TeamUpdate) (*Team, error) {
	var team *Team
	err := DB.Transaction(func(tx *gorm.DB) error {
		var member *TeamMember
		var err error
		team, member, err = lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if member.Role != TeamRoleOwner {
			return ErrTeamForbidden
		}
		if input.Name != nil {
			team.Name = strings.TrimSpace(*input.Name)
		}
		if input.Description != nil {
			team.Description = *input.Description
		}
		if input.MaxMembers != nil {
			team.MaxMembers = *input.MaxMembers
		}
		if input.MaxKeys != nil {
			team.MaxKeys = *input.MaxKeys
		}
		if input.AllowMemberKeys != nil {
			team.AllowMemberKeys = *input.AllowMemberKeys
		}
		if input.DailyLimit != nil {
			team.DailyLimit = *input.DailyLimit
		}
		if input.MonthlyLimit != nil {
			team.MonthlyLimit = *input.MonthlyLimit
		}
		if input.Status != nil {
			team.Status = *input.Status
		}
		if team.Name == "" || len(team.Name) > 100 || len(team.Description) > 2000 || team.MaxMembers < 1 || team.MaxMembers > 10000 || team.MaxKeys < 1 || team.MaxKeys > 10000 || !teamQuotaValid(team.DailyLimit) || !teamQuotaValid(team.MonthlyLimit) || team.Status != TeamActive && team.Status != TeamDisabled {
			return ErrTeamInput
		}
		var members, keys int64
		if err := tx.Model(&TeamMember{}).Where("team_id = ? AND status <> ?", teamID, TeamMemberRemoved).Count(&members).Error; err != nil {
			return err
		}
		if err := tx.Model(&TeamToken{}).Where("team_id = ? AND revoked = ?", teamID, false).Count(&keys).Error; err != nil {
			return err
		}
		if int(members) > team.MaxMembers || int(keys) > team.MaxKeys {
			return ErrTeamInput
		}
		team.UpdatedTime = common.GetTimestamp()
		return tx.Save(team).Error
	})
	return team, err
}

func ListTeamMembers(teamID, actorID int) ([]TeamMember, error) {
	var members []TeamMember
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, _, err := lockedTeamMember(tx, teamID, actorID, false); err != nil {
			return err
		}
		return tx.Where("team_id = ? AND status <> ?", teamID, TeamMemberRemoved).Order("id ASC").Find(&members).Error
	})
	return members, err
}

func UpdateTeamMember(teamID, actorID, targetID int, input TeamMemberUpdate) (*TeamMember, error) {
	var target TeamMember
	err := DB.Transaction(func(tx *gorm.DB) error {
		_, actor, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if actor.Role != TeamRoleOwner && actor.Role != TeamRoleAdmin {
			return ErrTeamForbidden
		}
		if err := tx.Where("team_id = ? AND user_id = ? AND status <> ?", teamID, targetID, TeamMemberRemoved).First(&target).Error; err != nil {
			return err
		}
		if target.Role == TeamRoleOwner || actor.Role == TeamRoleAdmin && (target.Role != TeamRoleMember || input.Role != nil) {
			return ErrTeamForbidden
		}
		if input.Role != nil {
			if *input.Role != TeamRoleMember && *input.Role != TeamRoleAdmin {
				return ErrTeamInput
			}
			target.Role = *input.Role
		}
		if input.Status != nil {
			if *input.Status != TeamMemberActive && *input.Status != TeamMemberSuspended && *input.Status != TeamMemberRemoved {
				return ErrTeamInput
			}
			target.Status = *input.Status
		}
		if input.QuotaLimit != nil {
			if !teamQuotaValid(*input.QuotaLimit) {
				return ErrTeamInput
			}
			target.QuotaLimit = *input.QuotaLimit
		}
		if err := tx.Save(&target).Error; err != nil {
			return err
		}
		if target.Status != TeamMemberActive {
			return revokeTeamMemberTx(tx, teamID, targetID)
		}
		// An inviter demoted from admin may no longer grant that role.
		if target.Role == TeamRoleMember {
			return tx.Model(&TeamInvitation{}).Where("team_id = ? AND inviter_id = ? AND role = ? AND status = ?", teamID, targetID, TeamRoleAdmin, "pending").Update("status", "revoked").Error
		}
		return nil
	})
	return &target, err
}

func ResetTeamMemberQuota(teamID, actorID, targetID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		_, actor, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if actor.Role != TeamRoleOwner {
			return ErrTeamForbidden
		}
		result := tx.Model(&TeamMember{}).Where("team_id = ? AND user_id = ? AND status <> ?", teamID, targetID, TeamMemberRemoved).Updates(map[string]any{"used_quota": 0, "quota_generation": gorm.Expr("quota_generation + 1")})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

func TransferTeamOwnership(teamID, actorID, targetID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		team, member, err := lockedTeamMember(tx, teamID, actorID, true)
		if err != nil {
			return err
		}
		if member.Role != TeamRoleOwner || actorID == targetID {
			return ErrTeamForbidden
		}
		if team.ReservedQuota != 0 {
			return ErrTeamBusy
		}
		var pending int64
		if err := tx.Model(&TeamReservation{}).Where("team_id = ? AND status = ?", teamID, "reserved").Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return ErrTeamBusy
		}
		var target TeamMember
		if err := tx.Where("team_id = ? AND user_id = ? AND status = ?", teamID, targetID, TeamMemberActive).First(&target).Error; err != nil {
			return ErrTeamForbidden
		}
		var targetUser User
		if err := tx.First(&targetUser, targetID).Error; err != nil || targetUser.Status != common.UserStatusEnabled || targetUser.SubsiteID != team.SubsiteID {
			return ErrTeamForbidden
		}
		if err := tx.Model(&TeamMember{}).Where("id = ?", member.ID).Update("role", TeamRoleAdmin).Error; err != nil {
			return err
		}
		if err := tx.Model(&TeamMember{}).Where("id = ?", target.ID).Update("role", TeamRoleOwner).Error; err != nil {
			return err
		}
		return tx.Model(&Team{}).Where("id = ?", teamID).Update("owner_id", targetID).Error
	})
}

func LeaveTeam(teamID, userID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		_, member, err := lockedTeamMember(tx, teamID, userID, false)
		if err != nil {
			return err
		}
		if member.Role == TeamRoleOwner {
			return ErrTeamForbidden
		}
		if err := tx.Model(member).Update("status", TeamMemberRemoved).Error; err != nil {
			return err
		}
		return revokeTeamMemberTx(tx, teamID, userID)
	})
}

func DissolveTeam(teamID, actorID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		team, actor, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		if actor.Role != TeamRoleOwner {
			return ErrTeamForbidden
		}
		var pending int64
		if err := tx.Model(&TeamReservation{}).Where("team_id = ? AND status = ?", teamID, "reserved").Count(&pending).Error; err != nil {
			return err
		}
		if pending != 0 || team.ReservedQuota != 0 {
			return ErrTeamBusy
		}
		if team.Quota != 0 {
			return ErrTeamFunded
		}
		if err := tx.Model(&TeamToken{}).Where("team_id = ?", teamID).Update("revoked", true).Error; err != nil {
			return err
		}
		if err := tx.Model(&TeamInvitation{}).Where("team_id = ? AND status = ?", teamID, "pending").Update("status", "revoked").Error; err != nil {
			return err
		}
		return tx.Model(team).Update("status", TeamDissolved).Error
	})
}
