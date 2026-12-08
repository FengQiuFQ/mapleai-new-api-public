package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrChannelCopyConflict = errors.New("channel copy operation was already used with different parameters")

// ChannelCopyReceipt contains only operation identity and the resulting ID.
// Retrying a lost response never copies credentials into a second channel.
type ChannelCopyReceipt struct {
	ID        string `gorm:"primaryKey;type:varchar(64)"`
	Digest    string `gorm:"not null;type:varchar(64)"`
	ChannelID int    `gorm:"not null"`
	CreatedAt int64  `gorm:"not null;index"`
}

func ChannelOperationsMigrationModels() []any { return []any{&ChannelCopyReceipt{}} }

// CopyMainChannel commits the clone, abilities and receipt in one transaction.
// prepare runs against the current locked source and may remove plugin secrets.
func CopyMainChannel(ctx context.Context, actorID, sourceID int, operation, suffix string, resetBalance bool, prepare func(*Channel) error) (int, error) {
	identity := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s", actorID, operation))
	payload := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%t", sourceID, suffix, resetBalance))
	receipt := ChannelCopyReceipt{ID: hex.EncodeToString(identity[:]), Digest: hex.EncodeToString(payload[:]), CreatedAt: common.GetTimestamp()}
	created := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt).Error; err != nil {
			return err
		}
		var current ChannelCopyReceipt
		if err := lockForUpdate(tx).First(&current, "id = ?", receipt.ID).Error; err != nil {
			return err
		}
		if current.Digest != receipt.Digest {
			return ErrChannelCopyConflict
		}
		if current.ChannelID != 0 {
			receipt.ChannelID = current.ChannelID
			return nil
		}
		var clone Channel
		if err := lockForUpdate(tx).Scopes(MainChannelScope).First(&clone, sourceID).Error; err != nil {
			return err
		}
		clone.Id, clone.SubsiteID = 0, 0
		clone.CreatedTime, clone.TestTime, clone.ResponseTime = common.GetTimestamp(), 0, 0
		clone.Name += suffix
		if resetBalance {
			clone.Balance, clone.UsedQuota = 0, 0
		}
		if prepare != nil {
			if err := prepare(&clone); err != nil {
				return err
			}
		}
		if err := tx.Create(&clone).Error; err != nil {
			return err
		}
		if err := clone.AddAbilities(tx); err != nil {
			return err
		}
		receipt.ChannelID = clone.Id
		if err := tx.Model(&current).Update("channel_id", clone.Id).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	if err == nil && created {
		BumpSyncTopic(SyncTopicChannels)
	}
	return receipt.ChannelID, err
}
