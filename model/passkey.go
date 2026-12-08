package model

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"gorm.io/gorm"
)

var (
	ErrPasskeyNotFound         = errors.New("passkey credential not found")
	ErrFriendlyPasskeyNotFound = errors.New("Passkey verification failed. Please try again or contact the administrator.")
)

type PasskeyCredential struct {
	ID              int            `json:"id" gorm:"primaryKey"`
	UserID          int            `json:"user_id" gorm:"index;not null"`
	Name            string         `json:"name" gorm:"type:varchar(100);not null;default:Passkey"`
	RPID            *string        `json:"rp_id,omitempty" gorm:"column:rp_id;type:varchar(253)"`
	CredentialID    string         `json:"credential_id" gorm:"type:varchar(512);uniqueIndex;not null"` // base64 encoded
	PublicKey       string         `json:"public_key" gorm:"type:text;not null"`                        // base64 encoded
	AttestationType string         `json:"attestation_type" gorm:"type:varchar(255)"`
	AAGUID          string         `json:"aaguid" gorm:"type:varchar(512)"` // base64 encoded
	SignCount       uint32         `json:"sign_count" gorm:"default:0"`
	CloneWarning    bool           `json:"clone_warning"`
	UserPresent     bool           `json:"user_present"`
	UserVerified    bool           `json:"user_verified"`
	BackupEligible  bool           `json:"backup_eligible"`
	BackupState     bool           `json:"backup_state"`
	Transports      string         `json:"transports" gorm:"type:text"`
	Attachment      string         `json:"attachment" gorm:"type:varchar(32)"`
	LastUsedAt      *time.Time     `json:"last_used_at"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

// MigratePasskeyCredentials preserves legacy registrations while removing only
// the single-user index. Credential IDs remain globally unique.
func MigratePasskeyCredentials(db *gorm.DB) error {
	if db.Migrator().HasTable(&PasskeyCredential{}) {
		indexes, err := db.Migrator().GetIndexes(&PasskeyCredential{})
		if err != nil {
			return err
		}
		for _, index := range indexes {
			unique, known := index.Unique()
			columns := index.Columns()
			if known && unique && len(columns) == 1 && columns[0] == "user_id" {
				if err := db.Migrator().DropIndex(&PasskeyCredential{}, index.Name()); err != nil {
					return err
				}
			}
		}
	}
	if err := db.AutoMigrate(&PasskeyCredential{}); err != nil {
		return err
	}
	return db.Model(&PasskeyCredential{}).Unscoped().Where("name IS NULL OR name = ?", "").Update("name", "Passkey").Error
}

func NormalizePasskeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Passkey"
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New("Passkey name must contain 1 to 100 characters without control characters.")
	}
	return name, nil
}

func GetPasskeysByUserID(userID int) ([]PasskeyCredential, error) {
	if userID <= 0 {
		return nil, ErrFriendlyPasskeyNotFound
	}
	credentials := []PasskeyCredential{}
	if err := DB.Where("user_id = ?", userID).Order("id ASC").Find(&credentials).Error; err != nil {
		return nil, err
	}
	return credentials, nil
}

func RenamePasskeyForSession(identity AuthSessionIdentity, credentialID int, name string) error {
	if credentialID <= 0 || strings.TrimSpace(name) == "" {
		return errors.New("Passkey name must contain 1 to 100 characters without control characters.")
	}
	name, err := NormalizePasskeyName(name)
	if err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		var credential PasskeyCredential
		if err := lockForUpdate(tx).Where("id = ? AND user_id = ?", credentialID, identity.UserID).First(&credential).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPasskeyNotFound
			}
			return err
		}
		return tx.Model(&credential).Update("name", name).Error
	})
}

func (p *PasskeyCredential) TransportList() []protocol.AuthenticatorTransport {
	if p == nil || strings.TrimSpace(p.Transports) == "" {
		return nil
	}
	var transports []string
	if err := common.Unmarshal([]byte(p.Transports), &transports); err != nil {
		return nil
	}
	result := make([]protocol.AuthenticatorTransport, 0, len(transports))
	for _, transport := range transports {
		result = append(result, protocol.AuthenticatorTransport(transport))
	}
	return result
}

func (p *PasskeyCredential) SetTransports(list []protocol.AuthenticatorTransport) {
	if len(list) == 0 {
		p.Transports = ""
		return
	}
	stringList := make([]string, len(list))
	for i, transport := range list {
		stringList[i] = string(transport)
	}
	encoded, err := common.Marshal(stringList)
	if err != nil {
		return
	}
	p.Transports = string(encoded)
}

func (p *PasskeyCredential) ToWebAuthnCredential() webauthn.Credential {
	flags := webauthn.CredentialFlags{
		UserPresent:    p.UserPresent,
		UserVerified:   p.UserVerified,
		BackupEligible: p.BackupEligible,
		BackupState:    p.BackupState,
	}

	credID, _ := base64.StdEncoding.DecodeString(p.CredentialID)
	pubKey, _ := base64.StdEncoding.DecodeString(p.PublicKey)
	aaguid, _ := base64.StdEncoding.DecodeString(p.AAGUID)

	return webauthn.Credential{
		ID:              credID,
		PublicKey:       pubKey,
		AttestationType: p.AttestationType,
		Transport:       p.TransportList(),
		Flags:           flags,
		Authenticator: webauthn.Authenticator{
			AAGUID:       aaguid,
			SignCount:    p.SignCount,
			CloneWarning: p.CloneWarning,
			Attachment:   protocol.AuthenticatorAttachment(p.Attachment),
		},
	}
}

func NewPasskeyCredentialFromWebAuthn(userID int, credential *webauthn.Credential) *PasskeyCredential {
	if credential == nil {
		return nil
	}
	passkey := &PasskeyCredential{
		UserID:          userID,
		CredentialID:    base64.StdEncoding.EncodeToString(credential.ID),
		PublicKey:       base64.StdEncoding.EncodeToString(credential.PublicKey),
		AttestationType: credential.AttestationType,
		AAGUID:          base64.StdEncoding.EncodeToString(credential.Authenticator.AAGUID),
		SignCount:       credential.Authenticator.SignCount,
		CloneWarning:    credential.Authenticator.CloneWarning,
		UserPresent:     credential.Flags.UserPresent,
		UserVerified:    credential.Flags.UserVerified,
		BackupEligible:  credential.Flags.BackupEligible,
		BackupState:     credential.Flags.BackupState,
		Attachment:      string(credential.Authenticator.Attachment),
	}
	passkey.SetTransports(credential.Transport)
	return passkey
}

func GetPasskeyByUserID(userID int) (*PasskeyCredential, error) {
	if userID == 0 {
		common.SysLog(common.LogText("GetPasskeyByUserID: empty user ID"))
		return nil, ErrFriendlyPasskeyNotFound
	}
	var credential PasskeyCredential
	if err := DB.Where("user_id = ?", userID).First(&credential).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 未找到记录是正常情况（用户未绑定），返回 ErrPasskeyNotFound 而不记录日志
			return nil, ErrPasskeyNotFound
		}
		// 只有真正的数据库错误才记录日志
		common.SysLog(common.LogText("GetPasskeyByUserID: database error for user %d: %v", userID, err))
		return nil, ErrFriendlyPasskeyNotFound
	}
	return &credential, nil
}

func GetPasskeyByCredentialID(credentialID []byte) (*PasskeyCredential, error) {
	if len(credentialID) == 0 {
		common.SysLog(common.LogText("GetPasskeyByCredentialID: empty credential ID"))
		return nil, ErrFriendlyPasskeyNotFound
	}

	credIDStr := base64.StdEncoding.EncodeToString(credentialID)
	var credential PasskeyCredential
	if err := DB.Where("credential_id = ?", credIDStr).First(&credential).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.SysLog(common.LogText("GetPasskeyByCredentialID: passkey not found for credential ID length %d", len(credentialID)))
			return nil, ErrFriendlyPasskeyNotFound
		}
		common.SysLog(common.LogText("GetPasskeyByCredentialID: database error for credential ID: %v", err))
		return nil, ErrFriendlyPasskeyNotFound
	}

	return &credential, nil
}

// UpdatePasskeyAssertionState persists only fields produced by a successful
// assertion. Registration identity (credential ID, public key, AAGUID,
// transports and attestation metadata) is immutable on this path.
func UpdatePasskeyAssertionState(userID int, credential *webauthn.Credential, lastUsedAt time.Time, rpID string) error {
	if userID <= 0 || credential == nil || len(credential.ID) == 0 || lastUsedAt.IsZero() || rpID == "" {
		return errors.New("failed to save the Passkey, please try again")
	}
	credentialID := base64.StdEncoding.EncodeToString(credential.ID)
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := validatePasskeyRPIDWithTx(tx, rpID, userID); err != nil {
			return err
		}
		var stored PasskeyCredential
		if err := lockForUpdate(tx).Where("user_id = ? AND credential_id = ?", userID, credentialID).First(&stored).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPasskeyNotFound
			}
			return err
		}
		// Compare in Go: the database collation may fold historical case.
		if stored.RPID != nil && *stored.RPID != "" && *stored.RPID != rpID {
			return system_setting.ErrPasskeyRPIDUnavailable
		}
		// Assertions may finish out of order after validating the same snapshot.
		// Keep counter/time monotonic and preserve the library's sticky warning.
		signCount := credential.Authenticator.SignCount
		cloneWarning := stored.CloneWarning || credential.Authenticator.CloneWarning
		if signCount < stored.SignCount {
			signCount = stored.SignCount
		}
		if stored.LastUsedAt != nil && stored.LastUsedAt.After(lastUsedAt) {
			lastUsedAt = *stored.LastUsedAt
		}
		result := tx.Model(&PasskeyCredential{}).
			Where("user_id = ? AND credential_id = ?", userID, credentialID).
			Where("rp_id IS NULL OR rp_id = ? OR rp_id = ?", "", rpID).
			Updates(map[string]any{
				"rp_id":           rpID,
				"sign_count":      signCount,
				"clone_warning":   cloneWarning,
				"user_present":    credential.Flags.UserPresent,
				"user_verified":   credential.Flags.UserVerified,
				"backup_eligible": credential.Flags.BackupEligible,
				"backup_state":    credential.Flags.BackupState,
				"last_used_at":    lastUsedAt,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrPasskeyNotFound
		}
		return nil
	})
}

func upsertPasskeyCredentialWithTx(tx *gorm.DB, credential *PasskeyCredential) error {
	if err := tx.Create(credential).Error; err != nil {
		common.SysLog(common.LogText("UpsertPasskeyCredential: failed to create credential for user %d: %v", credential.UserID, err))
		return errors.New("failed to save the Passkey, please try again")
	}
	return nil
}

// UpsertPasskeyCredentialWithAuthVersion retains its legacy API name, but adds
// a credential without replacing existing ones. Assertion state uses its own path.
func UpsertPasskeyCredentialWithAuthVersion(credential *PasskeyCredential) error {
	return upsertPasskeyCredentialWithAuthVersion(credential, nil)
}

func RegisterPasskeyForSession(identity AuthSessionIdentity, credential *PasskeyCredential) error {
	return upsertPasskeyCredentialWithAuthVersion(credential, &identity)
}

func upsertPasskeyCredentialWithAuthVersion(credential *PasskeyCredential, identity *AuthSessionIdentity) error {
	if credential == nil || credential.UserID <= 0 || credential.CredentialID == "" || credential.PublicKey == "" {
		return errors.New("failed to save the Passkey, please try again")
	}
	name, err := NormalizePasskeyName(credential.Name)
	if err != nil {
		return err
	}
	credential.Name = name
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if identity != nil && (credential.RPID == nil || *credential.RPID == "") {
			return system_setting.ErrPasskeyRPIDUnavailable
		}
		if credential.RPID != nil && *credential.RPID != "" {
			if err := validatePasskeyRPIDWithTx(tx, *credential.RPID, credential.UserID); err != nil {
				return err
			}
		}
		if identity != nil {
			if identity.UserID != credential.UserID {
				return ErrUserSessionInactive
			}
			if err := ValidateAuthSessionWithTx(tx, *identity); err != nil {
				return err
			}
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, credential.UserID); err != nil {
			return err
		}
		return upsertPasskeyCredentialWithTx(tx, credential)
	}); err != nil {
		return err
	}
	return PublishUserAuthCache(credential.UserID)
}

func DeletePasskeyByUserIDWithAuthVersion(userID int) error {
	return deletePasskeyWithAuthVersion(userID, 0, nil, AccountLoginMethods{})
}

func DeletePasskeyForSession(identity AuthSessionIdentity) error {
	return deletePasskeyWithAuthVersion(identity.UserID, 0, &identity, AccountLoginMethods{Password: true})
}

func RevokePasskeyForSession(identity AuthSessionIdentity, credentialID int, enabled AccountLoginMethods) error {
	return deletePasskeyWithAuthVersion(identity.UserID, credentialID, &identity, enabled)
}

func deletePasskeyWithAuthVersion(userID, credentialID int, identity *AuthSessionIdentity, enabled AccountLoginMethods) error {
	if userID <= 0 || credentialID < 0 {
		return errors.New("failed to delete the Passkey, please try again")
	}
	passkeyOptionMutex.Lock()
	defer passkeyOptionMutex.Unlock()
	if err := DB.Transaction(func(tx *gorm.DB) error {
		var allowedRPIDs []string
		if identity != nil && enabled.Passkey && credentialID > 0 {
			var err error
			allowedRPIDs, err = passkeyRPIDsForUserWithTx(tx, userID)
			if err != nil {
				return err
			}
		}
		if identity != nil {
			if err := ValidateAuthSessionWithTx(tx, *identity); err != nil {
				return err
			}
		}
		query := tx.Where("user_id = ?", userID)
		if credentialID > 0 {
			query = query.Where("id = ?", credentialID)
		}
		var credential PasskeyCredential
		if err := lockForUpdate(query).First(&credential).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrPasskeyNotFound
			}
			return err
		}
		if identity != nil {
			if err := ensurePasskeyLoginRemains(tx, userID, credentialID, enabled, allowedRPIDs); err != nil {
				return err
			}
		}
		if _, err := IncrementUserAuthVersionWithTx(tx, userID); err != nil {
			return err
		}
		deletion := tx.Unscoped().Where("user_id = ?", userID)
		if credentialID > 0 {
			deletion = deletion.Where("id = ?", credentialID)
		}
		result := deletion.Delete(&PasskeyCredential{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrPasskeyNotFound
		}
		return nil
	}); err != nil {
		return err
	}
	return PublishUserAuthCache(userID)
}

func ensurePasskeyLoginRemains(tx *gorm.DB, userID, credentialID int, enabled AccountLoginMethods, allowedRPIDs []string) error {
	if enabled.Passkey && credentialID > 0 {
		var remaining []PasskeyCredential
		if err := tx.Select("rp_id").Where("user_id = ? AND id <> ?", userID, credentialID).Find(&remaining).Error; err != nil {
			return err
		}
		for _, candidate := range remaining {
			// Unknown legacy bindings remain eligible, as on the login path. A
			// known binding to a removed RP is not a usable replacement method.
			if candidate.RPID == nil || *candidate.RPID == "" || allowedRPIDs == nil || slices.Contains(allowedRPIDs, *candidate.RPID) {
				return nil
			}
		}
	}
	var user User
	if err := tx.First(&user, userID).Error; err != nil {
		return err
	}
	if enabled.Password && user.Password != "" || enabled.WeChat && user.WeChatId != "" {
		return nil
	}
	columns := map[string]string{"github_id": user.GitHubId, "discord_id": user.DiscordId, "oidc_id": user.OidcId, "linux_do_id": user.LinuxDOId, "telegram_id": user.TelegramId}
	for _, column := range enabled.OAuthColumns {
		if columns[column] != "" {
			return nil
		}
	}
	if len(enabled.CustomProviderIDs) > 0 {
		var count int64
		if err := tx.Model(&UserOAuthBinding{}).Where("user_id = ? AND provider_id IN ?", userID, enabled.CustomProviderIDs).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
	}
	return ErrLastLoginMethod
}
