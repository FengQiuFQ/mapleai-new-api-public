package model

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

var ErrChannelModelSyncConflict = errors.New("Channel model settings changed. Reload and try again.")

func channelModelSyncSettings(raw string) (dto.ChannelOtherSettings, error) {
	var settings dto.ChannelOtherSettings
	if raw != "" {
		if err := common.UnmarshalJsonStr(raw, &settings); err != nil {
			return settings, err
		}
	}
	return settings, nil
}

func sameChannelModelSyncState(before, current dto.ChannelOtherSettings) bool {
	return before.UpstreamModelUpdateCheckEnabled == current.UpstreamModelUpdateCheckEnabled &&
		before.UpstreamModelUpdateAutoSyncEnabled == current.UpstreamModelUpdateAutoSyncEnabled &&
		before.UpstreamModelUpdateLastCheckTime == current.UpstreamModelUpdateLastCheckTime &&
		slices.Equal(before.UpstreamModelUpdateIgnoredModels, current.UpstreamModelUpdateIgnoredModels) &&
		slices.Equal(before.UpstreamModelUpdateLastDetectedModels, current.UpstreamModelUpdateLastDetectedModels) &&
		slices.Equal(before.UpstreamModelUpdateLastRemovedModels, current.UpstreamModelUpdateLastRemovedModels) &&
		reflect.DeepEqual(before.AdvancedCustom, current.AdvancedCustom) &&
		bytes.Equal(before.PluginConfig, current.PluginConfig) &&
		reflect.DeepEqual(before.PluginRoutes, current.PluginRoutes)
}

// SaveChannelModelDiscovery compares the observed connection/model policy under
// the row lock. Only discovery-owned settings are merged into the current row;
// unrelated administrator edits and credentials are never written back.
func SaveChannelModelDiscovery(observed Channel, nextModels string, nextSettings dto.ChannelOtherSettings, updateModels bool) (*Channel, error) {
	return SaveChannelModelDiscoveryContext(context.Background(), observed, nextModels, nextSettings, updateModels)
}

func SaveChannelModelDiscoveryContext(ctx context.Context, observed Channel, nextModels string, nextSettings dto.ChannelOtherSettings, updateModels bool) (*Channel, error) {
	if observed.Id <= 0 || observed.SubsiteID != 0 {
		return nil, ErrChannelModelSyncConflict
	}
	beforeSettings, err := channelModelSyncSettings(observed.OtherSettings)
	if err != nil {
		return nil, err
	}
	var saved Channel
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Scopes(MainChannelScope).First(&saved, observed.Id).Error; err != nil {
			return err
		}
		currentSettings, err := channelModelSyncSettings(saved.OtherSettings)
		if err != nil {
			return err
		}
		if saved.Models != observed.Models || saved.Type != observed.Type || saved.Status != observed.Status ||
			saved.Key != observed.Key || saved.GetBaseURL() != observed.GetBaseURL() || saved.Other != observed.Other ||
			!reflect.DeepEqual(saved.ModelMapping, observed.ModelMapping) || !reflect.DeepEqual(saved.Setting, observed.Setting) ||
			!reflect.DeepEqual(saved.HeaderOverride, observed.HeaderOverride) || !sameChannelModelSyncState(beforeSettings, currentSettings) {
			return ErrChannelModelSyncConflict
		}
		currentSettings.UpstreamModelUpdateLastCheckTime = nextSettings.UpstreamModelUpdateLastCheckTime
		currentSettings.UpstreamModelUpdateLastDetectedModels = nextSettings.UpstreamModelUpdateLastDetectedModels
		currentSettings.UpstreamModelUpdateLastRemovedModels = nextSettings.UpstreamModelUpdateLastRemovedModels
		currentSettings.UpstreamModelUpdateIgnoredModels = nextSettings.UpstreamModelUpdateIgnoredModels
		saved.SetOtherSettings(currentSettings)
		updates := map[string]any{"settings": saved.OtherSettings}
		if updateModels {
			saved.Models = nextModels
			updates["models"] = saved.Models
		}
		if err := tx.Model(&saved).Scopes(MainChannelScope).Updates(updates).Error; err != nil {
			return err
		}
		if updateModels {
			return saved.UpdateAbilities(tx)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	BumpSyncTopic(SyncTopicChannels)
	return &saved, nil
}
