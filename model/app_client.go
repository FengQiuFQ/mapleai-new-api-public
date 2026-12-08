package model

import (
	"context"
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
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Group   string `json:"group"`
	Status  int    `json:"status"`
	Key     string `json:"key,omitempty"`
	Created bool   `json:"created"`
}

var ErrAppClientTokenInactive = errors.New("This device's API key is disabled, expired, exhausted or deleted")

// EnsureAppClientToken runs inside WithTokenCreateVerification, which holds the
// authoritative user/session locks through issuance and enforces its policy.
func EnsureAppClientToken(tx *gorm.DB, candidate *Token, deviceID string, maxTokens int) (*AppClientTokenResult, error) {
	if tx == nil || candidate == nil || candidate.UserId <= 0 || candidate.TeamID != 0 || deviceID == "" {
		return nil, ErrTokenSecretInvalid
	}
	binding := AppClientToken{SubsiteID: candidate.SubsiteID, UserID: candidate.UserId, DeviceHash: TokenCredentialDigest(deviceID), Group: candidate.Group}
	err := tx.Where("subsite_id = ? AND user_id = ? AND device_hash = ?", binding.SubsiteID, binding.UserID, binding.DeviceHash).
		Where(map[string]any{"group": binding.Group}).First(&binding).Error
	created := false
	var token *Token
	var raw string
	if errors.Is(err, gorm.ErrRecordNotFound) {
		raw, err = common.GenerateKey()
		if err != nil {
			return nil, err
		}
		token, _, err = IssueTokenWithReceipt(tx, candidate, "", "", raw, maxTokens)
		if err != nil {
			return nil, err
		}
		binding.TokenID, binding.CredentialVersion = token.Id, token.CredentialVersion
		binding.SecretBox, err = common.SealAuthData(fmt.Sprintf("app-client-token:%d:%d:%s:%s:%d:%d", binding.SubsiteID, binding.UserID, binding.DeviceHash, binding.Group, binding.TokenID, binding.CredentialVersion), raw)
		if err != nil {
			return nil, err
		}
		if err := tx.Create(&binding).Error; err != nil {
			return nil, err
		}
		created = true
	} else if err != nil {
		return nil, err
	} else {
		token = &Token{}
		if err := lockForUpdate(tx).Unscoped().Where("id = ? AND user_id = ? AND subsite_id = ? AND team_id = 0", binding.TokenID, binding.UserID, binding.SubsiteID).First(token).Error; err != nil {
			return nil, err
		}
		if token.Group != binding.Group || token.CredentialVersion != binding.CredentialVersion {
			return nil, ErrTokenCredentialChanged
		}
		var teamBindings int64
		if err := tx.Model(&TeamToken{}).Where("token_id = ?", token.Id).Count(&teamBindings).Error; err != nil {
			return nil, err
		}
		if teamBindings != 0 {
			return nil, ErrTeamForbidden
		}
	}
	result := &AppClientTokenResult{ID: token.Id, Name: token.Name, Group: token.Group, Status: token.Status, Created: created}
	if token.DeletedAt.Valid {
		result.Status = common.TokenStatusDisabled
	} else if token.Status == common.TokenStatusEnabled {
		if token.ExpiredTime != -1 && token.ExpiredTime < common.GetTimestamp() {
			result.Status = common.TokenStatusExpired
		} else if !token.UnlimitedQuota && token.RemainQuota <= 0 {
			result.Status = common.TokenStatusExhausted
		}
	}
	if result.Status != common.TokenStatusEnabled {
		return result, ErrAppClientTokenInactive
	}
	if !strings.HasPrefix(binding.SecretBox, common.AuthDataSealedPrefix) {
		return nil, common.ErrAuthDataKey
	}
	raw, err = common.OpenAuthData(fmt.Sprintf("app-client-token:%d:%d:%s:%s:%d:%d", binding.SubsiteID, binding.UserID, binding.DeviceHash, binding.Group, binding.TokenID, binding.CredentialVersion), binding.SecretBox)
	if err != nil {
		return nil, err
	}
	if TokenCredentialDigest(raw) != token.KeyHash {
		return nil, ErrTokenCredentialChanged
	}
	result.Key = "sk-" + strings.TrimPrefix(raw, "sk-")
	return result, nil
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
