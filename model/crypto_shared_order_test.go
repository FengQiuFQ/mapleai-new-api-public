package model

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cryptopay"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func sharedOrderTestDatabase(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open("file:shared_order_matrix?mode=memory&cache=shared")
	case "mysql":
		if os.Getenv("TEST_MYSQL_DSN") == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case "postgres":
		if os.Getenv("TEST_POSTGRES_DSN") == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "shared_order_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	if dialect != "sqlite" {
		sqlDB.SetMaxOpenConns(8)
	}
	priorDB, priorLog := DB, LOG_DB
	priorType, priorLogType := common.MainDatabaseType(), common.LogDatabaseType()
	priorRedis, priorBatch := common.RedisEnabled, common.BatchUpdateEnabled
	DB, LOG_DB = db, nil
	common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	t.Cleanup(func() {
		assert.NoError(t, db.Migrator().DropTable(&CryptoSharedEffect{}, &CryptoSharedReceipt{}, &CryptoSharedOrder{}, &CryptoChainAudit{}, &CryptoChainSweep{}, &CryptoChainLease{}, &CryptoChainCursor{}, &CryptoChainEffect{}, &CryptoChainDeposit{}, &CryptoChainAddress{}, &CryptoChainVault{}, &CryptoChainConfig{}, &User{}))
		DB, LOG_DB = priorDB, priorLog
		common.SetDatabaseTypes(priorType, priorLogType)
		common.RedisEnabled, common.BatchUpdateEnabled = priorRedis, priorBatch
		assert.NoError(t, sqlDB.Close())
	})
	for range 2 {
		require.NoError(t, MigrateCryptoChain(db))
		require.NoError(t, db.AutoMigrate(&User{}))
	}
	require.NoError(t, SaveCryptoChainConfig(0, "fixture", 1))
	return db
}

func TestCryptoSharedOrderDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := sharedOrderTestDatabase(t, dialect)
			token := "0x1111111111111111111111111111111111111111"
			cfg := cryptopay.Config{Chains: []cryptopay.Chain{{Name: "bsc", ChainID: 56, RPC: []string{"https://rpc.fixture.invalid"}, Confirmations: 1, Assets: []cryptopay.Asset{{Token: token, Symbol: "USDT", Decimals: 6, USDPerUnit: "1.25"}}}}, SharedAddress: &cryptopay.SharedConfig{Enabled: true, Chains: map[string]cryptopay.SharedChain{"bsc": {Enabled: true, ReceiveAddress: "0x2222222222222222222222222222222222222222", Tokens: []string{token}}}, MinAmount: "1", MaxAmount: "1000", OrderTTLMinutes: 15, AmountStep: "0.0001", MaxActiveOrdersPerUser: 5, SlotReuseCooldownMinutes: 15, BonusPercent: "10"}}
			decode := func(CryptoChainConfig) (cryptopay.Config, error) { return cfg, nil }
			newUser := func(label string) User {
				user := User{Username: label, AffCode: label, Status: common.UserStatusEnabled, Quota: 37}
				require.NoError(t, db.Create(&user).Error)
				return user
			}
			newOrder := func(user User, amount string) CryptoSharedOrder {
				row, err := CreateCryptoSharedOrder(user.Id, "bsc", token, amount, decode)
				require.NoError(t, err)
				return row
			}
			lease, err := AcquireCryptoChainLease("scan:bsc", "shared-fixture", 5*time.Minute, 1)
			require.NoError(t, err)
			observation := func(row CryptoSharedOrder, hash int) CryptoSharedObservation {
				return CryptoSharedObservation{Chain: row.Chain, TxHash: fmt.Sprintf("0x%064x", hash), LogIndex: 1, From: "0x3333333333333333333333333333333333333333", To: row.ReceiveAddress, Token: row.TokenContract, Raw: row.Raw, Decimals: row.Decimals, BlockNumber: 100, BlockHash: fmt.Sprintf("0x%064x", 101), BlockTimestamp: row.CreatedAt, Required: 3, Confirmations: 1}
			}
			t.Run("frozen quote finality and exactly one durable credit", func(t *testing.T) {
				user := newUser("shared-credit")
				row := newOrder(user, "10.00")
				assert.Equal(t, "1.375", row.CreditRate)
				assert.EqualValues(t, 3, row.RequiredConfirmations)
				assert.Equal(t, decimal.RequireFromString(row.PayableAmount).Mul(decimal.RequireFromString("1.375")).Round(3).String(), row.ExpectedCredit)
				obs := observation(row, 1)
				bound, credited, err := ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				assert.False(t, credited)
				assert.Equal(t, "confirming", bound.Status)
				_, err = CancelCryptoSharedOrder(row.ID, user.Id, 0, "")
				assert.Error(t, err)
				obs.Final, obs.Confirmations = true, 3
				var wg sync.WaitGroup
				results := make(chan bool, 8)
				errors := make(chan error, 8)
				for range 8 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						_, credited, err := ObserveCryptoSharedTransfer(lease, obs)
						results <- credited
						errors <- err
					}()
				}
				wg.Wait()
				close(results)
				close(errors)
				credits := 0
				for result := range results {
					if result {
						credits++
					}
				}
				for err := range errors {
					require.NoError(t, err)
				}
				assert.Equal(t, 1, credits)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 37+row.ExpectedQuota, user.Quota)
				var count int64
				require.NoError(t, db.Model(&CryptoSharedEffect{}).Where("order_id = ?", row.ID).Count(&count).Error)
				assert.EqualValues(t, 1, count)
				obs.Raw = "1"
				_, _, err = ObserveCryptoSharedTransfer(lease, obs)
				assert.Error(t, err)
				obs.Raw, obs.BlockNumber, obs.BlockHash = row.Raw, 101, fmt.Sprintf("0x%064x", 999)
				review, credited, err := ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				assert.False(t, credited)
				assert.Equal(t, "manual_review", review.Status)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 37+row.ExpectedQuota, user.Quota)
			})
			t.Run("cancel keeps original slot cooldown and late cancelled transfer is ignored", func(t *testing.T) {
				user := newUser("shared-cancel")
				row := newOrder(user, "20")
				cancelled, err := CancelCryptoSharedOrder(row.ID, user.Id, row.Version, "cancel")
				require.NoError(t, err)
				assert.Equal(t, row.CooldownUntil, cancelled.CooldownUntil)
				require.NotNil(t, cancelled.SlotKey)
				assert.Equal(t, *row.SlotKey, *cancelled.SlotKey)
				obs := observation(row, 2)
				obs.Final, obs.Confirmations = true, 3
				unmatched, credited, err := ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				assert.False(t, credited)
				assert.Zero(t, unmatched.ID)
				var receipt CryptoSharedReceipt
				require.NoError(t, db.Where("identity = ?", CryptoChainIdentity(obs.Chain, obs.TxHash, obs.LogIndex)).First(&receipt).Error)
				assert.Equal(t, "shared_order_cancelled", receipt.Reason)
			})
			t.Run("expired order accepts only a transfer inside its frozen window", func(t *testing.T) {
				user := newUser("shared-expire")
				row := newOrder(user, "30")
				now := time.Now().Unix()
				require.NoError(t, db.Model(&row).Updates(map[string]any{"created_at": now - 600, "expires_at": now - 60, "status": "expired"}).Error)
				row.CreatedAt, row.ExpiresAt = now-600, now-60
				obs := observation(row, 3)
				obs.BlockTimestamp = now - 120
				obs.Final, obs.Confirmations = true, 3
				paid, credited, err := ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				assert.True(t, credited)
				assert.Equal(t, "paid", paid.Status)
				late := newOrder(user, "31")
				obs = observation(late, 4)
				obs.BlockTimestamp = late.ExpiresAt + 1
				obs.Final, obs.Confirmations = true, 3
				_, credited, err = ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				assert.False(t, credited)
			})
			t.Run("effect write failure rolls back all money and binding", func(t *testing.T) {
				user := newUser("shared-rollback")
				row := newOrder(user, "40")
				obs := observation(row, 5)
				obs.Final, obs.Confirmations = true, 3
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("shared_effect_failure", func(tx *gorm.DB) {
					if _, ok := tx.Statement.Model.(*CryptoSharedEffect); ok {
						tx.AddError(errors.New("fixture ledger failure"))
					}
				}))
				_, _, err := ObserveCryptoSharedTransfer(lease, obs)
				assert.Error(t, err)
				require.NoError(t, db.Callback().Create().Remove("shared_effect_failure"))
				stored, err := GetCryptoSharedOrder(row.ID, user.Id)
				require.NoError(t, err)
				assert.Equal(t, "pending", stored.Status)
				assert.Empty(t, stored.TxHash)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 37, user.Quota)
				_, credited, err := ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				assert.True(t, credited)
			})
			t.Run("unpaid canonical reinclusion supersedes old log identity", func(t *testing.T) {
				user := newUser("shared-reinclude")
				row := newOrder(user, "50")
				obs := observation(row, 6)
				_, _, err := ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				old := CryptoChainIdentity(obs.Chain, obs.TxHash, obs.LogIndex)
				obs.LogIndex, obs.BlockNumber, obs.BlockHash = 2, 101, fmt.Sprintf("0x%064x", 102)
				_, _, err = ObserveCryptoSharedTransfer(lease, obs)
				require.NoError(t, err)
				var receipt CryptoSharedReceipt
				require.NoError(t, db.Where("identity = ?", old).First(&receipt).Error)
				assert.True(t, receipt.Superseded)
				obs.LogIndex = 1
				_, _, err = ObserveCryptoSharedTransfer(lease, obs)
				assert.Error(t, err)
			})
			t.Run("one hundred amount slots remain exclusive across users and cancelled orders", func(t *testing.T) {
				users := make([]User, 101)
				for index := range users {
					users[index] = newUser(fmt.Sprintf("shared-slot-%d", index))
				}
				var wg sync.WaitGroup
				results := make(chan CryptoSharedOrder, 100)
				failures := make(chan error, 100)
				for _, user := range users[:100] {
					wg.Add(1)
					go func(user User) {
						defer wg.Done()
						order, err := CreateCryptoSharedOrder(user.Id, "bsc", token, "90", decode)
						results <- order
						failures <- err
					}(user)
				}
				wg.Wait()
				close(results)
				close(failures)
				for err := range failures {
					require.NoError(t, err)
				}
				seen := map[string]bool{}
				var first CryptoSharedOrder
				for order := range results {
					assert.False(t, seen[order.Raw])
					seen[order.Raw] = true
					first = order
				}
				assert.Len(t, seen, 100)
				_, err := CreateCryptoSharedOrder(users[100].Id, "bsc", token, "90", decode)
				assert.Error(t, err)
				_, err = CancelCryptoSharedOrder(first.ID, first.UserID, first.Version, "fixture")
				require.NoError(t, err)
				_, err = CreateCryptoSharedOrder(users[100].Id, "bsc", token, "90", decode)
				assert.Error(t, err)
			})
			t.Run("config retains RPC until old orders drain and user isolation holds", func(t *testing.T) {
				user := newUser("shared-retention")
				row := newOrder(user, "60")
				err := db.Transaction(func(tx *gorm.DB) error { return CheckCryptoSharedConfig(tx, cryptopay.Config{}) })
				assert.Error(t, err)
				_, err = GetCryptoSharedOrder(row.ID, user.Id+1000)
				assert.Error(t, err)
				_, err = CancelCryptoSharedOrder(row.ID, user.Id+1000, 0, "")
				assert.Error(t, err)
				cfg.SharedAddress.Enabled = false
				_, err = CreateCryptoSharedOrder(user.Id, "bsc", token, "61", decode)
				assert.Error(t, err)
				drain, err := ListCryptoSharedDrainOrders("bsc")
				require.NoError(t, err)
				assert.NotEmpty(t, drain)
			})
		})
	}
}
