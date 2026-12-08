package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	NotificationEmailLimit           = 3
	AuthFlowPurposeNotificationEmail = "notification_email"
)

var ErrNotificationEmailLimit = errors.New("You can add up to three notification email addresses.")

// An empty email stores only the account-email delivery preference. Other
// rows are inserted exclusively after mailbox ownership has been verified.
type NotificationEmail struct {
	ID         int       `json:"id"`
	UserID     int       `json:"-" gorm:"uniqueIndex:idx_notification_email_owner;not null"`
	Email      string    `json:"email" gorm:"type:varchar(254);uniqueIndex:idx_notification_email_owner;not null"`
	Enabled    bool      `json:"enabled" gorm:"not null"`
	VerifiedAt time.Time `json:"verified_at"`
}

type NotificationEmailView struct {
	ID      int    `json:"id"`
	Email   string `json:"email"`
	Primary bool   `json:"primary"`
	Enabled bool   `json:"enabled"`
}

type notificationEmailState struct {
	Email          string `json:"email"`
	CodeHash       string `json:"code_hash"`
	FailedAttempts int    `json:"failed_attempts"`
}

func lockNotificationEmailOwner(tx *gorm.DB, identity AuthSessionIdentity) error {
	// A write first avoids SQLite read-transaction upgrade races and serializes
	// the per-account recipient limit and send budget on all supported engines.
	if err := tx.Model(&User{}).Where("id = ? AND subsite_id = ?", identity.UserID, identity.SubsiteID).
		UpdateColumn("setting", gorm.Expr("setting")).Error; err != nil {
		return err
	}
	return ValidateAuthSessionWithTx(tx, identity)
}

func ListNotificationEmails(userID int) ([]NotificationEmailView, error) {
	var user User
	if err := DB.Select("email").First(&user, userID).Error; err != nil {
		return nil, err
	}
	var rows []NotificationEmail
	if err := DB.Where("user_id = ?", userID).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	primaryEnabled := true
	for _, row := range rows {
		if row.Email == "" {
			primaryEnabled = row.Enabled
		}
	}
	result := make([]NotificationEmailView, 0, len(rows)+1)
	primary := NormalizeEmail(user.Email)
	if primary != "" {
		result = append(result, NotificationEmailView{ID: 0, Email: primary, Primary: true, Enabled: primaryEnabled})
	}
	for _, row := range rows {
		if row.Email != "" && row.Email != primary && !row.VerifiedAt.IsZero() {
			result = append(result, NotificationEmailView{ID: row.ID, Email: row.Email, Enabled: row.Enabled})
		}
	}
	return result, nil
}

// ResolveNotificationEmails deliberately ignores the legacy free-text setting.
// A bound account address and verified, enabled additional addresses are the
// only recipients of operational notifications.
func ResolveNotificationEmails(userID int, _ string) ([]string, error) {
	rows, err := ListNotificationEmails(userID)
	if err != nil {
		return nil, err
	}
	emails := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Enabled {
			emails = append(emails, row.Email)
		}
	}
	return emails, nil
}

func IsVerifiedNotificationEmail(userID int, email string) (bool, error) {
	rows, err := ListNotificationEmails(userID)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		if row.Email == NormalizeEmail(email) {
			return true, nil
		}
	}
	return false, nil
}

