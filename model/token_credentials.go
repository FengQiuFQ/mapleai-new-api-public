package model

// Credential hash and browser-seal contracts are adapted from
// kiss-kedaya/sub2api 77003c18e57a67d0236a7d418f176df52feb1c98
// api_key_hash.go / api_key_secret.go. See NOTICE for attribution.
import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrTokenCredentialChanged = errors.New("API key changed; refresh before continuing")
	ErrTokenSecretMissing     = errors.New("No sealed API key is available")
	ErrTokenSecretInvalid     = errors.New("Invalid API key seal")
	ErrTokenSecretFactor      = errors.New("Use the verification method used to seal this API key")
)

const tokenCredentialMarker = "h:"
const tokenTeamHashDomain = "mapleai:team_key:v1:\x00\r\n" +
	"0000000000000000000000000000000000000000000000000000000000000000" +
	"0000000000000000000000000000000000000000000000000000000000000000"

func TokenCredentialDigest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func tokenScopedCredentialDigest(raw string, team bool) string {
	if team {
		return TokenCredentialDigest(tokenTeamHashDomain + raw)
	}
	return TokenCredentialDigest(raw)
}

func isTokenCredentialMarker(value string) bool {
	return strings.HasPrefix(value, tokenCredentialMarker)
}

// The legacy key column is an opaque cache identifier for new credentials.
// It is explicitly rejected by authentication, including when copied from DB.
func tokenCacheCredentialID(raw string) string {
	if isTokenCredentialMarker(raw) {
		return strings.TrimPrefix(raw, tokenCredentialMarker)
	}
	return TokenCredentialDigest(raw)
}

func PrepareTokenCredential(token *Token, raw string) error {
	if token == nil || raw == "" || len(raw) > 128 || isTokenCredentialMarker(raw) || strings.ContainsAny(raw, "\x00\r\n") {
		return ErrTokenSecretInvalid
	}
	token.KeyHash = tokenScopedCredentialDigest(raw, token.TeamID > 0)
	token.Key = tokenCredentialMarker + TokenCredentialDigest(raw)
	token.KeyPrefix, token.KeySuffix = "", ""
	if len(raw) >= 13 {
		token.KeyPrefix, token.KeySuffix = raw[:4], raw[len(raw)-4:]
	}
	if token.CredentialVersion < 1 {
		token.CredentialVersion = 1
	}
	return nil
}

type TokenSecretEnvelope struct {
	Version int            `json:"version"`
	KDF     TokenSecretKDF `json:"kdf"`
	Sealed  string         `json:"sealed"`
}

