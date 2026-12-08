package model

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// This is the last schema before Stripe receipts were persisted.
type billingLegacyTopUp struct {
	Id              int
	UserId          int
	Amount          int64
	Money           float64
	TradeNo         string `gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string `gorm:"type:varchar(50)"`
	PaymentProvider string `gorm:"type:varchar(50);default:''"`
	CreateTime      int64
	CompleteTime    int64
	Status          string
}

type billingLegacyRedemption struct {
	Id           int
	UserId       int
	Key          string `gorm:"type:char(32);uniqueIndex"`
	Status       int    `gorm:"default:1"`
	Name         string `gorm:"index"`
	Quota        int    `gorm:"default:100"`
	CreatedTime  int64
	RedeemedTime int64
	UsedUserId   int
	DeletedAt    gorm.DeletedAt `gorm:"index"`
	ExpiredTime  int64
}

// TestBillingIntegrityDatabaseMatrix exercises the real transaction boundaries on
// each supported database. External DSNs must point at disposable test databases.
func TestBillingIntegrityDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:billing_integrity_matrix?mode=memory&cache=shared")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "billing_integrity_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousLogDB := DB, LOG_DB
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			previousRedis, previousBatch := common.RedisEnabled, common.BatchUpdateEnabled
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousMain, previousLog)
				common.RedisEnabled, common.BatchUpdateEnabled = previousRedis, previousBatch
				assert.NoError(t, sqlDB.Close())
			})
			var version string
			query := "SELECT version()"
			if dialect == "sqlite" {
				query = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(query).Scan(&version).Error)
			t.Logf("database version: %s", version)
			t.Run("receipt schema upgrades legacy orders and is repeatable", func(t *testing.T) {
				const tableName = "billing_integrity_upgrade_top_ups"
				require.False(t, db.Migrator().HasTable(tableName), "use an empty test database")
				require.NoError(t, db.Table(tableName).AutoMigrate(&billingLegacyTopUp{}))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(tableName)) })
				legacy := billingLegacyTopUp{UserId: 90, TradeNo: "legacy-schema", Amount: 1, Money: 1, PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusSuccess}
				require.NoError(t, db.Table(tableName).Create(&legacy).Error)
				for range 2 {
					require.NoError(t, db.Table(tableName).AutoMigrate(&TopUp{}))
				}
				var restored TopUp
				require.NoError(t, db.Table(tableName).First(&restored, legacy.Id).Error)
				assert.Equal(t, legacy.TradeNo, restored.TradeNo)
				assert.Equal(t, legacy.Status, restored.Status)
				assert.Equal(t, legacy.Money, restored.Money)
				assert.Empty(t, restored.StripeSessionID)
				assert.Empty(t, restored.PaymentReceipt)
			})
			t.Run("hash schema upgrades legacy codes without rewriting secrets or history", func(t *testing.T) {
				const tableName = "billing_integrity_upgrade_redemptions"
				require.False(t, db.Migrator().HasTable(tableName), "use an empty test database")
				require.NoError(t, db.Table(tableName).AutoMigrate(&billingLegacyRedemption{}))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(tableName)) })
				rows := []billingLegacyRedemption{
					{Key: "00000000000000000000000000000071", Status: common.RedemptionCodeStatusEnabled, Quota: 100},
					{Key: "00000000000000000000000000000072", Status: common.RedemptionCodeStatusUsed, Quota: 200, UsedUserId: 91, RedeemedTime: 123},
				}
				require.NoError(t, db.Table(tableName).Create(&rows).Error)
				for range 2 {
					require.NoError(t, db.Table(tableName).AutoMigrate(&Redemption{}))
				}
				var restored []Redemption
				require.NoError(t, db.Table(tableName).Order("id").Find(&restored).Error)
				require.Len(t, restored, 2)
				for index, code := range restored {
					assert.Equal(t, rows[index].Key, code.Key)
					assert.Nil(t, code.KeyHash)
					assert.Equal(t, rows[index].Status, code.Status)
					assert.Equal(t, rows[index].RedeemedTime, code.RedeemedTime)
					assert.Equal(t, rows[index].UsedUserId, code.UsedUserId)
				}
			})
			for _, table := range []any{&User{}, &Token{}, &Redemption{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &TopUp{}, &Log{}, &Team{}, &TeamMember{}, &TeamInvitation{}, &TeamToken{}, &TeamWalletEntry{}, &TeamReservation{}, &TeamRequestFee{}} {
				require.False(t, db.Migrator().HasTable(table), "use an empty test database")
				require.NoError(t, db.AutoMigrate(table))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
			}
			require.NoError(t, db.AutoMigrate(&TopUp{}), "fresh schema migration is repeatable")
			require.NoError(t, db.AutoMigrate(&Redemption{}), "fresh hash migration is repeatable")
			for _, batch := range []bool{false, true} {
				t.Run(fmt.Sprintf("wallet reserve and team transfer batch=%t", batch), func(t *testing.T) {
					resetBatchUpdateTestState(t)
					useUserCacheMiniRedis(t)
					common.BatchUpdateEnabled = batch
					user := createReserveTestUser(t, 600)
					team, err := CreateTeam(user.Id, TeamCreate{Name: "wallet authority"})
					require.NoError(t, err)
					reserved, err := TryReserveUserQuota(user.Id, 400)
					require.NoError(t, err)
					require.True(t, reserved)
					_, err = TransferTeamWallet(team.ID, user.Id, 500, "deposit", "hold-blocks-transfer", "")
					require.ErrorIs(t, err, ErrWalletInsufficient)
					assert.Equal(t, 200, getUserQuotaFromDB(t, user.Id))
					require.NoError(t, IncreaseUserQuota(user.Id, 400, false))
					transfer, err := TransferTeamWallet(team.ID, user.Id, 500, "deposit", "refund-allows-transfer", "")
					require.NoError(t, err)
					assert.False(t, transfer.Replay)
					assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
					require.NoError(t, db.First(team, team.ID).Error)
					assert.Equal(t, 500, team.Quota)
					require.Eventually(t, func() bool {
						cached, err := cacheGetUserBase(user.Id)
						return err == nil && cached.Quota == 100
					}, 2*time.Second, 10*time.Millisecond)
					batchUpdate()
					assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id), "statistics flushing must never repeat money movements")
				})
				t.Run(fmt.Sprintf("transfer wins between cache hold and database reserve batch=%t", batch), func(t *testing.T) {
					resetBatchUpdateTestState(t)
					useUserCacheMiniRedis(t)
					common.BatchUpdateEnabled = batch
					user := createReserveTestUser(t, 600)
					team, err := CreateTeam(user.Id, TeamCreate{Name: "concurrent authority"})
					require.NoError(t, err)
					require.NoError(t, populateUserCache(user))
					entered, release := make(chan struct{}), make(chan struct{})
					var gate, releaseOnce sync.Once
					unblock := func() { releaseOnce.Do(func() { close(release) }) }
					t.Cleanup(unblock)
					const callbackName = "billing_integrity:before_reserve_database_write"
					require.NoError(t, db.Callback().Update().Before("gorm:begin_transaction").Register(callbackName, func(tx *gorm.DB) {
						if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(User{}) {
							// The first update belongs to TryReserveUserQuota. Later
							// transfer writes must proceed while that hold is paused.
							wait := false
							gate.Do(func() { close(entered); wait = true })
							if wait {
								<-release
							}
						}
					}))
					t.Cleanup(func() { assert.NoError(t, db.Callback().Update().Remove(callbackName)) })
					type reservationResult struct {
						ok  bool
						err error
					}
					finished := make(chan reservationResult, 1)
					go func() { ok, err := TryReserveUserQuota(user.Id, 400); finished <- reservationResult{ok, err} }()
					select {
					case <-entered:
					case <-time.After(5 * time.Second):
						unblock()
						t.Fatal("reserve did not reach its database write")
					}
					_, transferErr := TransferTeamWallet(team.ID, user.Id, 500, "deposit", "concurrent-deposit", "")
					unblock()
					require.NoError(t, transferErr)
					select {
					case result := <-finished:
						require.NoError(t, result.err)
						assert.False(t, result.ok, "a Redis hold is never sufficient to admit a request")
					case <-time.After(5 * time.Second):
						t.Fatal("reserve did not finish after database availability changed")
					}
					assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
					require.NoError(t, db.First(team, team.ID).Error)
					assert.Equal(t, 500, team.Quota)
					cached, err := cacheGetUserBase(user.Id)
					require.NoError(t, err)
					assert.Equal(t, 100, cached.Quota)
				})
			}
			t.Run("hashed code is once only under concurrent redemption", func(t *testing.T) {
				sqlDB.SetMaxOpenConns(8)
				t.Cleanup(func() { sqlDB.SetMaxOpenConns(1) })
				user := User{Username: "hashed-concurrent", AffCode: "hashed-concurrent", Password: "unused", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				key := "00000000000000000000000000000096"
				code := Redemption{Name: "hashed", Key: key, Quota: 100, Status: common.RedemptionCodeStatusEnabled}
				require.NoError(t, code.Insert())
				stored, err := GetRedemptionById(code.Id)
				require.NoError(t, err)
				assert.NotEqual(t, key, stored.Key)
				require.NotNil(t, stored.KeyHash)
				assert.Equal(t, redemptionKeyHash(key), *stored.KeyHash)
				publicJSON, err := common.Marshal(stored)
				require.NoError(t, err)
				assert.NotContains(t, string(publicJSON), key)
				assert.NotContains(t, string(publicJSON), *stored.KeyHash)
				assert.NotContains(t, string(publicJSON), stored.Key)
				_, err = Redeem(stored.Key, user.Id)
				require.Error(t, err, "the database marker must not be redeemable")
				var group sync.WaitGroup
				results := make(chan error, 8)
				for range 8 {
					group.Go(func() { _, err := Redeem(key, user.Id); results <- err })
				}
				group.Wait()
				close(results)
				var successful int
				for err := range results {
					if err == nil {
						successful++
					}
				}
				assert.Equal(t, 1, successful)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 100, user.Quota)
			})
			t.Run("legacy code still redeems and migrates only that row", func(t *testing.T) {
				user := User{Username: "legacy-redeem", AffCode: "legacy-redeem", Password: "unused", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				legacy := Redemption{Name: "legacy", Key: "00000000000000000000000000000073", Quota: 100, Status: common.RedemptionCodeStatusEnabled}
				require.NoError(t, db.Create(&legacy).Error)
				encoded, err := common.Marshal(legacy)
				require.NoError(t, err)
				assert.NotContains(t, string(encoded), legacy.Key)
				_, err = Redeem(legacy.Key, user.Id)
				require.NoError(t, err)
				stored, err := GetRedemptionById(legacy.Id)
				require.NoError(t, err)
				require.NotNil(t, stored.KeyHash)
				assert.NotEqual(t, legacy.Key, stored.Key)
				assert.Equal(t, common.RedemptionCodeStatusUsed, stored.Status)
				assert.Equal(t, user.Id, stored.UsedUserId)
			})
			t.Run("shared wallet delta uses caller transaction and enforces bounds", func(t *testing.T) {
				user := User{Username: "shared-wallet", AffCode: "shared-wallet", Password: "unused", Quota: 600, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				injected := errors.New("domain transaction failed")
				err := db.Transaction(func(tx *gorm.DB) error {
					before, after, err := ApplyUserWalletDeltaTx(tx, user.Id, -100)
					require.NoError(t, err)
					assert.Equal(t, 600, before)
					assert.Equal(t, 500, after)
					return injected
				})
				require.ErrorIs(t, err, injected)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 600, user.Quota)
				err = db.Transaction(func(tx *gorm.DB) error {
					_, _, err := ApplyUserWalletDeltaTx(tx, user.Id, -601)
					return err
				})
				require.ErrorIs(t, err, ErrWalletInsufficient)
				err = db.Transaction(func(tx *gorm.DB) error {
					_, _, err := ApplyUserWalletDeltaTx(tx, user.Id, common.MaxWalletQuota)
					return err
				})
				require.ErrorIs(t, err, ErrWalletQuotaLimitExceeded)
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
					_, _, err := ApplyUserWalletDeltaTx(tx, user.Id, -100)
					return err
				}))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 500, user.Quota)
			})

			t.Run("redeemed code rejects stale admin save and reactivation", func(t *testing.T) {
				user := User{Username: "redeem-integrity", AffCode: "redeem-integrity", Password: "unused", Quota: 0, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				code := Redemption{Name: "integrity", Key: "00000000000000000000000000000091", Quota: 500, Status: common.RedemptionCodeStatusEnabled}
				require.NoError(t, code.Insert())
				stale := code
				_, err := Redeem(code.Key, user.Id)
				require.NoError(t, err)
				stale.Name = "stale admin edit"
				require.ErrorIs(t, stale.Update(), ErrRedemptionAlreadyUsed)
				stale.Status = common.RedemptionCodeStatusEnabled
				require.ErrorIs(t, stale.Update(), ErrRedemptionAlreadyUsed)
				stored, err := GetRedemptionById(code.Id)
				require.NoError(t, err)
				assert.Equal(t, common.RedemptionCodeStatusUsed, stored.Status)
				assert.Equal(t, user.Id, stored.UsedUserId)
				assert.NotZero(t, stored.RedeemedTime)
				_, err = Redeem(code.Key, user.Id)
				require.Error(t, err)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 500, user.Quota)
			})

			t.Run("unused code edits and unchanged saves remain valid", func(t *testing.T) {
				code := Redemption{Name: "editable", Key: "00000000000000000000000000000092", Quota: 100, Status: common.RedemptionCodeStatusEnabled}
				require.NoError(t, code.Insert())
				require.NoError(t, code.Update())
				code.Status = common.RedemptionCodeStatusDisabled
				code.Quota = 200
				require.NoError(t, code.Update())
				code.Status = common.RedemptionCodeStatusEnabled
				require.NoError(t, code.Update())
				code.Status = 99
				require.Error(t, code.Update())
			})

			t.Run("refund rolls back quota when recording refunded state fails", func(t *testing.T) {
				sub := UserSubscription{UserId: 11, PlanId: 1, AmountTotal: 1000, AmountUsed: 600, StartTime: time.Now().Unix(), EndTime: time.Now().Add(time.Hour).Unix(), Status: "active"}
				require.NoError(t, db.Create(&sub).Error)
				record := SubscriptionPreConsumeRecord{RequestId: fmt.Sprintf("refund-integrity-%s", dialect), UserId: sub.UserId, UserSubscriptionId: sub.Id, PreConsumed: 100, Status: "consumed"}
				require.NoError(t, db.Create(&record).Error)
				injected := errors.New("injected refund record write failure")
				callbackName := "billing_integrity:refund_record_failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(SubscriptionPreConsumeRecord{}) {
						tx.AddError(injected)
					}
				}))
				err := RefundSubscriptionPreConsume(record.RequestId)
				require.NoError(t, db.Callback().Update().Remove(callbackName))
				require.ErrorIs(t, err, injected)
				require.NoError(t, db.First(&sub, sub.Id).Error)
				assert.EqualValues(t, 600, sub.AmountUsed, "the quota adjustment must roll back with the failed record")
				require.NoError(t, db.First(&record, record.Id).Error)
				assert.Equal(t, "consumed", record.Status)
				require.NoError(t, RefundSubscriptionPreConsume(record.RequestId))
				require.NoError(t, RefundSubscriptionPreConsume(record.RequestId))
				require.NoError(t, db.First(&sub, sub.Id).Error)
				assert.EqualValues(t, 500, sub.AmountUsed, "retry and duplicate delivery refund exactly once")
				require.NoError(t, db.First(&record, record.Id).Error)
				assert.Equal(t, "refunded", record.Status)
			})

			t.Run("Stripe settlement is idempotent", func(t *testing.T) {
				user := User{Username: "stripe-integrity", AffCode: "stripe-integrity", Password: "unused", Quota: 0, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				order := TopUp{UserId: user.Id, Amount: 1, Money: 1, TradeNo: "stripe-integrity", PaymentProvider: PaymentProviderStripe, Status: common.TopUpStatusPending}
				require.NoError(t, db.Create(&order).Error)
				require.NoError(t, Recharge(order.TradeNo, "customer-fixture", "127.0.0.1"))
				require.NoError(t, Recharge(order.TradeNo, "customer-fixture", "127.0.0.1"))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, int(common.QuotaPerUnit), user.Quota)
			})
		})
	}
}
