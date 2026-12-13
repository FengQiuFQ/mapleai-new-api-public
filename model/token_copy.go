package model

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/samber/hot"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrTokenCopyUnavailable = errors.New("This older key has no saved copy. Copying becomes available after its next API request.")

type tokenCopyCacheKey struct {
	database *gorm.DB
	id       int
	version  int64
	digest   string
}

// Cache only successful persistence, never credentials. Authentication and
// ownership checks always use the authoritative token row, independently.
var savedTokenCopies = hot.NewHotCache[tokenCopyCacheKey, bool](hot.LRU, 4096).WithTTL(5 * time.Minute).Build()

func preserveAuthenticatedTokenCopy(token *Token, raw string) error {
	if token.TeamID != 0 || token.KeyHash == "" {
		return nil
	}
	key := tokenCopyCacheKey{database: DB, id: token.Id, version: token.CredentialVersion, digest: token.KeyHash}
	if saved, _ := savedTokenCopies.MustGet(key); saved {
		return nil
	}
	// The retired console seal is intentionally replaced with an owner-session
	// copy only after the original credential is presented and matched. Keeping
	// that obsolete factor as the sole copy would reintroduce the removed unlock.
	var count int64
	if err := DB.Model(&TokenSecret{}).Where("token_id = ? AND user_id = ? AND subsite_id = ? AND credential_version = ? AND auth_factor = ?", token.Id, token.UserId, token.SubsiteID, token.CredentialVersion, "session").Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		if err := DB.Transaction(func(tx *gorm.DB) error {
			var current Token
			if err := lockForUpdate(tx).Where("id = ? AND user_id = ? AND subsite_id = ? AND team_id = 0 AND credential_version = ? AND key_hash = ?", token.Id, token.UserId, token.SubsiteID, token.CredentialVersion, token.KeyHash).First(&current).Error; err != nil {
				return err
			}
			return saveTokenCopy(tx, &current, raw)
		}); err != nil {
			return err
		}
	}
	savedTokenCopies.Set(key, true)
	return nil
}

func tokenCopyContext(token *Token) string {
	return fmt.Sprintf("token-copy:v1:%d:%d:%d:%d", token.SubsiteID, token.UserId, token.Id, token.CredentialVersion)
}

// Keep the hash used for authentication separate from the recoverable copy.
// The installation key never enters the database, cache or API response.
func saveTokenCopy(tx *gorm.DB, token *Token, raw string) error {
	if token.TeamID != 0 || !hmac.Equal([]byte(TokenCredentialDigest(raw)), []byte(token.KeyHash)) {
		return ErrTokenSecretInvalid
	}
	box, err := common.SealAuthData(tokenCopyContext(token), raw)
	if err != nil {
		return err
	}
	now := common.GetTimestamp()
	row := TokenSecret{TokenID: token.Id, UserID: token.UserId, SubsiteID: token.SubsiteID, CredentialVersion: token.CredentialVersion, Envelope: box, AuthFactor: "session", CreatedTime: now, UpdatedTime: now}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "token_id"}}, DoUpdates: clause.AssignmentColumns([]string{"user_id", "subsite_id", "credential_version", "envelope", "auth_factor", "updated_time"})}).Create(&row).Error
}

// ReadTokenCopy is an explicit owner action, never a list/metadata response.
// A saved historical key can be imported only after its hash matches this row;
// neither restoring nor copying changes the credential or its bindings.
func ReadTokenCopy(ctx context.Context, identity AuthSessionIdentity, tokenID int, version int64, savedKey string) (string, *TokenSecretEnvelope, error) {
	var raw string
	var legacyEnvelope *TokenSecretEnvelope
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, machine := ParseAccessTokenSessionID(identity.SessionID); machine {
			return ErrUserSessionInactive
		}
		if err := ValidateAuthSessionWithTx(tx, identity); err != nil {
			return err
		}
		token, err := tokenCredentialOwnedTx(tx, identity.UserID, identity.SubsiteID, tokenID, version)
		if err != nil {
			return err
		}
		if savedKey != "" {
			raw = strings.TrimPrefix(strings.TrimSpace(savedKey), "sk-")
			if raw == "" || len(raw) > 128 || !hmac.Equal([]byte(TokenCredentialDigest(raw)), []byte(token.KeyHash)) {
				return ErrTokenSecretInvalid
			}
			return saveTokenCopy(tx, token, raw)
		}
		var row TokenSecret
		err = tx.Where("token_id = ? AND user_id = ? AND subsite_id = ? AND credential_version = ?", token.Id, token.UserId, token.SubsiteID, token.CredentialVersion).First(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && row.AuthFactor == "session" {
			if !strings.HasPrefix(row.Envelope, common.AuthDataSealedPrefix) {
				return ErrTokenSecretInvalid
			}
			raw, err = common.OpenAuthData(tokenCopyContext(token), row.Envelope)
			if err != nil {
				return err
			}
		} else if token.Key != "" && !isTokenCredentialMarker(token.Key) {
			raw = token.Key
		} else if tx.Migrator().HasTable(&AppClientToken{}) {
			var binding AppClientToken
			err = tx.Where(map[string]any{"token_id": token.Id, "user_id": token.UserId, "subsite_id": token.SubsiteID, "credential_version": token.CredentialVersion}).First(&binding).Error
			if err == nil && strings.HasPrefix(binding.SecretBox, common.AuthDataSealedPrefix) {
				raw, err = common.OpenAuthData(binding.sealContext(), binding.SecretBox)
				if err != nil {
					return err
				}
			} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if raw == "" {
			if row.AuthFactor != "" && row.AuthFactor != "session" {
				var envelope TokenSecretEnvelope
				if common.Unmarshal([]byte(row.Envelope), &envelope) == nil && ValidateTokenSecretEnvelope(envelope) == nil {
					legacyEnvelope = &envelope
				}
			}
			return ErrTokenCopyUnavailable
		}
		if !hmac.Equal([]byte(TokenCredentialDigest(raw)), []byte(token.KeyHash)) {
			return ErrTokenCredentialChanged
		}
		if row.AuthFactor != "session" {
			return saveTokenCopy(tx, token, raw)
		}
		return nil
	})
	if err != nil {
		return "", legacyEnvelope, err
	}
	return raw, nil, nil
}
