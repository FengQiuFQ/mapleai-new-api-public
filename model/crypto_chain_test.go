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
	"github.com/QuantumNous/new-api/pkg/cryptopay/wallet"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestCryptoChainDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:crypto_chain_matrix?mode=memory&cache=shared")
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "crypto_chain_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousLog := DB, LOG_DB
			previousMain, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			previousRedis, previousBatch := common.RedisEnabled, common.BatchUpdateEnabled
			DB, LOG_DB = db, nil
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			tables := []any{&CryptoSharedEffect{}, &CryptoSharedReceipt{}, &CryptoSharedOrder{}, &CryptoChainAudit{}, &CryptoChainSweep{}, &CryptoChainLease{}, &CryptoChainCursor{}, &CryptoChainEffect{}, &CryptoChainDeposit{}, &CryptoChainAddress{}, &CryptoChainVault{}, &CryptoChainConfig{}, &User{}}
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(tables...))
				DB, LOG_DB = previousDB, previousLog
				common.SetDatabaseTypes(previousMain, previousLogType)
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
			for range 2 {
				require.NoError(t, MigrateCryptoChain(db))
				require.NoError(t, db.AutoMigrate(&User{}))
			}
			require.NoError(t, SaveCryptoChainConfig(0, "encrypted-fixture", 1))
			require.NoError(t, SaveCryptoChainVault(0, wallet.SealedVault{Ciphertext: "fixture", ServerShare: "fixture-share", Commitment: "fixture-commitment", HotAddress: "0x9999999999999999999999999999999999999999"}, 1, false, nil))
			user := User{Username: "chain-user", AffCode: "chainuser", Status: common.UserStatusEnabled, Quota: 10}
			require.NoError(t, db.Create(&user).Error)
			lease, err := AcquireCryptoChainLease("scan:bsc", "owner-1", time.Minute, 1, 1)
			require.NoError(t, err)
			_, err = AcquireCryptoChainLease("scan:bsc", "owner-2", time.Minute)
			require.Error(t, err)
			deposit := func(index int) CryptoChainDeposit {
				return CryptoChainDeposit{Chain: "bsc", TxHash: fmt.Sprintf("0x%064x", index), BlockHash: fmt.Sprintf("0x%064x", index+100), BlockNumber: 100, LogIndex: index, From: "0x2222222222222222222222222222222222222222", To: "0x1111111111111111111111111111111111111111", Token: "native", Raw: "1000000000000000000", Decimals: 18, UserID: user.Id}
			}
			t.Run("one durable credit across concurrent retries", func(t *testing.T) {
				row, err := RecordCryptoChainDeposit(lease, deposit(1))
				require.NoError(t, err)
				var wg sync.WaitGroup
				results := make(chan error, 8)
				for range 8 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						_, err := CreditCryptoChainDeposit(lease, row.ID, 100, "1", false)
						results <- err
					}()
				}
				wg.Wait()
				close(results)
				for err := range results {
					require.NoError(t, err)
				}
				var stored User
				require.NoError(t, db.First(&stored, user.Id).Error)
				assert.Equal(t, 110, stored.Quota)
				var count int64
				require.NoError(t, db.Model(&CryptoChainEffect{}).Where("deposit_id = ?", row.ID).Count(&count).Error)
				assert.EqualValues(t, 1, count)
				changed := deposit(1)
				changed.Raw = "2"
				_, err = RecordCryptoChainDeposit(lease, changed)
				assert.ErrorIs(t, err, cryptopay.ErrConflict)
				_, err = RevokeCryptoChainDeposit(lease, row.ID, "fixture finalized reorg")
				require.NoError(t, err)
				require.NoError(t, db.First(&stored, user.Id).Error)
				assert.Equal(t, 110, stored.Quota)
				require.NoError(t, db.First(&row, row.ID).Error)
				assert.Equal(t, "manual_review", row.State)
			})
			t.Run("wallet effect failure rolls back money and deposit", func(t *testing.T) {
				row, err := RecordCryptoChainDeposit(lease, deposit(2))
				require.NoError(t, err)
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register("chain_effect_failure", func(tx *gorm.DB) {
					if _, ok := tx.Statement.Model.(*CryptoChainEffect); ok {
						tx.AddError(errors.New("fixture ledger write failure"))
					}
				}))
				_, err = CreditCryptoChainDeposit(lease, row.ID, 17, "0.17", false)
				assert.Error(t, err)
				require.NoError(t, db.Callback().Create().Remove("chain_effect_failure"))
				var stored User
				require.NoError(t, db.First(&stored, user.Id).Error)
				assert.Equal(t, 110, stored.Quota)
				require.NoError(t, db.First(&row, row.ID).Error)
				assert.Equal(t, "pending", row.State)
				credited, err := CreditCryptoChainDeposit(lease, row.ID, 17, "0.17", false)
				require.NoError(t, err)
				assert.True(t, credited)
			})
			t.Run("provisional reorg records spent debt and revokes account", func(t *testing.T) {
				debtor := User{Username: "chain-debtor", AffCode: "chaindebt", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&debtor).Error)
				input := deposit(3)
				input.UserID = debtor.Id
				row, err := RecordCryptoChainDeposit(lease, input)
				require.NoError(t, err)
				_, err = CreditCryptoChainDeposit(lease, row.ID, 100, "1", true)
				require.NoError(t, err)
				require.NoError(t, db.Model(&User{}).Where("id = ?", debtor.Id).Update("quota", 30).Error)
				changed, err := RevokeCryptoChainDeposit(lease, row.ID, "fixture provisional reorg")
				require.NoError(t, err)
				assert.True(t, changed)
				changed, err = RevokeCryptoChainDeposit(lease, row.ID, "fixture retry")
				require.NoError(t, err)
				assert.False(t, changed)
				require.NoError(t, db.First(&debtor, debtor.Id).Error)
				assert.Zero(t, debtor.Quota)
				assert.Equal(t, common.UserStatusDisabled, debtor.Status)
				require.NoError(t, db.First(&row, row.ID).Error)
				assert.Equal(t, 70, row.DebtQuota)
				assert.Equal(t, "manual_review", row.State)
			})
			t.Run("pending reorg can be observed again before first credit", func(t *testing.T) {
				input := deposit(4)
				row, err := RecordCryptoChainDeposit(lease, input)
				require.NoError(t, err)
				_, err = RevokeCryptoChainDeposit(lease, row.ID, "fixture reorg")
				require.NoError(t, err)
				input.BlockNumber++
				input.BlockHash = fmt.Sprintf("0x%064x", 999)
				reobserved, err := RecordCryptoChainDeposit(lease, input)
				require.NoError(t, err)
				assert.Equal(t, row.ID, reobserved.ID)
				assert.Equal(t, "pending", reobserved.State)
			})
			t.Run("source nonce is reserved across assets and cancellation is unsigned only", func(t *testing.T) {
				row := CryptoChainSweep{Kind: "deposit", Chain: "bsc", ChainID: 56, Source: "0x3333333333333333333333333333333333333333", Destination: "0x4444444444444444444444444444444444444444", Token: "native", Raw: "100", GasPrice: "1", GasLimit: 21000, ConfigRevision: 1, VaultRevision: 1}
				require.NoError(t, CreateCryptoChainSweep(lease, &row))
				listed, err := ListCryptoChainSweeps(100)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				assert.True(t, listed[0].CanRevoke)
				collision := row
				collision.ID = 0
				collision.Token = "0x5555555555555555555555555555555555555555"
				assert.Error(t, CreateCryptoChainSweep(lease, &collision))
				require.NoError(t, CancelPreparedCryptoChainSweep(lease, row.ID, row.Version))
				row.ID = 0
				require.NoError(t, CreateCryptoChainSweep(lease, &row))
				require.NoError(t, SaveCryptoChainSweep(lease, &row, "prepared", "signed", "aabb", "fixture-hash", ""))
				listed, err = ListCryptoChainSweeps(100)
				require.NoError(t, err)
				assert.False(t, listed[0].CanRevoke)
				assert.Error(t, CancelPreparedCryptoChainSweep(lease, row.ID, row.Version))
				assert.Error(t, SaveCryptoChainConfig(1, "changed", 1))
				require.NoError(t, SaveCryptoChainSweep(lease, &row, "signed", "swept", "", "", ""))
			})
			t.Run("lease takeover and config revision fence stale writers", func(t *testing.T) {
				require.NoError(t, ReleaseCryptoChainLease(lease))
				next, err := AcquireCryptoChainLease("scan:bsc", "owner-2", time.Minute, 1, 1)
				require.NoError(t, err)
				_, err = RecordCryptoChainDeposit(lease, deposit(5))
				assert.ErrorIs(t, err, cryptopay.ErrConflict)
				require.NoError(t, SaveCryptoChainConfig(1, "encrypted-new-fixture", 1))
				_, err = RecordCryptoChainDeposit(next, deposit(6))
				assert.ErrorIs(t, err, cryptopay.ErrConflict)
			})
		})
	}
}
