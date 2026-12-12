package model

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// AppClientToken owns only credentials issued by the app ensure endpoint.
// Ordinary API key secrets and their client-created seals remain separate.
type AppClientToken struct {
	SubsiteID         int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	UserID            int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	DeviceHash        string `json:"-" gorm:"primaryKey;type:varchar(64)"`
	Group             string `json:"-" gorm:"primaryKey;type:varchar(64)"`
	TokenID           int    `json:"-" gorm:"not null;uniqueIndex"`
	CredentialVersion int64  `json:"-" gorm:"not null"`
	SecretBox         string `json:"-" gorm:"type:text;not null"`
}

type AppClientTokenResult struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Group      string `json:"group"`
	Status     int    `json:"status"`
	Key        string `json:"key,omitempty"`
	Created    bool   `json:"created"`
	RecoveryID string `json:"recovery_id,omitempty"`
	ReplacedID int    `json:"-"`
}

var (
	ErrAppClientTokenInactive = errors.New("This device's API key is inactive")
	ErrAppClientTokenDeleted  = errors.New("This device's API key was deleted")
	ErrAppClientRecoveryStale = errors.New("Device key binding changed; sync again")
)

func (b AppClientToken) sealContext() string {
	return fmt.Sprintf("app-client-token:%d:%d:%s:%s:%d:%d", b.SubsiteID, b.UserID, b.DeviceHash, b.Group, b.TokenID, b.CredentialVersion)
}

