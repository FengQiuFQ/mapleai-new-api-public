package model

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	AppShareMaxBodyBytes = 1 << 20
	AppShareMaxSaved     = 100
	AppShareMinuteLimit  = 10
)

var (
	ErrAppShareInput      = errors.New("Invalid conversation share")
	ErrAppShareLimit      = errors.New("Too many conversation shares; try again in one minute")
	ErrAppShareCountLimit = errors.New("Remove an existing conversation share before creating another")
)

type AppShareMessage struct {
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"created_at"`
}

type AppShareInput struct {
	Title     string            `json:"title"`
	Format    string            `json:"format"`
	Messages  []AppShareMessage `json:"messages"`
	ExpiresIn int64             `json:"expires_in"`
}

// Content is stored as JSON on each supported database. Only explicitly shared
// user/assistant text is accepted; no account or attachment data is inferred.
type AppShare struct {
	ID        string   `json:"id" gorm:"type:varchar(48);primaryKey"`
	SubsiteID int      `json:"-" gorm:"not null;index:idx_app_share_owner,priority:1"`
	UserID    int      `json:"-" gorm:"not null;index:idx_app_share_owner,priority:2"`
	Title     string   `json:"title" gorm:"type:varchar(200);not null"`
	Format    string   `json:"format" gorm:"type:varchar(32);not null"`
	Messages  LongText `json:"-" gorm:"not null"`
	CreatedAt int64    `json:"created_at" gorm:"not null;index:idx_app_share_owner,priority:3"`
	ExpiresAt int64    `json:"expires_at" gorm:"not null"`
	RevokedAt int64    `json:"-" gorm:"not null"`
	Views     int64    `json:"views" gorm:"not null;default:0"`
}

func AppContentMigrationModels() []any { return []any{&AppShare{}, &AppReleaseSetting{}} }

func validAppShareID(id string) bool {
	if len(id) != 34 || !strings.HasPrefix(id, "s_") {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(id[2:])
	return err == nil && len(decoded) == 24
}

func validateAppShare(input AppShareInput) (string, error) {
	if strings.TrimSpace(input.Title) == "" || !utf8.ValidString(input.Title) || utf8.RuneCountInString(input.Title) > 200 || input.Format != "maple_chat_v1" || len(input.Messages) == 0 || len(input.Messages) > 2000 {
		return "", ErrAppShareInput
	}
	switch input.ExpiresIn {
	case 0, 86400, 604800, 2592000:
	default:
		return "", ErrAppShareInput
	}
	for _, message := range input.Messages {
		if message.Role != "user" && message.Role != "assistant" || !utf8.ValidString(message.Content) || message.Content == "" || message.CreatedAt < 0 {
			return "", ErrAppShareInput
		}
	}
	encoded, err := common.Marshal(input.Messages)
	if err != nil || len(encoded) > AppShareMaxBodyBytes {
		return "", ErrAppShareInput
	}
	return string(encoded), nil
}

func CreateAppShare(ctx context.Context, tenantID, userID int, input AppShareInput) (*AppShare, error) {
	content, err := validateAppShare(input)
	if err != nil || tenantID < 0 || userID <= 0 {
		return nil, ErrAppShareInput
	}
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	row := AppShare{ID: "s_" + base64.RawURLEncoding.EncodeToString(random), SubsiteID: tenantID, UserID: userID, Title: strings.TrimSpace(input.Title), Format: input.Format, Messages: LongText(content)}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Take the SQLite writer lock before reading quota. Other dialects use
		// the same owner row as a cross-node serialization point.
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Model(&User{}).Where("id = ?", userID).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		var owner User
		if err := lockForUpdate(tx).Select("id", "subsite_id", "status").Where("id = ? AND subsite_id = ? AND status = ?", userID, tenantID, common.UserStatusEnabled).First(&owner).Error; err != nil {
			return err
		}
		now := common.GetTimestamp()
		row.CreatedAt = now
		if input.ExpiresIn > 0 {
			row.ExpiresAt = now + input.ExpiresIn
		}
		owned := func() *gorm.DB {
			return tx.Model(&AppShare{}).Where("user_id = ? AND subsite_id = ?", userID, tenantID)
		}
		var recent, saved int64
		if err := owned().Where("created_at > ?", now-60).Count(&recent).Error; err != nil {
			return err
		}
		if err := owned().Where("revoked_at = 0").Count(&saved).Error; err != nil {
			return err
		}
		if recent >= AppShareMinuteLimit {
			return ErrAppShareLimit
		}
		if saved >= AppShareMaxSaved {
			return ErrAppShareCountLimit
		}
		// Keep short-lived tombstones for durable frequency accounting, then
		// remove revoked metadata. Expired bodies are released on next creation.
		if err := owned().Where("revoked_at > 0 AND created_at <= ?", now-60).Delete(&AppShare{}).Error; err != nil {
			return err
		}
		if err := owned().Where("expires_at > 0 AND expires_at <= ?", now).UpdateColumn("messages", "[]").Error; err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func ListAppShares(ctx context.Context, tenantID, userID int) ([]AppShare, error) {
	rows := make([]AppShare, 0)
	err := DB.WithContext(ctx).Omit("messages").Where("subsite_id = ? AND user_id = ? AND revoked_at = 0", tenantID, userID).Order("created_at DESC, id DESC").Limit(AppShareMaxSaved + 100).Find(&rows).Error
	return rows, err
}

func RevokeAppShare(ctx context.Context, tenantID, userID int, id string) error {
	if !validAppShareID(id) {
		return gorm.ErrRecordNotFound
	}
	result := DB.WithContext(ctx).Model(&AppShare{}).Where("id = ? AND subsite_id = ? AND user_id = ? AND revoked_at = 0", id, tenantID, userID).Updates(map[string]any{"revoked_at": common.GetTimestamp(), "messages": "[]"})
	if result.Error == nil && result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func ReadPublicAppShare(ctx context.Context, tenantID int, id string) (*AppShare, []AppShareMessage, error) {
	if !validAppShareID(id) {
		return nil, nil, gorm.ErrRecordNotFound
	}
	now := common.GetTimestamp()
	active := func() *gorm.DB {
		return DB.WithContext(ctx).Model(&AppShare{}).Where("id = ? AND subsite_id = ? AND revoked_at = 0 AND (expires_at = 0 OR expires_at > ?)", id, tenantID, now)
	}
	var row AppShare
	if err := active().First(&row).Error; err != nil {
		return nil, nil, err
	}
	result := active().UpdateColumn("views", gorm.Expr("views + 1"))
	if result.Error != nil {
		return nil, nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, nil, gorm.ErrRecordNotFound
	}
	var messages []AppShareMessage
	if err := common.Unmarshal([]byte(row.Messages), &messages); err != nil {
		return nil, nil, err
	}
	return &row, messages, nil
}
