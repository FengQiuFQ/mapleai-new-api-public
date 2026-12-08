package model

import (
	"context"
	"fmt"
	"os"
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

func TestCryptoPaymentDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:crypto_payment_matrix?mode=memory&cache=shared")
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "crypto_payment_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			oldDB, oldLogDB := DB, LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
			DB, LOG_DB = db, nil
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(&CryptoPaymentReceipt{}, &CryptoPaymentOrder{}, &User{}))
				DB, LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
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
				require.NoError(t, db.AutoMigrate(&User{}, &CryptoPaymentOrder{}, &CryptoPaymentReceipt{}))
			}
			user := User{Username: "crypto-wallet", Status: common.UserStatusEnabled, Quota: 10}
			require.NoError(t, db.Create(&user).Error)
			now := time.Now().Unix()
			newOrder := func(index int) *CryptoPaymentOrder {
				return &CryptoPaymentOrder{ID: fmt.Sprintf("%032x", index), UserID: user.Id, RequestKey: fmt.Sprintf("%064x", index), Provider: "epusdt", ProviderSnapshot: "sealed-test-snapshot",
					Amount: "1", Currency: "USD", Token: "USDT", Network: "trc20", CreditQuota: 100, CreditUSD: "1", Status: CryptoPaymentCreating, CreatedAt: now, UpdatedAt: now, ExpiresAt: now + 60}
			}
			order, created, err := CreateCryptoPaymentOrder(newOrder(1))
			require.NoError(t, err)
			require.True(t, created)
			_, err = FulfillCryptoPaymentOrder(order.ID)
			require.Error(t, err, "a checkout is never a payment receipt")
			require.NoError(t, AttachCryptoPaymentCheckout(order.ID, "trade-1", "https://upstream.example/pay/1"))
			require.NoError(t, MarkCryptoPaymentPaid(order.ID, "trade-1", fmt.Sprintf("%064x", 101)))
			credited, err := FulfillCryptoPaymentOrder(order.ID)
			require.NoError(t, err)
			require.True(t, credited)
			for range 3 {
				require.NoError(t, MarkCryptoPaymentPaid(order.ID, "trade-1", fmt.Sprintf("%064x", 101)))
				credited, err = FulfillCryptoPaymentOrder(order.ID)
				require.NoError(t, err)
				require.False(t, credited)
			}
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, 110, user.Quota)
			_, created, err = CreateCryptoPaymentOrder(newOrder(1))
			require.NoError(t, err)
			require.False(t, created)
			changed := newOrder(1)
			changed.Amount = "2"
			_, _, err = CreateCryptoPaymentOrder(changed)
			require.Error(t, err)
			_, err = GetCryptoPaymentOrder(order.ID, user.Id+1)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			second, _, err := CreateCryptoPaymentOrder(newOrder(2))
			require.NoError(t, err)
			require.Error(t, MarkCryptoPaymentPaid(second.ID, "trade-1", fmt.Sprintf("%064x", 101)), "a receipt cannot fund another order")
			require.NoError(t, AttachCryptoPaymentCheckout(second.ID, "trade-2", "https://upstream.example/pay/2"))
			require.NoError(t, CloseUnpaidCryptoPaymentOrder(second.ID, user.Id, CryptoPaymentExpired))
			require.NoError(t, MarkCryptoPaymentPaid(second.ID, "trade-2", fmt.Sprintf("%064x", 102)), "late signed payments retain their funds")
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("quota", common.MaxWalletQuota-5).Error)
			credited, err = FulfillCryptoPaymentOrder(second.ID)
			require.Error(t, err)
			require.False(t, credited)
			saved, err := GetCryptoPaymentOrder(second.ID, user.Id)
			require.NoError(t, err)
			assert.Equal(t, CryptoPaymentPaid, saved.Status, "credit and completion roll back together")
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("quota", 110).Error)
			credited, err = FulfillCryptoPaymentOrder(second.ID)
			require.NoError(t, err)
			require.True(t, credited)
			third, _, err := CreateCryptoPaymentOrder(newOrder(3))
			require.NoError(t, err)
			require.NoError(t, MarkCryptoPaymentCreateUncertain(third.ID))
			repeated, created, err := CreateCryptoPaymentOrder(newOrder(3))
			require.NoError(t, err)
			require.False(t, created, "unknown creation is never repeated")
			assert.Equal(t, CryptoPaymentReview, repeated.Status)
			require.NoError(t, CloseCryptoPaymentReview(third.ID))
			require.Error(t, CloseCryptoPaymentReview(third.ID), "only an unresolved checkout may be closed")
			for range 2 {
				require.NoError(t, db.AutoMigrate(&CryptoPaymentOrder{}, &CryptoPaymentReceipt{}))
			}
			saved, err = GetCryptoPaymentOrder(order.ID, user.Id)
			require.NoError(t, err)
			assert.Equal(t, CryptoPaymentCompleted, saved.Status)
			assert.Equal(t, "sealed-test-snapshot", saved.ProviderSnapshot)
			var receipts int64
			require.NoError(t, db.Model(&CryptoPaymentReceipt{}).Count(&receipts).Error)
			assert.EqualValues(t, 2, receipts)
			fourth, _, err := CreateCryptoPaymentOrder(newOrder(4))
			require.NoError(t, err)
			require.NoError(t, MarkCryptoPaymentPaid(fourth.ID, "trade-4", fmt.Sprintf("%064x", 104)))
			claimed, err := ClaimCryptoPaymentRecovery(context.Background(), fourth.ID, 0, now+121)
			require.NoError(t, err)
			require.True(t, claimed)
			claimed, err = ClaimCryptoPaymentRecovery(context.Background(), fourth.ID, 0, now+121)
			require.NoError(t, err)
			require.False(t, claimed, "only one worker can lease a recovery attempt")
		})
	}
}
