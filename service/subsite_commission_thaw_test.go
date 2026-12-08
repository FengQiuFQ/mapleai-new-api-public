package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestSubsiteCommissionThawDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "thaw.db"))
			case "mysql":
				if os.Getenv("TEST_MYSQL_DSN") == "" {
					t.Skip("TEST_MYSQL_DSN not configured")
				}
				driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
			case "postgres":
				if os.Getenv("TEST_POSTGRES_DSN") == "" {
					t.Skip("TEST_POSTGRES_DSN not configured")
				}
				driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "commission_thaw_test_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB := model.DB
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			model.DB = db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			t.Cleanup(func() {
				model.DB = previousDB
				common.SetDatabaseTypes(previousMain, previousLog)
				require.NoError(t, connection.Close())
			})
			tables := []any{&model.Subsite{}, &model.SubsiteWallet{}, &model.SubsiteCommissionLedger{}}
			require.NoError(t, db.Migrator().DropTable(tables...))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(tables...)) })
			for range 2 {
				require.NoError(t, db.AutoMigrate(tables...))
			}
			now := time.Now().UTC().Truncate(time.Second)
			for _, siteID := range []int{101, 102, 103} {
				require.NoError(t, db.Create(&model.Subsite{ID: siteID, OwnerUserID: siteID, Status: model.SubsiteActive, SiteName: "Thaw fixture"}).Error)
			}
			require.NoError(t, db.Create(&[]model.SubsiteWallet{
				{SubsiteID: 101, FrozenCommission: 120, AvailableCommission: 10},
				{SubsiteID: 102, FrozenCommission: 5},
				{SubsiteID: 103, FrozenCommission: 30},
			}).Error)
			ledger := []model.SubsiteCommissionLedger{
				{SubsiteID: 101, Reference: "thaw-one", SpreadQuota: 100, ReversedQuota: 20, DebtOffset: 10, Status: "frozen", ThawAt: now.Add(-time.Hour)},
				{SubsiteID: 101, Reference: "future", SpreadQuota: 50, Status: "frozen", ThawAt: now.Add(time.Hour)},
				{SubsiteID: 102, Reference: "needs-repair", SpreadQuota: 10, Status: "frozen", ThawAt: now.Add(-time.Hour)},
				{SubsiteID: 103, Reference: "following-tenant", SpreadQuota: 30, Status: "frozen", ThawAt: now.Add(-time.Hour)},
			}
			require.NoError(t, db.Create(&ledger).Error)
			require.ErrorIs(t, RunSubsiteCommissionThawPass(context.Background(), now), model.ErrWalletQuotaLimitExceeded)
			read := func(id, frozen, available int) {
				t.Helper()
				var wallet model.SubsiteWallet
				require.NoError(t, db.First(&wallet, id).Error)
				require.Equal(t, frozen, wallet.FrozenCommission)
				require.Equal(t, available, wallet.AvailableCommission)
			}
			read(101, 50, 80)
			read(102, 5, 0)
			read(103, 0, 30)
			cancelled, cancel := context.WithCancel(context.Background())
			cancel()
			require.ErrorIs(t, RunSubsiteCommissionThawPass(cancelled, now.Add(2*time.Hour)), context.Canceled)
			read(101, 50, 80)
			// A repair and another run use the original frozen rows, never a
			// synthesized credit, and a third run is an idempotent no-op.
			require.NoError(t, db.Model(&model.SubsiteWallet{}).Where("subsite_id = ?", 102).Update("frozen_commission", 10).Error)
			for range 2 {
				require.NoError(t, RunSubsiteCommissionThawPass(context.Background(), now.Add(2*time.Hour)))
			}
			read(101, 0, 130)
			read(102, 0, 10)
			read(103, 0, 30)
			connection.SetMaxOpenConns(4)
			results := make(chan error, 4)
			for range 4 {
				go func() { results <- model.ThawSubsiteCommission(context.Background(), 101, now.Add(2*time.Hour)) }()
			}
			for range 4 {
				err := <-results
				if dialect != "sqlite" {
					require.NoError(t, err)
				}
			}
			connection.SetMaxOpenConns(1)
			read(101, 0, 130)
			for _, handler := range registeredSystemTaskHandlers() {
				if handler.Type() == SubsiteCommissionThawTaskType {
					require.False(t, handler.(ScheduledSystemTaskHandler).Enabled())
					return
				}
			}
			t.Fatal("commission thaw handler was not registered")
		})
	}
}