// Before a challenge only inspect metadata. The actual issuance repeats the
// check under the session, binding and token locks, including team ownership.
func (b *AppClientToken) lookup(tx *gorm.DB, forUpdate bool) (*Token, error) {
	bindings, tokens := tx.Omit("SecretBox"), tx.Select("id", "group", "credential_version", "status", "deleted_at", "expired_time", "unlimited_quota", "remain_quota")
	if forUpdate {
		bindings, tokens = lockForUpdate(tx), lockForUpdate(tx)
	}
	err := bindings.Where("subsite_id = ? AND user_id = ? AND device_hash = ?", b.SubsiteID, b.UserID, b.DeviceHash).
		Where(map[string]any{"group": b.Group}).First(b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var token Token
	if err := tokens.Unscoped().Where("id = ? AND user_id = ? AND subsite_id = ? AND team_id = 0", b.TokenID, b.UserID, b.SubsiteID).First(&token).Error; err != nil {
		return nil, err
	}
	var teamBindings int64
	if err := tx.Model(&TeamToken{}).Where("token_id = ?", token.Id).Count(&teamBindings).Error; err != nil {
		return nil, err
	}
	if teamBindings != 0 {
		return nil, ErrTeamForbidden
	}
	return &token, nil
}

func (b AppClientToken) status(token *Token) (*AppClientTokenResult, error) {
	if token == nil {
		return nil, nil
	}
	result := &AppClientTokenResult{ID: token.Id, Name: token.Name, Group: b.Group, Status: token.Status}
	if token.Status == common.TokenStatusEnabled {
		if token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() {
			result.Status = common.TokenStatusExpired
		} else if !token.UnlimitedQuota && token.RemainQuota <= 0 {
			result.Status = common.TokenStatusExhausted
		}
	}
	if result.Status != common.TokenStatusEnabled {
		return result, ErrAppClientTokenInactive
	}
	if !token.DeletedAt.Valid && token.Group == b.Group && token.CredentialVersion == b.CredentialVersion {
		return result, nil
	}
	// A compare-and-swap marker, not a credential. The proof covers the exact
	// recovery request and becomes stale if the original key changes again.
	result.RecoveryID = common.GenerateHMAC(fmt.Sprintf("app-recovery-v1:%q:%q:%d:%t", b.sealContext(), token.Group, token.CredentialVersion, token.DeletedAt.Valid))
	if token.DeletedAt.Valid {
		result.Status = common.TokenStatusDisabled
		return result, ErrAppClientTokenDeleted
	}
	return result, ErrTokenCredentialChanged
}

func InspectAppClientToken(ctx context.Context, userID, subsiteID int, deviceID, group string) (*AppClientTokenResult, error) {
	b := AppClientToken{SubsiteID: subsiteID, UserID: userID, DeviceHash: TokenCredentialDigest(deviceID), Group: group}
	token, err := b.lookup(DB.WithContext(ctx), false)
	if err != nil {
		return nil, err
	}
	return b.status(token)
}

// WithTokenCreateVerification holds the user/session locks and consumes the
// proof in the same transaction as both creation and binding replacement.
func EnsureAppClientToken(tx *gorm.DB, candidate *Token, deviceID, recoveryID string, maxTokens int) (*AppClientTokenResult, error) {
	if tx == nil || candidate == nil || candidate.UserId <= 0 || candidate.TeamID != 0 || deviceID == "" {
		return nil, ErrTokenSecretInvalid
	}
	b := AppClientToken{SubsiteID: candidate.SubsiteID, UserID: candidate.UserId, DeviceHash: TokenCredentialDigest(deviceID), Group: candidate.Group}
	token, err := b.lookup(tx, true)
	if err != nil {
		return nil, err
	}
	result, err := b.status(token)
	if recoveryID != "" {
		if result == nil || !hmac.Equal([]byte(recoveryID), []byte(result.RecoveryID)) {
			return nil, ErrAppClientRecoveryStale
		}
	} else if err != nil {
		return result, err
	} else if token != nil {
		if !strings.HasPrefix(b.SecretBox, common.AuthDataSealedPrefix) {
			return nil, common.ErrAuthDataKey
		}
		raw, err := common.OpenAuthData(b.sealContext(), b.SecretBox)
		if err != nil {
			return nil, err
		}
		if TokenCredentialDigest(raw) != token.KeyHash {
			return nil, ErrTokenCredentialChanged
		}
		result.Key = "sk-" + strings.TrimPrefix(raw, "sk-")
		return result, nil
	}
	previousID := b.TokenID
	raw, err := common.GenerateKey()
	if err != nil {
		return nil, err
	}
	token, _, err = IssueTokenWithReceipt(tx, candidate, "", "", raw, maxTokens)
	if err != nil {
		return nil, err
	}
	b.TokenID, b.CredentialVersion = token.Id, token.CredentialVersion
	b.SecretBox, err = common.SealAuthData(b.sealContext(), raw)
	if err != nil {
		return nil, err
	}
	if previousID == 0 {
		if err := tx.Create(&b).Error; err != nil {
			return nil, err
		}
	} else {
		updated := tx.Model(&b).Where("token_id = ?", previousID).Select("TokenID", "CredentialVersion", "SecretBox").Updates(&b)
		if updated.Error != nil {
			return nil, updated.Error
		}
		if updated.RowsAffected != 1 {
			return nil, ErrAppClientRecoveryStale
		}
	}
	return &AppClientTokenResult{ID: token.Id, Name: token.Name, Group: token.Group, Status: token.Status, Key: "sk-" + strings.TrimPrefix(raw, "sk-"), Created: true, ReplacedID: previousID}, nil
}

type AppClientUsageTotals struct {
	Quota            int64 `json:"quota"`
	Requests         int64 `json:"requests"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
}

type AppClientUsageBucket struct {
	Key string `json:"key" gorm:"column:bucket_key"`
	AppClientUsageTotals
}

type AppClientUsageSummary struct {
	AppClientUsageTotals
	Buckets []AppClientUsageBucket `json:"buckets"`
}

// Dates are local calendar boundaries. CASE uses their UTC instants so every
// log backend has identical timezone and DST behavior without SQL date casts.
func GetAppClientUsage(ctx context.Context, userID, subsiteID int, start, end time.Time, groupBy string) (*AppClientUsageSummary, error) {
	if userID <= 0 || !start.Before(end) || (groupBy != "day" && groupBy != "model") {
		return nil, errors.New("Invalid usage range")
	}
	query := LOG_DB.WithContext(ctx).Model(&Log{}).Where("user_id = ? AND subsite_id = ? AND type = ? AND created_at >= ? AND created_at < ?", userID, subsiteID, LogTypeConsume, start.Unix(), end.Unix())
	bucket := "model_name"
	var args []any
	if groupBy == "day" {
		var expression strings.Builder
		expression.WriteString("CASE")
		for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
			expression.WriteString(" WHEN created_at < ? THEN ?")
			args = append(args, day.AddDate(0, 0, 1).Unix(), day.Format("2006-01-02"))
		}
		expression.WriteString(" END")
		bucket = expression.String()
	}
	result := &AppClientUsageSummary{Buckets: []AppClientUsageBucket{}}
	if err := query.Select(bucket+" AS bucket_key, COALESCE(SUM(quota), 0) AS quota, COUNT(*) AS requests, COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, COALESCE(SUM(completion_tokens), 0) AS completion_tokens", args...).
		Group("bucket_key").Order("bucket_key").Scan(&result.Buckets).Error; err != nil {
		return nil, err
	}
	for _, row := range result.Buckets {
		result.Quota += row.Quota
		result.Requests += row.Requests
		result.PromptTokens += row.PromptTokens
		result.CompletionTokens += row.CompletionTokens
	}
	return result, nil
}