type TokenSecretKDF struct {
	Algo       string `json:"algo"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
}

// TokenSecret stores only the browser-created opaque seal. Neither the local
// seal password nor API key plaintext is sent to this persistence path.
type TokenSecret struct {
	TokenID           int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	UserID            int    `json:"-" gorm:"not null;index"`
	SubsiteID         int    `json:"-" gorm:"not null;default:0;index"`
	CredentialVersion int64  `json:"-" gorm:"not null"`
	Envelope          string `json:"-" gorm:"type:text;not null"`
	AuthFactor        string `json:"-" gorm:"type:varchar(16);not null"`
	CreatedTime       int64  `json:"-"`
	UpdatedTime       int64  `json:"-"`
}

func TokenCredentialMigrationModels() []any { return []any{&TokenSecret{}, &TokenCreationRequest{}} }

// Phase A is compatible with existing deployed credentials: hash all existing
// rows and retain the legacy plaintext until its owner claims or rotates it.
// Claim is a single-use, stepped-up transition that clears the legacy value.
// New keys and rotations never write plaintext. This migration is idempotent.
func MigrateTokenCredentials(db *gorm.DB) error {
	if err := db.AutoMigrate(&Token{}, &TokenSecret{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&TeamToken{}) {
			var bindings []TeamToken
			if err := tx.Find(&bindings).Error; err != nil {
				return err
			}
			for _, binding := range bindings {
				if err := tx.Unscoped().Model(&Token{}).Where("id = ? AND team_id = 0", binding.TokenID).Update("team_id", binding.TeamID).Error; err != nil {
					return err
				}
			}
		}
		var rows []Token
		return tx.Unscoped().Where("key_hash IS NULL OR key_hash = ''").FindInBatches(&rows, 200, func(batch *gorm.DB, _ int) error {
			for _, token := range rows {
				if token.Key == "" || isTokenCredentialMarker(token.Key) {
					continue
				}
				raw := token.Key
				if err := PrepareTokenCredential(&token, raw); err != nil {
					return err
				}
				if err := batch.Unscoped().Model(&Token{}).Where("id = ?", token.Id).Where(map[string]any{"key": raw}).Updates(map[string]any{"key_hash": token.KeyHash, "key_prefix": token.KeyPrefix, "key_suffix": token.KeySuffix, "credential_version": token.CredentialVersion}).Error; err != nil {
					return err
				}
			}
			return nil
		}).Error
	})
}

func ValidateTokenSecretEnvelope(envelope TokenSecretEnvelope) error {
	if envelope.Version != 1 || envelope.KDF.Algo != "PBKDF2-SHA256" || (envelope.KDF.Iterations != 310000 && envelope.KDF.Iterations != 600000) {
		return ErrTokenSecretInvalid
	}
	salt, err := base64.StdEncoding.DecodeString(envelope.KDF.Salt)
	if err != nil || len(salt) != 16 {
		return ErrTokenSecretInvalid
	}
	sealed, err := base64.StdEncoding.DecodeString(envelope.Sealed)
	if err != nil || len(sealed) < 32 || len(sealed) > 4096 {
		return ErrTokenSecretInvalid
	}
	return nil
}

func tokenSecretOwnedTx(tx *gorm.DB, userID, subsiteID, tokenID int, version int64, authorization *AuthFlowAuthorization) (*Token, error) {
	if authorization == nil || authorization.UserID != userID || authorization.SubsiteID != subsiteID {
		return nil, ErrAuthFlowInvalid
	}
	if err := ValidateAuthSessionWithTx(tx, authorization.AuthSessionIdentity); err != nil {
		return nil, err
	}
	return tokenCredentialOwnedTx(tx, userID, subsiteID, tokenID, version)
}

func tokenCredentialOwnedTx(tx *gorm.DB, userID, subsiteID, tokenID int, version int64) (*Token, error) {
	var token Token
	if err := lockForUpdate(tx).Where("id = ? AND user_id = ? AND subsite_id = ? AND team_id = 0", tokenID, userID, subsiteID).First(&token).Error; err != nil {
		return nil, err
	}
	if token.CredentialVersion != version {
		return nil, ErrTokenCredentialChanged
	}
	var bindings int64
	if err := tx.Model(&TeamToken{}).Where("token_id = ?", tokenID).Count(&bindings).Error; err != nil {
		return nil, err
	}
	if bindings != 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return &token, nil
}

func TokenSecretMetadata(tokens []*Token) error {
	ids := make([]int, 0, len(tokens))
	for _, token := range tokens {
		if token == nil {
			continue
		}
		token.LegacyKeyAvailable = token.Key != "" && !isTokenCredentialMarker(token.Key)
		ids = append(ids, token.Id)
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []TokenSecret
	if err := DB.Select("token_id", "credential_version", "auth_factor").Where("token_id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	presence := make(map[int]TokenSecret, len(rows))
	for _, row := range rows {
		presence[row.TokenID] = row
	}
	for _, token := range tokens {
		if token == nil {
			continue
		}
		if row, ok := presence[token.Id]; ok && row.CredentialVersion == token.CredentialVersion && row.AuthFactor != "session" {
			token.HasSealedSecret, token.SealAuthFactor = true, row.AuthFactor
		}
	}
	return nil
}

func GetTokenSecretMetadata(tokenID, userID, subsiteID int) (*Token, error) {
	token, err := GetTokenByIds(tokenID, userID)
	if err != nil {
		return nil, err
	}
	if token.SubsiteID != subsiteID || token.TeamID != 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := TokenSecretMetadata([]*Token{token}); err != nil {
		return nil, err
	}
	return token, nil
}

func ReadTokenSecret(userID, subsiteID, tokenID int, version int64, authorization *AuthFlowAuthorization) (*TokenSecretEnvelope, error) {
	var envelope TokenSecretEnvelope
	err := DB.Transaction(func(tx *gorm.DB) error {
		if _, err := tokenSecretOwnedTx(tx, userID, subsiteID, tokenID, version, authorization); err != nil {
			return err
		}
		var row TokenSecret
		if err := tx.Where("token_id = ? AND user_id = ? AND subsite_id = ? AND credential_version = ?", tokenID, userID, subsiteID, version).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTokenSecretMissing
			}
			return err
		}
		if row.AuthFactor != authorization.Method {
			if row.AuthFactor == "session" {
				return ErrTokenSecretMissing
			}
			return ErrTokenSecretFactor
		}
		if err := common.Unmarshal([]byte(row.Envelope), &envelope); err != nil {
			return ErrTokenSecretInvalid
		}
		return ValidateTokenSecretEnvelope(envelope)
	})
	return &envelope, err
}

func SaveTokenSecret(userID, subsiteID, tokenID int, version int64, envelope TokenSecretEnvelope, authorization *AuthFlowAuthorization) error {
	if err := ValidateTokenSecretEnvelope(envelope); err != nil {
		return err
	}
	if authorization == nil || authorization.Method != "password" && authorization.Method != "2fa" && authorization.Method != "passkey" && authorization.Method != "oauth" {
		return ErrTokenSecretFactor
	}
	encoded, err := common.Marshal(envelope)
	if err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if _, err := tokenSecretOwnedTx(tx, userID, subsiteID, tokenID, version, authorization); err != nil {
			return err
		}
		var previous TokenSecret
		err := tx.Where("token_id = ?", tokenID).First(&previous).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && previous.AuthFactor != "session" && previous.AuthFactor != authorization.Method {
			return ErrTokenSecretFactor
		}
		now := common.GetTimestamp()
		row := TokenSecret{TokenID: tokenID, UserID: userID, SubsiteID: subsiteID, CredentialVersion: version, Envelope: string(encoded), AuthFactor: authorization.Method, CreatedTime: now, UpdatedTime: now}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "token_id"}}, DoUpdates: clause.AssignmentColumns([]string{"user_id", "subsite_id", "credential_version", "envelope", "auth_factor", "updated_time"})}).Create(&row).Error
	})
}

func DeleteTokenSecret(userID, subsiteID, tokenID int, version int64, authorization *AuthFlowAuthorization) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if _, err := tokenSecretOwnedTx(tx, userID, subsiteID, tokenID, version, authorization); err != nil {
			return err
		}
		var row TokenSecret
		err := tx.Where("token_id = ?", tokenID).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if row.AuthFactor != authorization.Method {
			return ErrTokenSecretFactor
		}
		return tx.Delete(&row).Error
	})
}

func RotateTokenCredential(userID, subsiteID, tokenID int, version int64, raw string, authorization *AuthFlowAuthorization) (*Token, error) {
	var changed *Token
	err := DB.Transaction(func(tx *gorm.DB) error {
		token, err := tokenSecretOwnedTx(tx, userID, subsiteID, tokenID, version, authorization)
		if err != nil {
			return err
		}
		changed, err = rotateTokenCredentialTx(tx, token, raw)
		return err
	})
	return changed, err
}

func RotateTokenCredentialForIssuance(ctx context.Context, authorization *TokenCreateAuthorization, tokenID int, version int64, raw string) (*Token, error) {
	var changed *Token
	err := WithTokenCreateVerification(ctx, authorization, func(tx *gorm.DB) error {
		token, err := tokenCredentialOwnedTx(tx, authorization.Identity.UserID, authorization.Identity.SubsiteID, tokenID, version)
		if err != nil {
			return err
		}
		changed, err = rotateTokenCredentialTx(tx, token, raw)
		return err
	})
	return changed, err
}

func rotateTokenCredentialTx(tx *gorm.DB, token *Token, raw string) (*Token, error) {
	if err := invalidateTokenCacheForMutation(token.Key); err != nil {
		common.SysError("failed to fence token cache before credential rotation")
	}
	if err := PrepareTokenCredential(token, raw); err != nil {
		return nil, err
	}
	token.CredentialVersion++
	if err := tx.Model(token).Updates(map[string]any{"key": token.Key, "key_hash": token.KeyHash, "key_prefix": token.KeyPrefix, "key_suffix": token.KeySuffix, "credential_version": token.CredentialVersion}).Error; err != nil {
		return nil, err
	}
	if err := tx.Where("token_id = ?", token.Id).Delete(&TokenSecret{}).Error; err != nil {
		return nil, err
	}
	if err := saveTokenCopy(tx, token, raw); err != nil {
		return nil, err
	}
	return token, nil
}

func ClaimLegacyTokenCredential(userID, subsiteID, tokenID int, version int64, authorization *AuthFlowAuthorization) (string, error) {
	var raw string
	err := DB.Transaction(func(tx *gorm.DB) error {
		token, err := tokenSecretOwnedTx(tx, userID, subsiteID, tokenID, version, authorization)
		if err != nil {
			return err
		}
		if token.Key == "" || isTokenCredentialMarker(token.Key) {
			return ErrTokenSecretMissing
		}
		raw = token.Key
		if err := PrepareTokenCredential(token, raw); err != nil {
			return err
		}
		if err := saveTokenCopy(tx, token, raw); err != nil {
			return err
		}
		return tx.Model(token).Updates(map[string]any{"key": token.Key, "key_hash": token.KeyHash, "key_prefix": token.KeyPrefix, "key_suffix": token.KeySuffix, "credential_version": token.CredentialVersion}).Error
	})
	if err != nil {
		raw = ""
	}
	return raw, err
}
