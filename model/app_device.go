package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const AppDeviceAuthorizeScope = "app.device.authorize"

const (
	AppDevicePending  = "pending"
	AppDeviceApproved = "approved"
	AppDeviceDenied   = "denied"
	AppDeviceConsumed = "consumed"
)

var ErrAppDeviceInvalid = errors.New("device authorization is invalid or has expired")

type AppDeviceAuthorization struct {
	DeviceHash      string `json:"-" gorm:"primaryKey;type:varchar(64)"`
	UserCodeHash    string `json:"-" gorm:"type:varchar(64);uniqueIndex;not null"`
	SubsiteID       int    `json:"-" gorm:"not null;default:0;index"`
	Client          string `json:"-" gorm:"type:varchar(32);not null"`
	DeviceName      string `json:"-" gorm:"type:varchar(128);not null"`
	Status          string `json:"-" gorm:"type:varchar(16);not null"`
	UserID          int    `json:"-"`
	UserAuthVersion int64  `json:"-"`
	CreatedAt       int64  `json:"-" gorm:"autoCreateTime:false"`
	ExpiresAt       int64  `json:"-" gorm:"index;not null"`
	PollInterval    int64  `json:"-" gorm:"not null"`
	NextPollAt      int64  `json:"-"`
	ConsumedAt      int64  `json:"-"`
}

func AppDeviceMigrationModels() []any { return []any{&AppDeviceAuthorization{}} }

func CreateAppDeviceAuthorization(row *AppDeviceAuthorization) error {
	if row == nil || len(row.DeviceHash) != 64 || len(row.UserCodeHash) != 64 || row.SubsiteID < 0 || row.Client != "maple_code" || row.DeviceName == "" || len(row.DeviceName) > 128 || row.Status != AppDevicePending || row.ExpiresAt <= row.CreatedAt || row.PollInterval != 5 {
		return ErrAppDeviceInvalid
	}
	return DB.Create(row).Error
}

func FindAppDeviceAuthorization(userCodeHash string, subsiteID int, now int64) (*AppDeviceAuthorization, error) {
	var row AppDeviceAuthorization
	err := DB.Where("user_code_hash = ? AND subsite_id = ?", userCodeHash, subsiteID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (row.ExpiresAt <= now || row.Status != AppDevicePending) {
		return nil, ErrAppDeviceInvalid
	}
	return &row, err
}

func DecideAppDeviceAuthorization(requestID string, identity AuthSessionIdentity, approved bool, proof *AuthFlowAuthorization, now int64) error {
	if _, machine := ParseAccessTokenSessionID(identity.SessionID); machine {
		return ErrUserSessionInactive
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var row AppDeviceAuthorization
		if err := lockForUpdate(tx).Where("device_hash = ? AND subsite_id = ?", requestID, identity.SubsiteID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppDeviceInvalid
			}
			return err
		}
		if row.Status != AppDevicePending || row.ExpiresAt <= now {
			return ErrAppDeviceInvalid
		}
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		status := AppDeviceDenied
		if approved {
			if proof == nil || proof.Scope != AppDeviceAuthorizeScope || proof.AuthSessionIdentity != identity {
				return ErrAuthFlowInvalid
			}
			if err := ConsumePreparedProofWithTx(tx, proof); err != nil {
				return err
			}
			status = AppDeviceApproved
		}
		result := tx.Model(&row).Where("status = ?", AppDevicePending).Updates(map[string]any{"status": status, "user_id": identity.UserID, "user_auth_version": identity.UserAuthVersion})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrAppDeviceInvalid
		}
		return nil
	})
}

type AppDevicePollResult struct {
	Error    string
	Interval int64
	Session  *UserSession
	User     *User
}

// The poll interval, single-use grant and new session commit together. Protocol
// errors return outside the transaction so an early poll retains its slowdown.
func RedeemAppDeviceAuthorization(deviceHash string, subsiteID int, now int64, createSession func(*User) (*UserSession, error)) (*AppDevicePollResult, error) {
	result := &AppDevicePollResult{}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var row AppDeviceAuthorization
		if err := lockForUpdate(tx).Where("device_hash = ? AND subsite_id = ?", deviceHash, subsiteID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				result.Error = "expired_token"
				return nil
			}
			return err
		}
		result.Interval = row.PollInterval
		if row.ExpiresAt <= now || row.Status == AppDeviceConsumed {
			result.Error = "expired_token"
			return nil
		}
		if row.Status == AppDeviceDenied {
			result.Error = "access_denied"
			return nil
		}
		if row.NextPollAt > now {
			row.PollInterval += 5
			result.Error, result.Interval = "slow_down", row.PollInterval
		} else if row.Status == AppDevicePending {
			result.Error = "authorization_pending"
		}
		if result.Error != "" {
			row.NextPollAt = now + row.PollInterval
			return tx.Model(&row).Updates(map[string]any{"poll_interval": row.PollInterval, "next_poll_at": row.NextPollAt}).Error
		}
		if row.Status != AppDeviceApproved {
			result.Error = "access_denied"
			return nil
		}
		var user User
		if err := lockForUpdate(tx).First(&user, row.UserID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				result.Error = "access_denied"
				return nil
			}
			return err
		}
		if user.SubsiteID != subsiteID || user.Status != common.UserStatusEnabled || user.AuthVersion != row.UserAuthVersion {
			result.Error = "access_denied"
			return nil
		}
		var count int64
		if err := tx.Model(&UserSession{}).Where("user_id = ? AND status = ? AND expires_at > ?", user.Id, UserSessionStatusActive, now).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(common.UserSessionActiveLimit) {
			return ErrUserSessionLimit
		}
		if err := tx.Model(&UserSession{}).Where("user_id = ? AND created_at >= ?", user.Id, now-common.UserSessionIssuanceWindowSeconds).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(common.UserSessionIssuanceLimit) {
			return ErrUserSessionIssuanceLimit
		}
		session, err := createSession(&user)
		if err != nil {
			return err
		}
		if session == nil || session.UserID != user.Id || session.SubsiteID != subsiteID || session.UserAuthVersion != user.AuthVersion || session.LoginMethod != "device" {
			return ErrUserSessionInvalid
		}
		if err := createUserSessionWithTx(tx, session); err != nil {
			return err
		}
		claimed := tx.Model(&row).Where("status = ?", AppDeviceApproved).Updates(map[string]any{"status": AppDeviceConsumed, "consumed_at": now})
		if claimed.Error != nil {
			return claimed.Error
		}
		if claimed.RowsAffected != 1 {
			return ErrAppDeviceInvalid
		}
		result.Session, result.User = session, &user
		return nil
	})
	return result, err
}

func DeleteExpiredAppDeviceAuthorizations(now int64) error {
	return DB.Where("expires_at < ?", now-int64((24*time.Hour)/time.Second)).Delete(&AppDeviceAuthorization{}).Error
}
