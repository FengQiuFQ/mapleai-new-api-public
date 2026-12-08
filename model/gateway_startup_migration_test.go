package model

import (
	"context"
	"maps"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type legacyGatewayToken struct {
	Id          int    `gorm:"primaryKey"`
	UserId      int    `gorm:"index"`
	Key         string `gorm:"type:char(48);uniqueIndex"`
	Name        string
	Status      int
	ExpiredTime int64
	RemainQuota int
	UsedQuota   int
	Group       string `gorm:"type:varchar(64)"`
	AutoGroups  string `gorm:"type:text"`
}

func (legacyGatewayToken) TableName() string { return "tokens" }

func TestGatewayFreshStartupInitializesOptionsAndSchemas(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			previousLogDB, previousLogType := LOG_DB, common.LogDatabaseType()
			common.OptionMapRWMutex.RLock()
			previousOptions := maps.Clone(common.OptionMap)
			common.OptionMapRWMutex.RUnlock()
			LOG_DB = db
			common.SetLogDatabaseType(common.MainDatabaseType())
			initCol()
			t.Cleanup(func() {
				LOG_DB = previousLogDB
				common.SetLogDatabaseType(previousLogType)
				common.OptionMapRWMutex.Lock()
				common.OptionMap = previousOptions
				common.OptionMapRWMutex.Unlock()
				initCol()
			})
			for range 2 {
				require.NoError(t, migrateDB())
				InitOptionMap()
				require.NoError(t, migrateLOGDB())
				common.OptionMapRWMutex.RLock()
				_, optionsReady := common.OptionMap["PasswordLoginEnabled"]
				common.OptionMapRWMutex.RUnlock()
				require.True(t, optionsReady)
				for _, entity := range []any{&TokenSecret{}, &TokenAdmissionLease{}, &Team{}, &PaymentRefund{}, &InvoiceRequest{}, &CryptoPaymentOrder{}, &BackupSetting{}, &UsageLogReceipt{}, &AppSyncState{}, &AppSyncItem{}, &AppShare{}, &AppReleaseSetting{}, &AppClientToken{}, &AppDeviceAuthorization{}} {
					require.True(t, db.Migrator().HasTable(entity), "%T is registered by production startup", entity)
				}
			}
		})
	}
}

func TestGatewayStartupMigrationPreservesCredentialsAndLogDelivery(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			previousLogDB, previousLogType := LOG_DB, common.LogDatabaseType()
			previousRedis := common.RedisEnabled
			LOG_DB, common.RedisEnabled = db, false
			common.SetLogDatabaseType(common.MainDatabaseType())
			initCol()
			t.Cleanup(func() {
				LOG_DB, common.RedisEnabled = previousLogDB, previousRedis
				common.SetLogDatabaseType(previousLogType)
				initCol()
			})

			require.NoError(t, db.AutoMigrate(&User{}, &legacyGatewayToken{}))
			user := User{Username: "startup-owner", AffCode: "startup-owner", Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, db.Create(&user).Error)
			legacy := legacyGatewayToken{UserId: user.Id, Key: "startup-legacy-secret-fixture", Name: "saved-route", Status: common.TokenStatusEnabled, ExpiredTime: -1, RemainQuota: 700, UsedQuota: 17, Group: "default", AutoGroups: `["default"]`}
			require.NoError(t, db.Create(&legacy).Error)

			for range 2 {
				require.NoError(t, migrateDB())
				require.NoError(t, migrateLOGDB())
				token, err := GetTokenByKey(legacy.Key, false)
				require.NoError(t, err)
				assert.Equal(t, legacy.Id, token.Id)
				assert.Equal(t, TokenCredentialDigest(legacy.Key), token.KeyHash)
				assert.Equal(t, legacy.Key, token.Key, "existing credentials remain claimable")
				assert.Equal(t, legacy.RemainQuota, token.RemainQuota)
				assert.Equal(t, legacy.UsedQuota, token.UsedQuota)
				assert.Equal(t, legacy.Group, token.Group)
				assert.Equal(t, legacy.AutoGroups, token.AutoGroups)

				entry := &Log{UserId: user.Id, CreatedAt: 1700000000, Type: LogTypeConsume, RequestId: "startup-delivery", Quota: 7}
				require.NoError(t, LogWriteOnce(context.Background(), "startup-delivery", entry))
			}
			var logs, receipts int64
			require.NoError(t, db.Model(&Log{}).Where("request_id = ?", "startup-delivery").Count(&logs).Error)
			require.NoError(t, db.Model(&UsageLogReceipt{}).Count(&receipts).Error)
			assert.EqualValues(t, 1, logs)
			assert.EqualValues(t, 1, receipts)
		})
	}
}
