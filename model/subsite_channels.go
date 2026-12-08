package model

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

const (
	SubsiteFundingModeBalanceOnly = "balance_only"
	SubsiteFundingModeBonusOnly   = "bonus_only"
)

// GetFundingMode keeps channels created before funding isolation on their
// existing cash-balance path. Invalid stored values are returned unchanged so
// billing rejects them instead of silently selecting a different wallet.
func (channel *Channel) GetFundingMode() string {
	if channel.SubsiteFundingMode == "" {
		return SubsiteFundingModeBalanceOnly
	}
	return channel.SubsiteFundingMode
}

func normalizeSubsiteChannelFundingMode(channel *Channel) error {
	mode := strings.TrimSpace(channel.GetFundingMode())
	if mode != SubsiteFundingModeBalanceOnly && mode != SubsiteFundingModeBonusOnly {
		return ErrSubsiteInvalid
	}
	channel.SubsiteFundingMode = mode
	return nil
}

// All owner channel operations re-read the actor and active ownership from the
// database. A dashboard role or caller-supplied subsite_id never grants access.
func ListSubsiteChannels(ctx context.Context, siteID, actorID, offset, limit int) ([]Channel, int64, error) {
	rows := []Channel{}
	var total int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		query := tx.Model(&Channel{}).Where("subsite_id = ?", siteID)
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order("id desc").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&rows).Error
	})
	return rows, total, err
}

func GetSubsiteChannel(ctx context.Context, siteID, actorID, channelID int) (*Channel, error) {
	var row Channel
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		return tx.Where("id = ? AND subsite_id = ?", channelID, siteID).First(&row).Error
	})
	return &row, err
}

func CreateSubsiteChannel(ctx context.Context, siteID, actorID int, input Channel, publicName string) (*Channel, error) {
	input.Id, input.SubsiteID, input.Group = 0, siteID, ""
	if err := normalizeSubsiteChannelFundingMode(&input); err != nil {
		return nil, err
	}
	desiredStatus := input.Status
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		if err := tx.Create(&input).Error; err != nil {
			return err
		}
		// GORM's legacy status default is enabled. Restore the explicit status
		// before publishing abilities or committing this new self-operated row.
		input.Status = desiredStatus
		input.Group = fmt.Sprintf("s%d:ch-%d", siteID, input.Id)
		if err := tx.Model(&input).Updates(map[string]any{"group": input.Group, "status": desiredStatus}).Error; err != nil {
			return err
		}
		group := SubsiteGroupConfig{SubsiteID: siteID, Route: input.Group, Enabled: false, DisplayName: publicName, RateMultiplier: 1}
		if err := tx.Create(&group).Error; err != nil {
			return err
		}
		if err := input.UpdateAbilities(tx); err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.channel.create", "channel", fmt.Sprint(input.Id), "Self-operated channel created")
	})
	if err != nil {
		return nil, err
	}
	BumpSyncTopic(SyncTopicChannels)
	return &input, nil
}

// mutate sees the locked current row, so an omitted key never writes a stale
// credential over a concurrent update. Scope and route remain server-owned.
func UpdateSubsiteChannel(ctx context.Context, siteID, actorID, channelID int, publicName *string, mutate func(*Channel) error) (*Channel, error) {
	var row Channel
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", channelID, siteID).First(&row).Error; err != nil {
			return err
		}
		route := row.Group
		if err := mutate(&row); err != nil {
			return err
		}
		if err := normalizeSubsiteChannelFundingMode(&row); err != nil {
			return err
		}
		row.Id, row.SubsiteID, row.Group = channelID, siteID, route
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		if publicName != nil {
			if err := tx.Model(&SubsiteGroupConfig{}).Where("subsite_id = ? AND route = ?", siteID, route).Update("display_name", *publicName).Error; err != nil {
				return err
			}
		}
		if err := row.UpdateAbilities(tx); err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.channel.update", "channel", fmt.Sprint(channelID), "Self-operated channel updated")
	})
	if err != nil {
		return nil, err
	}
	BumpSyncTopic(SyncTopicChannels)
	return &row, nil
}

func DeleteSubsiteChannel(ctx context.Context, siteID, actorID, channelID int) error {
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		var row Channel
		if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", channelID, siteID).First(&row).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ? AND subsite_id = ?", channelID, siteID).Delete(&Channel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("channel_id = ?", channelID).Delete(&Ability{}).Error; err != nil {
			return err
		}
		if err := tx.Where("subsite_id = ? AND route = ?", siteID, row.Group).Delete(&SubsiteGroupConfig{}).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.channel.delete", "channel", fmt.Sprint(channelID), "Self-operated channel deleted")
	})
	if err == nil {
		BumpSyncTopic(SyncTopicChannels)
	}
	return err
}