func StartNotificationEmailVerification(identity AuthSessionIdentity, email, codeHash string) (string, *AuthFlow, error) {
	var token string
	var flow *AuthFlow
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockNotificationEmailOwner(tx, identity); err != nil {
			return err
		}
		var user User
		if err := tx.Select("email").First(&user, identity.UserID).Error; err != nil {
			return err
		}
		if email == "" || email == NormalizeEmail(user.Email) || codeHash == "" {
			return ErrAuthFlowInvalid
		}
		var count int64
		if err := tx.Model(&NotificationEmail{}).Where("user_id = ? AND email <> ?", identity.UserID, "").Count(&count).Error; err != nil {
			return err
		}
		if count >= NotificationEmailLimit {
			return ErrNotificationEmailLimit
		}
		var existing int64
		if err := tx.Model(&NotificationEmail{}).Where("user_id = ? AND email = ?", identity.UserID, email).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return ErrAuthFlowInvalid
		}
		budget := tx.Model(&AuthFlow{}).Where("user_id = ? AND purpose = ?", identity.UserID, AuthFlowPurposeNotificationEmail)
		if err := budget.Where("created_at > ?", time.Now().Add(-time.Hour)).Count(&count).Error; err != nil {
			return err
		}
		if count >= 5 {
			return ErrEmailBindingResendWait
		}
		if err := tx.Model(&AuthFlow{}).Where("user_id = ? AND purpose = ? AND created_at > ?", identity.UserID, AuthFlowPurposeNotificationEmail, time.Now().Add(-time.Minute)).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrEmailBindingResendWait
		}
		payload, err := common.Marshal(notificationEmailState{Email: email, CodeHash: codeHash})
		if err != nil {
			return err
		}
		token, flow, err = createAuthFlowWithTx(tx, AuthFlowCreate{Purpose: AuthFlowPurposeNotificationEmail, UserId: identity.UserID, SubsiteID: identity.SubsiteID, SessionId: identity.SessionID, Payload: string(payload), ExpiresAt: time.Now().Add(EmailBindingTTL)})
		return err
	})
	return token, flow, err
}

func ConfirmNotificationEmail(identity AuthSessionIdentity, token, code string) error {
	var verificationError error
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockNotificationEmailOwner(tx, identity); err != nil {
			return err
		}
		match := AuthFlowMatch{Purpose: AuthFlowPurposeNotificationEmail, UserId: identity.UserID, SessionId: identity.SessionID, SubsiteID: &identity.SubsiteID}
		var flow AuthFlow
		if err := applyAuthFlowMatch(lockForUpdate(tx), token, match).First(&flow).Error; err != nil {
			return ErrAuthFlowInvalid
		}
		if flow.ConsumedAt != nil {
			return ErrAuthFlowConsumed
		}
		if !flow.ExpiresAt.After(time.Now()) {
			return ErrAuthFlowExpired
		}
		var state notificationEmailState
		if err := common.UnmarshalJsonStr(flow.Payload, &state); err != nil {
			return ErrAuthFlowInvalid
		}
		if state.FailedAttempts >= EmailBindingMaxAttempts {
			return ErrEmailBindingLocked
		}
		parsed, invalid := common.ValidateNumericCode(code)
		if invalid != nil || !common.ValidatePasswordAndHash(parsed, state.CodeHash) {
			state.FailedAttempts++
			verificationError = ErrEmailBindingCodeInvalid
			if state.FailedAttempts >= EmailBindingMaxAttempts {
				verificationError = ErrEmailBindingLocked
			}
			payload, err := common.Marshal(state)
			if err != nil {
				return err
			}
			return tx.Model(&flow).Update("payload", string(payload)).Error
		}
		var count int64
		if err := tx.Model(&NotificationEmail{}).Where("user_id = ? AND email <> ?", identity.UserID, "").Count(&count).Error; err != nil {
			return err
		}
		if count >= NotificationEmailLimit {
			return ErrNotificationEmailLimit
		}
		if err := tx.Create(&NotificationEmail{UserID: identity.UserID, Email: state.Email, Enabled: true, VerifiedAt: time.Now()}).Error; err != nil {
			return err
		}
		return tx.Model(&flow).Update("consumed_at", time.Now()).Error
	})
	if err != nil {
		return err
	}
	return verificationError
}

func UpdateNotificationEmail(identity AuthSessionIdentity, id int, enabled bool, remove bool) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockNotificationEmailOwner(tx, identity); err != nil {
			return err
		}
		if id < 0 || remove && id == 0 {
			return ErrAuthFlowInvalid
		}
		if id == 0 {
			preference := NotificationEmail{UserID: identity.UserID, Email: "", Enabled: enabled}
			// This row is only a primary-address preference, not a mailbox
			// verification event. SQL NULL also works under strict MySQL dates.
			return tx.Omit("verified_at").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "email"}}, DoUpdates: clause.Assignments(map[string]any{"enabled": enabled})}).Create(&preference).Error
		}
		query := tx.Where("id = ? AND user_id = ? AND email <> ?", id, identity.UserID, "")
		var row NotificationEmail
		if err := query.First(&row).Error; err != nil {
			return err
		}
		if remove {
			return tx.Delete(&row).Error
		}
		return tx.Model(&row).Update("enabled", enabled).Error
	})
}
