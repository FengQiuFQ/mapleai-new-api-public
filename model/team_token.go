package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// TeamToken binds an ordinary gateway Token to its immutable funding scope.
// Revoked bindings are retained: a revoked team key must never fall back to a
// personal-wallet key just because its binding was removed.
type TeamToken struct {
	ID      int  `json:"id"`
	TokenID int  `json:"token_id" gorm:"uniqueIndex;not null"`
	TeamID  int  `json:"team_id" gorm:"index;not null"`
	UserID  int  `json:"user_id" gorm:"index;not null"`
	Revoked bool `json:"revoked"`
}

// GetTeamTokenBinding includes revoked bindings so ordinary token endpoints
// cannot turn a team credential back into a personal credential.
func GetTeamTokenBinding(tokenID int) (*TeamToken, error) {
	var binding TeamToken
	err := DB.Where("token_id = ?", tokenID).First(&binding).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &binding, err
}

func authorizeTeamTokenManagementTx(tx *gorm.DB, binding *TeamToken, actorID int, write bool) error {
	team, member, err := lockedTeamMember(tx, binding.TeamID, actorID, write)
	if err != nil {
		return err
	}
	if err := lockForUpdate(tx).First(binding, binding.ID).Error; err != nil {
		return err
	}
	if binding.Revoked || member.Role == TeamRoleMember && (binding.UserID != actorID || write && !team.AllowMemberKeys) {
		return ErrTeamForbidden
	}
	return nil
}

// AuthorizeTeamTokenManagement shares the team endpoints' current membership
// rules. A nil binding leaves the caller's ordinary personal-token path intact.
// Grant changes require write=true and an exact team.key proof at the endpoint.
func AuthorizeTeamTokenManagement(tokenID, actorID int, write bool) (*TeamToken, error) {
	binding, err := GetTeamTokenBinding(tokenID)
	if err != nil || binding == nil {
		return binding, err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		return authorizeTeamTokenManagementTx(tx, binding, actorID, write)
	})
	return binding, err
}

func CreateTeamToken(teamID, actorID int, input *Token) (*Token, error) {
	if input == nil || strings.TrimSpace(input.Name) == "" || len(input.Name) > 50 || !teamQuotaValid(input.RemainQuota) || len(input.Key) < 16 || input.ExpiredTime < -1 {
		return nil, ErrTeamInput
	}
	if err := NormalizeTokenAdmissionPolicy(&input.Admission); err != nil {
		return nil, err
	}
	status := input.Status
	if status == 0 {
		status = common.TokenStatusEnabled
	}
	if status != common.TokenStatusEnabled && status != common.TokenStatusDisabled {
		return nil, ErrTeamInput
	}
	var token Token
	err := DB.Transaction(func(tx *gorm.DB) error {
		team, member, err := lockedTeamMember(tx, teamID, actorID, true)
		if err != nil {
			return err
		}
		if member.Role == TeamRoleMember && !team.AllowMemberKeys {
			return ErrTeamForbidden
		}
		var count int64
		if err := tx.Model(&TeamToken{}).Where("team_id = ? AND revoked = ?", teamID, false).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(team.MaxKeys) {
			return ErrTeamInput
		}
		token = Token{UserId: actorID, TeamID: teamID, SubsiteID: team.SubsiteID, Name: strings.TrimSpace(input.Name), Key: input.Key, Status: status, CreatedTime: common.GetTimestamp(), AccessedTime: common.GetTimestamp(), ExpiredTime: input.ExpiredTime, RemainQuota: input.RemainQuota, UnlimitedQuota: input.UnlimitedQuota, ModelLimitsEnabled: input.ModelLimitsEnabled, ModelLimits: input.ModelLimits, AllowIps: input.AllowIps, Group: input.Group, AutoGroups: input.AutoGroups, CrossGroupRetry: input.CrossGroupRetry}
		token.Admission = input.Admission
		if err := PrepareTokenCredential(&token, input.Key); err != nil {
			return err
		}
		if err := tx.Create(&token).Error; err != nil {
			return err
		}
		return tx.Create(&TeamToken{TokenID: token.Id, TeamID: teamID, UserID: actorID}).Error
	})
	return &token, err
}

