package service

import (
	"context"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestWalletRecoveryDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect != "sqlite" {
				env := "TEST_MYSQL_DSN"
				if dialect == "postgres" {
					env = "TEST_POSTGRES_DSN"
				}
				dsn := os.Getenv(env)
				if dsn == "" {
					t.Skip(env + " is not configured")
				}
				if dialect == "mysql" {
					driver = mysql.Open(dsn)
				} else {
					driver = postgres.Open(dsn)
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "wallet_recovery_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			oldDB, oldLog := model.DB, model.LOG_DB
			oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
			oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
			model.DB, model.LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				model.DB, model.LOG_DB = oldDB, oldLog
				common.SetDatabaseTypes(oldMain, oldLogType)
				common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
				assert.NoError(t, sqlDB.Close())
			})
			entities := []any{&model.User{}, &model.Token{}, &model.TokenAdmissionCharge{}}
			entities = append(entities, model.WalletRequestMigrationModels()...)
			for _, entity := range entities {
				require.False(t, db.Migrator().HasTable(entity), "use an empty disposable fixture")
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(entity)) })
			}
			fixture := func(t *testing.T) (*model.User, *model.Token) {
				t.Helper()
				nonce := common.GetRandomString(12)
				user := &model.User{Username: nonce, AffCode: nonce, Quota: 1000, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(user).Error)
				token := &model.Token{UserId: user.Id, Key: "wallet-recovery-" + nonce, RemainQuota: 1000, ExpiredTime: -1, Status: common.TokenStatusEnabled}
				require.NoError(t, db.Create(token).Error)
				return user, token
			}
			t.Run("restart recovery applies only durable known outcomes", func(t *testing.T) {
				user, token := fixture(t)
				requests := []model.WalletRequestIdentity{
					{UserID: user.Id, TokenID: token.Id, RequestID: "known-settle-" + dialect},
					{UserID: user.Id, TokenID: token.Id, RequestID: "known-refund-" + dialect},
					{UserID: user.Id, TokenID: token.Id, RequestID: "unknown-outcome-" + dialect},
				}
				for _, id := range requests {
					_, err := model.ReserveWalletRequest(id, 200)
					require.NoError(t, err)
				}
				require.NoError(t, model.PrepareWalletRequestFinalization(requests[0], 120, false))
				require.NoError(t, model.PrepareWalletRequestFinalization(requests[1], 0, true))
				// New adapters/processes share only persisted facts, not in-memory flags.
				processed, err := RecoverWalletRequests(context.Background(), 500)
				require.NoError(t, err)
				assert.Equal(t, 2, processed)
				processed, err = RecoverWalletRequests(context.Background(), 500)
				require.NoError(t, err)
				assert.Zero(t, processed)
				require.NoError(t, db.First(user, user.Id).Error)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 680, user.Quota)
				assert.Equal(t, 680, token.RemainQuota)
				assert.Equal(t, 320, token.UsedQuota)
				var unknown model.WalletRequest
				require.NoError(t, db.Where("request_id = ?", requests[2].RequestID).First(&unknown).Error)
				assert.Equal(t, model.WalletRequestReserved, unknown.Status)
				assert.Nil(t, unknown.CompletedAt)
				var spend int64
				require.NoError(t, db.Model(&model.TokenAdmissionCharge{}).Select("COALESCE(SUM(quota), 0)").Where("token_id = ?", token.Id).Scan(&spend).Error)
				assert.EqualValues(t, 120, spend, "unknown holds are excluded from settled spend")
			})
			t.Run("cancelled recovery makes no financial mutation", func(t *testing.T) {
				user, token := fixture(t)
				id := model.WalletRequestIdentity{UserID: user.Id, TokenID: token.Id, RequestID: "cancelled-" + dialect}
				_, err := model.ReserveWalletRequest(id, 200)
				require.NoError(t, err)
				require.NoError(t, model.PrepareWalletRequestFinalization(id, 100, false))
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				_, err = RecoverWalletRequests(ctx, 500)
				require.ErrorIs(t, err, context.Canceled)
				require.NoError(t, db.First(user, user.Id).Error)
				assert.Equal(t, 800, user.Quota)
				count, err := RecoverWalletRequests(context.Background(), 500)
				require.NoError(t, err)
				assert.Equal(t, 1, count)
			})
		})
	}
}
