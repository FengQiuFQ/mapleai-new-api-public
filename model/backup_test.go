package model

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	mysqlconfig "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestBackupStoreDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "mysql_found_rows", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:backup_" + uuid.NewString() + "?mode=memory&cache=shared")
			case "mysql", "mysql_found_rows":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				parsed, err := mysqlconfig.ParseDSN(dsn)
				require.NoError(t, err)
				parsed.ClientFoundRows = dialect == "mysql_found_rows"
				driver = mysql.Open(parsed.FormatDSN())
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "backup_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			defer sqlDB.Close()
			old := DB
			DB = db
			defer func() { DB = old }()
			tables := BackupMigrationModels()
			require.NoError(t, db.Migrator().DropTable(tables...))
			defer db.Migrator().DropTable(tables...)
			for range 2 {
				require.NoError(t, db.AutoMigrate(tables...))
			}
			ctx := context.Background()
			value, revision, err := LoadBackupSetting(ctx, "config")
			require.NoError(t, err)
			require.Empty(t, value)
			require.Zero(t, revision)
			require.NoError(t, SaveBackupSettingAtRevision(ctx, "config", "first", 0))
			require.ErrorIs(t, SaveBackupSettingAtRevision(ctx, "config", "first", 0), ErrBackupRevisionConflict)
			require.ErrorIs(t, SaveBackupSettingAtRevision(ctx, "config", "stale", 0), ErrBackupRevisionConflict)
			require.NoError(t, SaveBackupSettingAtRevision(ctx, "config", "second", 1))
			require.ErrorIs(t, SaveBackupSettingAtRevision(ctx, "config", "stale", 1), ErrBackupRevisionConflict)
			require.NoError(t, SaveBackupSetting(ctx, "config", "third"))
			value, revision, err = LoadBackupSetting(ctx, "config")
			require.NoError(t, err)
			require.Equal(t, "third", value)
			require.EqualValues(t, 3, revision)
			acquired, err := ClaimBackupLease(ctx, "operation", "owner-a", time.Minute)
			require.NoError(t, err)
			require.True(t, acquired)
			acquired, err = ClaimBackupLease(ctx, "operation", "owner-b", time.Minute)
			require.NoError(t, err)
			require.False(t, acquired)
			require.NoError(t, ReleaseBackupLease(ctx, "operation", "owner-b"))
			acquired, err = ClaimBackupLease(ctx, "operation", "owner-b", time.Minute)
			require.NoError(t, err)
			require.False(t, acquired)
			require.NoError(t, db.Model(&BackupLease{}).Where("name = ?", "operation").Update("expires_at", 0).Error)
			acquired, err = ClaimBackupLease(ctx, "operation", "owner-b", time.Minute)
			require.NoError(t, err)
			require.True(t, acquired)
			require.NoError(t, ReleaseBackupLease(ctx, "operation", "owner-a"))
			acquired, err = ClaimBackupLease(ctx, "operation", "owner-c", time.Minute)
			require.NoError(t, err)
			require.False(t, acquired)
			require.NoError(t, ReleaseBackupLease(ctx, "operation", "owner-b"))
			acquired, err = ClaimBackupLease(ctx, "operation", "owner-c", time.Minute)
			require.NoError(t, err)
			require.True(t, acquired)
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			_, err = ClaimBackupLease(cancelled, "other", "owner", time.Minute)
			require.Error(t, err)
			for range 2 {
				require.NoError(t, db.AutoMigrate(tables...))
			}
			value, revision, err = LoadBackupSetting(ctx, "config")
			require.NoError(t, err)
			require.Equal(t, "third", value)
			require.EqualValues(t, 3, revision)
			require.ErrorIs(t, SaveBackupSettingAtRevision(ctx, "config", "duplicate", 0), ErrBackupRevisionConflict)
			acquired, err = ClaimBackupLease(ctx, "operation", "owner-d", time.Minute)
			require.NoError(t, err)
			require.False(t, acquired)
		})
	}
}
