package model

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	RegistrationInvitationRequiredOption = "RegistrationInvitationRequired"
	RegistrationInvitationActive         = "active"
	RegistrationInvitationRevoked        = "revoked"
	RegistrationInvitationClaimed        = "claimed"
	RegistrationInvitationBatchLimit     = 100
)

var (
	ErrRegistrationInvitationRequired = common.NewMessage("Registration invitation code is required")
	ErrRegistrationInvitationInvalid  = common.NewMessage("Registration invitation code is invalid or unavailable")
	ErrRegistrationInvitationConflict = common.NewMessage("Registration invitation changed. Reload before saving.")
	ErrRegistrationInvitationInput    = common.NewMessage("Invalid registration invitation parameters")
)

// RegistrationInvitation is a single-use admission credential, independent of
// referral rewards and balance redemption. Plaintext only exists in the initial
// generation response; lists, audit events and backups contain no usable code.
type RegistrationInvitation struct {
	Id            int            `json:"id" gorm:"primaryKey"`
	CodeHash      string         `json:"-" gorm:"type:char(64);not null;uniqueIndex"`
	CodePrefix    string         `json:"code_prefix" gorm:"type:varchar(12);not null"`
	Name          string         `json:"name" gorm:"type:varchar(80);not null"`
	Status        string         `json:"status" gorm:"type:varchar(16);not null;index"`
	CreatedBy     int            `json:"created_by"`
	CreatedAt     int64          `json:"created_at" gorm:"bigint"`
	ExpiresAt     int64          `json:"expires_at" gorm:"bigint"`
	ClaimedUserId int            `json:"claimed_user_id"`
	ClaimedAt     int64          `json:"claimed_at" gorm:"bigint"`
	Version       int64          `json:"version" gorm:"bigint;not null"`
	DeletedAt     gorm.DeletedAt `json:"-" gorm:"index"`
}

type GeneratedRegistrationInvitation struct {
	Invitation RegistrationInvitation `json:"invitation"`
	Code       string                 `json:"code"`
}

func RegistrationInvitationRequired() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap[RegistrationInvitationRequiredOption] == "true"
}

func registrationInvitationHash(code string) string {
	hash := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(hash[:])
}

// RegistrationInvitationDigest lets server-owned OAuth state retain the lookup
// verifier instead of persisting the original admission credential.
func RegistrationInvitationDigest(code string) string {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 128 {
		return ""
	}
	return registrationInvitationHash(code)
}

func validateRegistrationInvitationFields(name string, expiresAt int64) error {
	if utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 80 || expiresAt < 0 {
		return ErrRegistrationInvitationInput
	}
	if expiresAt != 0 && expiresAt <= time.Now().Unix() {
		return ErrRegistrationInvitationInput
	}
	return nil
}

