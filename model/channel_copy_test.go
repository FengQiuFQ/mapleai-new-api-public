package model

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestChannelCopyDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &ChannelCopyReceipt{}))
			}
			source := Channel{Name: "fixture", Key: "private-copy-key", Models: "fixture-model", Group: "default", Status: 1, Balance: 18, UsedQuota: 9}
			tenant := Channel{Name: "tenant", SubsiteID: 22, Key: "private-tenant-key", Models: "fixture-model", Group: "tenant", Status: 1}
			require.NoError(t, db.Create(&source).Error)
			require.NoError(t, db.Create(&tenant).Error)
			id, err := CopyMainChannel(t.Context(), 1, source.Id, "copy-fixture", "_copy", true, nil)
			require.NoError(t, err)
			require.NotEqual(t, source.Id, id)
			var copied Channel
			require.NoError(t, db.First(&copied, id).Error)
			require.Equal(t, "private-copy-key", copied.Key)
			require.Equal(t, "fixture_copy", copied.Name)
			require.Zero(t, copied.Balance)
			require.Zero(t, copied.UsedQuota)
			var abilities int64
			require.NoError(t, db.Model(&Ability{}).Where("channel_id = ?", id).Count(&abilities).Error)
			require.EqualValues(t, 1, abilities)
			var wait sync.WaitGroup
			for range 4 {
				wait.Go(func() {
					retried, err := CopyMainChannel(t.Context(), 1, source.Id, "copy-fixture", "_copy", true, nil)
					require.NoError(t, err)
					require.Equal(t, id, retried)
				})
			}
			wait.Wait()
			_, err = CopyMainChannel(t.Context(), 1, source.Id, "copy-fixture", "_changed", true, nil)
			require.ErrorIs(t, err, ErrChannelCopyConflict)
			_, err = CopyMainChannel(t.Context(), 1, tenant.Id, "tenant-copy", "_copy", true, nil)
			require.Error(t, err)
			var before int64
			require.NoError(t, db.Model(&Channel{}).Count(&before).Error)
			failure := errors.New("prepare failed")
			_, err = CopyMainChannel(t.Context(), 1, source.Id, "rollback-copy", "_copy", false, func(*Channel) error { return failure })
			require.ErrorIs(t, err, failure)
			var after int64
			require.NoError(t, db.Model(&Channel{}).Count(&after).Error)
			require.Equal(t, before, after)
			retried, err := CopyMainChannel(t.Context(), 1, source.Id, "rollback-copy", "_copy", false, nil)
			require.NoError(t, err)
			require.NotEqual(t, id, retried)
			copied = Channel{}
			require.NoError(t, db.First(&copied, "id = ?", retried).Error)
			require.EqualValues(t, 18, copied.Balance)
		})
	}
}
