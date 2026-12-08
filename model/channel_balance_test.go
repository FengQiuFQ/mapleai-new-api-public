package model

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObservedChannelBalanceDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			require.NoError(t, db.AutoMigrate(&Channel{}))
			channel := &Channel{Name: "balance observation", Key: "original-credential", Type: 1, Balance: 7, BalanceUpdatedTime: 91}
			require.NoError(t, db.Create(channel).Error)
			write := func(stored *ChannelBalanceDetail) (*ChannelBalanceDetail, *float64) {
				balance := 13.0
				return &ChannelBalanceDetail{BalanceResult: jsplugin.BalanceResult{Amount: &balance, Currency: "USD"}}, &balance
			}
			cancelled, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := StoreObservedChannelBalanceDetail(cancelled, channel, write)
			require.ErrorIs(t, err, context.Canceled)
			var stored Channel
			require.NoError(t, db.First(&stored, channel.Id).Error)
			assert.EqualValues(t, 7, stored.Balance)
			assert.EqualValues(t, 91, stored.BalanceUpdatedTime)
			assert.Nil(t, stored.GetBalanceDetail())

			current := *channel
			current.ChannelInfo.MultiKeyPollingIndex = 8
			require.NoError(t, db.Model(&current).Update("channel_info", current.ChannelInfo).Error)
			_, err = StoreObservedChannelBalanceDetail(context.Background(), channel, write)
			require.NoError(t, err, "a live polling cursor is not a credential change")
			require.NoError(t, db.First(&stored, channel.Id).Error)
			assert.EqualValues(t, 13, stored.Balance)
			assert.EqualValues(t, 8, stored.ChannelInfo.MultiKeyPollingIndex)
			require.NotNil(t, stored.GetBalanceDetail())
			assert.EqualValues(t, 13, *stored.GetBalanceDetail().Amount)

			require.NoError(t, db.Model(&Channel{}).Where("id = ?", channel.Id).Update("key", "replacement-credential").Error)
			_, err = StoreObservedChannelBalanceDetail(context.Background(), channel, write)
			require.ErrorIs(t, err, ErrChannelBalanceChanged)
			require.NoError(t, db.First(&stored, channel.Id).Error)
			assert.Equal(t, "replacement-credential", stored.Key)
			assert.EqualValues(t, 13, stored.Balance)
		})
	}
}
