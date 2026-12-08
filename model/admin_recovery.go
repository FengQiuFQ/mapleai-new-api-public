package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var ErrAdminRecoveryIdentity = errors.New("no active platform administrator matched the requested user ID")
var ErrAdminRecoveryCommitUnknown = errors.New("administrator recovery commit receipt is unknown; verify current authentication state before another recovery attempt")

type AdminRecoveryResult struct {
	PasskeysRemoved       int64
	SessionsRevoked       int64
	TokensRevoked         int64
	AuthorizationsRevoked int64
}

// OpenAdminRecoveryDatabase opens the configured primary database without
// migrations, setup, option loading or normal background workers.
func OpenAdminRecoveryDatabase() (*gorm.DB, error) {
	common.ConfigureSQLitePathFromEnv()
	db, dialect, err := chooseDB("SQL_DSN", false)
	if err != nil {
		return nil, err
	}
	common.SetMainDatabaseType(dialect)
	initCol()
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	return db, nil
}

// ResetAdminFactorsForRecovery commits the identity check, factor cleanup,
// auth-version advance and all durable revocations in one transaction. An
// absent TOTP is valid so the explicit Passkey recovery also handles that case.
func ResetAdminFactorsForRecovery(db *gorm.DB, userID int, clearPasskeys bool) (*AdminRecoveryResult, error) {
	if db == nil || userID <= 0 {
		return nil, ErrAdminRecoveryIdentity
	}
	result := &AdminRecoveryResult{}
	tx := db.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	defer func() { _ = tx.Rollback().Error }()
	err := func() error {
		var user User
		if err := lockForUpdate(tx).Select("id", "role", "status", "subsite_id", "auth_version").First(&user, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAdminRecoveryIdentity
			}
			return err
		}
		if user.SubsiteID != 0 || user.Role < common.RoleAdminUser || user.Status != common.UserStatusEnabled {
			return ErrAdminRecoveryIdentity
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, userID); err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&TwoFA{}).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().Where("user_id = ?", userID).Delete(&TwoFABackupCode{}).Error; err != nil {
			return err
		}
		if clearPasskeys {
			removed := tx.Unscoped().Where("user_id = ?", userID).Delete(&PasskeyCredential{})
			if removed.Error != nil {
				return removed.Error
			}
			result.PasskeysRemoved = removed.RowsAffected
		}
		now := time.Now().UTC()
		sessions := tx.Model(&UserSession{}).Where("user_id = ? AND status <> ?", userID, UserSessionStatusRevoked).Updates(map[string]any{
			"status": UserSessionStatusRevoked, "revoked_at": now.Unix(), "revoked_reason": "offline_admin_recovery",
		})
		if sessions.Error != nil {
			return sessions.Error
		}
		result.SessionsRevoked = sessions.RowsAffected
		flows := tx.Model(&AuthFlow{}).Where("user_id = ? AND consumed_at IS NULL", userID).Update("consumed_at", now)
		if flows.Error != nil {
			return flows.Error
		}
		result.AuthorizationsRevoked = flows.RowsAffected
		revoked, err := DeleteUserAccessTokensWithTx(tx, userID)
		if err != nil {
			return err
		}
		result.TokensRevoked = revoked
		return nil
	}()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit().Error; err != nil {
		return nil, ErrAdminRecoveryCommitUnknown
	}
	return result, nil
}
