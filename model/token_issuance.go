package model

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Only metadata survives a retried create. Plaintext exists solely in the first
// request's memory and is never written to the idempotency journal.
type TokenCreationRequest struct {
	ID          string `gorm:"type:varchar(64);primaryKey"`
	UserID      int    `gorm:"not null;index"`
	SubsiteID   int    `gorm:"not null;default:0;index"`
	TokenID     int    `gorm:"not null;index"`
	GrantDigest string `gorm:"type:varchar(64);not null"`
	CreatedTime int64  `gorm:"not null"`
}

var (
	ErrTokenCreationConflict = errors.New("This API key creation request was already used for different settings")
	ErrTokenCreationLimit    = errors.New("Maximum number of API keys reached")
)

func ValidateTokenCreationRequestID(value string) bool {
	if len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func IssueTokenWithReceipt(tx *gorm.DB, token *Token, requestID, digest, raw string, maxTokens int) (*Token, bool, error) {
	if tx == nil || token == nil || token.UserId <= 0 || !ValidateTokenCreationRequestID(requestID) {
		return nil, false, ErrTokenSecretInvalid
	}
	var receipt TokenCreationRequest
	if requestID != "" {
		receipt.ID = common.GenerateHMACWithKey([]byte("token-create-v1:"+common.SessionSecret), strings.Join([]string{strconv.Itoa(token.UserId), strconv.Itoa(token.SubsiteID), requestID}, ":"))
		err := tx.First(&receipt, "id = ?", receipt.ID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, err
		}
		if err == nil {
			if receipt.UserID != token.UserId || receipt.SubsiteID != token.SubsiteID || receipt.GrantDigest != digest {
				return nil, false, ErrTokenCreationConflict
			}
			var existing Token
			if err := tx.Where("id = ? AND user_id = ? AND subsite_id = ? AND team_id = 0", receipt.TokenID, token.UserId, token.SubsiteID).First(&existing).Error; err != nil {
				return nil, false, ErrTokenCredentialChanged
			}
			return &existing, true, nil
		}
	}
	var count int64
	if err := tx.Model(&Token{}).Where("user_id = ? AND team_id = 0", token.UserId).Count(&count).Error; err != nil {
		return nil, false, err
	}
	if count >= int64(maxTokens) {
		return nil, false, ErrTokenCreationLimit
	}
	if err := PrepareTokenCredential(token, raw); err != nil {
		return nil, false, err
	}
	if err := tx.Create(token).Error; err != nil {
		return nil, false, err
	}
	if err := saveTokenCopy(tx, token, raw); err != nil {
		return nil, false, err
	}
	if requestID != "" {
		receipt.UserID, receipt.SubsiteID, receipt.TokenID, receipt.GrantDigest, receipt.CreatedTime = token.UserId, token.SubsiteID, token.Id, digest, common.GetTimestamp()
		if err := tx.Create(&receipt).Error; err != nil {
			return nil, false, err
		}
	}
	return token, false, nil
}

func ValidateCustomTokenKey(raw string) bool {
	if len(raw) < 16 || len(raw) > 128 || strings.HasPrefix(raw, "h:") {
		return false
	}
	for _, r := range raw {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	value := strings.TrimPrefix(raw, "sk-")
	differencesAllowed := 0
	if len(value) >= 32 {
		differencesAllowed = 2
	}
	for period := 1; period <= min(16, len(value)/3); period++ {
		differences := 0
		for i := period; i < len(value); i++ {
			if value[i] != value[i-period] {
				differences++
				if differences > differencesAllowed {
					break
				}
			}
		}
		if differences <= differencesAllowed {
			return false
		}
	}
	return true
}