func GenerateRegistrationInvitations(name string, count int, expiresAt int64, creatorID int) ([]GeneratedRegistrationInvitation, error) {
	name = strings.TrimSpace(name)
	if count < 1 || count > RegistrationInvitationBatchLimit || creatorID <= 0 {
		return nil, ErrRegistrationInvitationInput
	}
	if err := validateRegistrationInvitationFields(name, expiresAt); err != nil {
		return nil, err
	}
	generated := make([]GeneratedRegistrationInvitation, 0, count)
	for range count {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
		code := "mri_" + base64.RawURLEncoding.EncodeToString(secret)
		generated = append(generated, GeneratedRegistrationInvitation{
			Code: code,
			Invitation: RegistrationInvitation{
				CodeHash: registrationInvitationHash(code), CodePrefix: code[:12], Name: name,
				Status: RegistrationInvitationActive, CreatedBy: creatorID,
				CreatedAt: time.Now().Unix(), ExpiresAt: expiresAt, Version: 1,
			},
		})
	}
	if err := DB.Transaction(func(tx *gorm.DB) error {
		for i := range generated {
			if err := tx.Create(&generated[i].Invitation).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return generated, nil
}

// ValidateRegistrationInvitation is an advisory, non-consuming check. The
// authoritative single-use check is repeated within the account transaction.
func ValidateRegistrationInvitation(code string) error {
	code = strings.TrimSpace(code)
	if code == "" {
		return ErrRegistrationInvitationRequired
	}
	if len(code) > 128 {
		return ErrRegistrationInvitationInvalid
	}
	var invitation RegistrationInvitation
	err := DB.Where("code_hash = ? AND status = ? AND claimed_at = 0 AND (expires_at = 0 OR expires_at > ?)",
		registrationInvitationHash(code), RegistrationInvitationActive, time.Now().Unix()).First(&invitation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrRegistrationInvitationInvalid
	}
	return err
}

// ClaimRegistrationInvitationWithTx must be called by every new-account path
// inside its user/binding transaction. A failed claim must abort that transaction.
// Existing account logins never call this function. Disabled invitation mode
// preserves open registration and does not consume an optionally supplied code.
func ClaimRegistrationInvitationWithTx(tx *gorm.DB, code string, userID int) error {
	if !RegistrationInvitationRequired() {
		return nil
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return ErrRegistrationInvitationRequired
	}
	if len(code) > 128 {
		return ErrRegistrationInvitationInvalid
	}
	return ClaimRegistrationInvitationDigestWithTx(tx, RegistrationInvitationDigest(code), userID)
}

func ClaimRegistrationInvitationDigestWithTx(tx *gorm.DB, digest string, userID int) error {
	if !RegistrationInvitationRequired() {
		return nil
	}
	if digest == "" {
		return ErrRegistrationInvitationRequired
	}
	if tx == nil || userID <= 0 || len(digest) != 64 {
		return ErrRegistrationInvitationInvalid
	}
	now := time.Now().Unix()
	result := tx.Model(&RegistrationInvitation{}).
		Where("code_hash = ? AND status = ? AND claimed_at = 0 AND (expires_at = 0 OR expires_at > ?)",
			digest, RegistrationInvitationActive, now).
		Updates(map[string]any{"status": RegistrationInvitationClaimed, "claimed_user_id": userID,
			"claimed_at": now, "version": gorm.Expr("version + 1")})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrRegistrationInvitationInvalid
	}
	return nil
}

func InsertUserWithRegistrationInvitation(user *User, inviterID int, code string) error {
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := user.InsertWithTx(tx, inviterID); err != nil {
			return err
		}
		return ClaimRegistrationInvitationWithTx(tx, code, user.Id)
	}); err != nil {
		return err
	}
	user.FinishInsert(inviterID)
	return nil
}

func ListRegistrationInvitations(search string, status string, offset int, limit int) ([]RegistrationInvitation, int64, error) {
	query := DB.Model(&RegistrationInvitation{})
	if search = strings.TrimSpace(search); search != "" {
		query = query.Where("name LIKE ? OR code_prefix LIKE ?", "%"+search+"%", search+"%")
	}
	switch status {
	case "", "all":
	case RegistrationInvitationActive:
		query = query.Where("status = ? AND (expires_at = 0 OR expires_at > ?)", status, time.Now().Unix())
	case "expired":
		query = query.Where("status = ? AND expires_at > 0 AND expires_at <= ?", RegistrationInvitationActive, time.Now().Unix())
	case RegistrationInvitationRevoked, RegistrationInvitationClaimed:
		query = query.Where("status = ?", status)
	default:
		return nil, 0, ErrRegistrationInvitationInput
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]RegistrationInvitation, 0)
	err := query.Order("id DESC").Offset(max(0, offset)).Limit(min(max(1, limit), 100)).Find(&rows).Error
	return rows, total, err
}

func UpdateRegistrationInvitation(id int, expectedVersion int64, name string, status string, expiresAt int64) error {
	name = strings.TrimSpace(name)
	if id <= 0 || expectedVersion < 1 || (status != RegistrationInvitationActive && status != RegistrationInvitationRevoked) {
		return ErrRegistrationInvitationInput
	}
	if err := validateRegistrationInvitationFields(name, expiresAt); err != nil {
		return err
	}
	result := DB.Model(&RegistrationInvitation{}).
		Where("id = ? AND version = ? AND claimed_at = 0", id, expectedVersion).
		Updates(map[string]any{"name": name, "status": status, "expires_at": expiresAt, "version": gorm.Expr("version + 1")})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrRegistrationInvitationConflict
	}
	return nil
}

func DeleteRegistrationInvitation(id int, expectedVersion int64) error {
	if id <= 0 || expectedVersion < 1 {
		return ErrRegistrationInvitationInput
	}
	result := DB.Where("id = ? AND version = ?", id, expectedVersion).Delete(&RegistrationInvitation{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrRegistrationInvitationConflict
	}
	return nil
}
