package model

import (
	"context"
	"errors"
	"reflect"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"gorm.io/gorm"
)

var ErrChannelBalanceChanged = errors.New("channel balance credentials changed; refresh before retrying")

// StoreObservedChannelBalanceDetail rejects observations from an old credential
// or route and commits the detail and amount in the same database transaction.
func StoreObservedChannelBalanceDetail(ctx context.Context, observed *Channel, update func(stored *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64)) (*ChannelBalanceDetail, error) {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		lock := sqliteChannelKeyLock(observed.Id)
		lock.Lock()
		defer lock.Unlock()
	}
	var detail *ChannelBalanceDetail
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current Channel
		if err := lockForUpdate(tx).First(&current, observed.Id).Error; err != nil {
			return err
		}
		if current.SubsiteID != observed.SubsiteID || current.Type != observed.Type || current.Key != observed.Key ||
			current.GetBaseURL() != observed.GetBaseURL() || current.Other != observed.Other ||
			current.OtherSettings != observed.OtherSettings || !reflect.DeepEqual(current.Setting, observed.Setting) ||
			!reflect.DeepEqual(current.HeaderOverride, observed.HeaderOverride) ||
			current.ChannelInfo.IsMultiKey != observed.ChannelInfo.IsMultiKey ||
			current.ChannelInfo.MultiKeySize != observed.ChannelInfo.MultiKeySize ||
			current.ChannelInfo.MultiKeyMode != observed.ChannelInfo.MultiKeyMode ||
			!reflect.DeepEqual(current.ChannelInfo.MultiKeyStatusList, observed.ChannelInfo.MultiKeyStatusList) {
			return ErrChannelBalanceChanged
		}
		var balance *float64
		detail, balance = update(current.GetBalanceDetail())
		if detail == nil {
			return nil
		}
		if detail.Windows == nil {
			detail.Windows = []jsplugin.BalanceWindow{}
		}
		info := current.GetOtherInfo()
		info[channelBalanceDetailKey] = detail
		current.SetOtherInfo(info)
		updates := map[string]any{"other_info": current.OtherInfo}
		if detail.Error == "" {
			updates["balance_updated_time"] = common.GetTimestamp()
		}
		if balance != nil {
			updates["balance"] = *balance
		}
		return tx.Model(&current).Updates(updates).Error
	})
	return detail, err
}

// channelBalanceDetailKey is the other_info member of the last balance query.
const channelBalanceDetailKey = "balance_detail"

// ChannelBalanceDetail is the last balance query of a channel, kept in
// other_info: the result in its own currency, the last failure, and for a
// multi-key plugin channel the result of each key by its 0-based index.
type ChannelBalanceDetail struct {
	jsplugin.BalanceResult
	Error string                          `json:"error,omitempty"`
	Keys  map[string]ChannelBalanceDetail `json:"keys,omitempty"`
}

// GetBalanceDetail returns the channel's last balance query, nil before the
// first one.
func (channel *Channel) GetBalanceDetail() *ChannelBalanceDetail {
	value, ok := channel.GetOtherInfo()[channelBalanceDetailKey]
	if !ok || value == nil {
		return nil
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return nil
	}
	var detail ChannelBalanceDetail
	if err = common.Unmarshal(encoded, &detail); err != nil {
		return nil
	}
	return &detail
}

// UpdateChannelBalanceDetail stores a balance query of a channel. update gets
// the stored detail, nil before the first query, and returns the detail to
// store, or nil to store nothing, and the new USD balance, if any. When
// another writer changes other_info between the read and the write, on any
// node, update runs again on the newer detail (see UpdateChannelOtherInfo).
// The update time moves when the stored detail has no error, so it is the
// time of the last query that returned a balance.
func UpdateChannelBalanceDetail(channelID int, update func(stored *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64)) (*ChannelBalanceDetail, error) {
	var detail *ChannelBalanceDetail
	_, err := UpdateChannelOtherInfo(channelID, func(channel *Channel) (map[string]any, error) {
		var balance *float64
		detail, balance = update(channel.GetBalanceDetail())
		if detail == nil {
			return nil, nil
		}
		if detail.Windows == nil {
			detail.Windows = []jsplugin.BalanceWindow{}
		}
		info := channel.GetOtherInfo()
		info[channelBalanceDetailKey] = detail
		channel.SetOtherInfo(info)
		updates := map[string]any{}
		if detail.Error == "" {
			updates["balance_updated_time"] = common.GetTimestamp()
		}
		if balance != nil {
			updates["balance"] = *balance
		}
		return updates, nil
	})
	return detail, err
}
