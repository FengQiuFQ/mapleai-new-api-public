package model

import (
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrAdminTwoFAResetForbidden = errors.New("administrative TOTP reset is forbidden")
	ErrAdminTwoFAResetReason    = errors.New("a reset reason between 1 and 500 characters is required")
)

// NormalizeTwoFAResetReason is shared by the proof context and the operation.
// Keep control characters out of the human-readable security audit and notice.
func NormalizeTwoFAResetReason(reason string) (string, error) {
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > 500 || strings.IndexFunc(reason, unicode.IsControl) >= 0 {
		return "", ErrAdminTwoFAResetReason
	}
	return reason, nil
}

type AdminTwoFAResetResult struct {
	TargetUser            *User    `json:"-"`
	SessionsRevoked       int64    `json:"sessions_revoked"`
	AuthorizationsRevoked int64    `json:"authorizations_revoked"`
	IncompleteSteps       []string `json:"incomplete_steps"`
}

// AdminResetTwoFA removes only TOTP. The role/tenant check, factor removal,
// session revocation, flow invalidation and auth-version change commit together.
// A post-commit cache failure is reported separately and must not replay reset.
func AdminResetTwoFA(authorization *AuthFlowAuthorization, targetUserID int, reason string) (*AdminTwoFAResetResult, error) {
	if _, err := NormalizeTwoFAResetReason(reason); err != nil {
		return nil, err
	}
	if authorization == nil || authorization.Scope != "admin.user.2fa.disable" || authorization.ProofID <= 0 || authorization.ContextHash == "" || targetUserID <= 0 || targetUserID == authorization.UserID {
		return nil, ErrAdminTwoFAResetForbidden
	}
	if _, machineIdentity := ParseAccessTokenSessionID(authorization.SessionID); machineIdentity {
		return nil, ErrAdminTwoFAResetForbidden
	}
	result := &AdminTwoFAResetResult{IncompleteSteps: []string{}}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, authorization.AuthSessionIdentity); err != nil {
			return err
		}
		var actor User
		if err := tx.Select("id", "role", "subsite_id").First(&actor, authorization.UserID).Error; err != nil {
			return err
		}
		var target User
		if err := lockForUpdate(tx).Select("id", "role", "subsite_id", "username", "email").First(&target, targetUserID).Error; err != nil {
			return err
		}
		if actor.Role < common.RoleAdminUser || actor.SubsiteID != authorization.SubsiteID || target.SubsiteID != actor.SubsiteID || (actor.Role != common.RoleRootUser && actor.Role <= target.Role) {
			return ErrAdminTwoFAResetForbidden
		}
		now := time.Now().UTC()
		var proof AuthFlow
		if err := lockForUpdate(tx).Where("id = ? AND purpose = ? AND user_id = ? AND subsite_id = ? AND session_id = ?", authorization.ProofID, AuthFlowPurposeSecurityProof, actor.Id, actor.SubsiteID, authorization.SessionID).First(&proof).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAuthFlowInvalid
			}
			return err
		}
		if proof.ConsumedAt == nil || proof.ConsumedAt.After(now) || proof.CreatedAt.After(now) || proof.CreatedAt.Before(now.Add(-time.Minute)) || !proof.ExpiresAt.After(now) {
			return ErrAuthFlowExpired
		}
		if proof.Payload != "" {
			return ErrAuthFlowConsumed
		}
		claimed := tx.Model(&AuthFlow{}).Where("id = ? AND payload = ?", proof.Id, "").Update("payload", "admin_totp_reset")
		if claimed.Error != nil {
			return claimed.Error
		}
		if claimed.RowsAffected != 1 {
			return ErrAuthFlowConsumed
		}
		var factor TwoFA
		if err := lockForUpdate(tx).Where("user_id = ? AND is_enabled = ?", targetUserID, true).First(&factor).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTwoFANotEnabled
			}
			return err
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, targetUserID); err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", targetUserID).Delete(&TwoFABackupCode{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", targetUserID).Delete(&TwoFA{}).Error; err != nil {
			return err
		}
		sessions := tx.Model(&UserSession{}).Where("user_id = ? AND subsite_id = ? AND status <> ?", targetUserID, target.SubsiteID, UserSessionStatusRevoked).Updates(map[string]any{
			"status": UserSessionStatusRevoked, "revoked_at": now.Unix(), "revoked_reason": "admin_twofa_disabled",
		})
		if sessions.Error != nil {
			return sessions.Error
		}
		flows := tx.Model(&AuthFlow{}).Where("user_id = ? AND subsite_id = ? AND consumed_at IS NULL", targetUserID, target.SubsiteID).Update("consumed_at", now)
		if flows.Error != nil {
			return flows.Error
		}
		result.TargetUser = &target
		result.SessionsRevoked, result.AuthorizationsRevoked = sessions.RowsAffected, flows.RowsAffected
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := PublishUserAuthCache(targetUserID); err != nil {
		common.SysLog(common.LogText("failed to publish auth cache after administrative TOTP reset: %s", err.Error()))
		result.IncompleteSteps = append(result.IncompleteSteps, "auth_cache")
	}
	return result, nil
}