// AuthorizeTeamToken must be called for every gateway admission after the
// ordinary token checks. A nil result identifies an ordinary personal token.
func AuthorizeTeamToken(tokenID int) (*TeamToken, error) {
	if tokenID <= 0 {
		return nil, ErrTeamForbidden
	}
	var binding TeamToken
	personal := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		bindingErr := tx.Where("token_id = ?", tokenID).First(&binding).Error
		if bindingErr != nil && !errors.Is(bindingErr, gorm.ErrRecordNotFound) {
			return bindingErr
		}
		if errors.Is(bindingErr, gorm.ErrRecordNotFound) {
			var token Token
			if err := tx.Select("id", "team_id").First(&token, tokenID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrTeamForbidden
				}
				return err
			}
			if token.TeamID != 0 {
				return ErrTeamForbidden
			}
			personal = true
			return nil
		}
		team, _, err := lockedTeamMember(tx, binding.TeamID, binding.UserID, true)
		if err != nil {
			return err
		}
		if err := lockForUpdate(tx).First(&binding, binding.ID).Error; err != nil {
			return err
		}
		var token Token
		if err := lockForUpdate(tx).First(&token, tokenID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTeamForbidden
			}
			return err
		}
		if binding.Revoked || binding.TokenID != token.Id || binding.TeamID != team.ID ||
			token.TeamID <= 0 || token.TeamID != binding.TeamID || token.UserId != binding.UserID ||
			token.SubsiteID != team.SubsiteID {
			return ErrTeamForbidden
		}
		return nil
	})
	if personal && err == nil {
		return nil, nil
	}
	return &binding, err
}

func ListTeamTokens(teamID, actorID int) ([]Token, error) {
	tokens := make([]Token, 0)
	err := DB.Transaction(func(tx *gorm.DB) error {
		_, member, err := lockedTeamMember(tx, teamID, actorID, false)
		if err != nil {
			return err
		}
		query := tx.Where("team_id = ? AND revoked = ?", teamID, false)
		if member.Role == TeamRoleMember {
			query = query.Where("user_id = ?", actorID)
		}
		var bindings []TeamToken
		if err := query.Find(&bindings).Error; err != nil {
			return err
		}
		ids := make([]int, 0, len(bindings))
		for _, binding := range bindings {
			ids = append(ids, binding.TokenID)
		}
		if len(ids) == 0 {
			return nil
		}
		if err := tx.Where("id IN ?", ids).Order("id DESC").Find(&tokens).Error; err != nil {
			return err
		}
		for i := range tokens {
			tokens[i].Key = tokens[i].GetMaskedKey()
		}
		return nil
	})
	return tokens, err
}

func UpdateTeamToken(teamID, actorID, tokenID int, input *Token) error {
	if input == nil || strings.TrimSpace(input.Name) == "" || len(input.Name) > 50 || !teamQuotaValid(input.RemainQuota) || input.ExpiredTime < -1 {
		return ErrTeamInput
	}
	if err := NormalizeTokenAdmissionPolicy(&input.Admission); err != nil {
		return err
	}
	var token Token
	err := DB.Transaction(func(tx *gorm.DB) error {
		var binding TeamToken
		if err := tx.Where("team_id = ? AND token_id = ? AND revoked = ?", teamID, tokenID, false).First(&binding).Error; err != nil {
			return ErrTeamForbidden
		}
		if err := authorizeTeamTokenManagementTx(tx, &binding, actorID, true); err != nil {
			return err
		}
		if err := tx.First(&token, tokenID).Error; err != nil {
			return err
		}
		if input.Status != common.TokenStatusEnabled && input.Status != common.TokenStatusDisabled {
			return ErrTeamInput
		}
		updates := map[string]any{"name": strings.TrimSpace(input.Name), "status": input.Status, "expired_time": input.ExpiredTime, "remain_quota": input.RemainQuota, "unlimited_quota": input.UnlimitedQuota, "model_limits_enabled": input.ModelLimitsEnabled, "model_limits": input.ModelLimits, "allow_ips": input.AllowIps, "group": input.Group, "auto_groups": input.AutoGroups, "cross_group_retry": input.CrossGroupRetry}
		for field, value := range map[string]any{"concurrency_limit": input.Admission.ConcurrencyLimit, "queue_max_waiting": input.Admission.QueueMaxWaiting, "queue_timeout_seconds": input.Admission.QueueTimeoutSeconds, "requests_per_minute": input.Admission.RequestsPerMinute, "quota_5h": input.Admission.Quota5h, "quota_1d": input.Admission.Quota1d, "quota_7d": input.Admission.Quota7d, "ip_blacklist": input.Admission.IPBlacklist, "auto_block_datacenter_ips": input.Admission.AutoBlockDatacenterIPs} {
			updates["admission_"+field] = value
		}
		return tx.Model(&token).Updates(updates).Error
	})
	if err == nil && common.RedisEnabled {
		return invalidateTokenCacheForMutation(token.Key)
	}
	return err
}

func RevokeTeamToken(teamID, actorID, tokenID int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var binding TeamToken
		if err := tx.Where("team_id = ? AND token_id = ?", teamID, tokenID).First(&binding).Error; err != nil {
			return ErrTeamForbidden
		}
		if err := authorizeTeamTokenManagementTx(tx, &binding, actorID, false); err != nil {
			return err
		}
		return tx.Model(&binding).Update("revoked", true).Error
	})
}
