package model

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRecordAuditLogContextDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect != "sqlite" {
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dialect == "postgres" {
					dsn = os.Getenv("TEST_POSTGRES_DSN")
				}
				if dsn == "" {
					t.Skip("database fixture is not configured")
				}
				driver = mysql.Open(dsn)
				if dialect == "postgres" {
					driver = postgres.Open(dsn)
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB, previousLogDB := DB, LOG_DB
			DB, LOG_DB = db, db
			t.Cleanup(func() { DB, LOG_DB = previousDB, previousLogDB; require.NoError(t, connection.Close()) })
			for _, username := range []string{"", "known-member"} {
				t.Run("username="+username, func(t *testing.T) {
					blocked := db.Begin()
					require.NoError(t, blocked.Error)
					defer blocked.Rollback()
					ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
					defer cancel()
					started := time.Now()
					err := RecordAuditLogContext(ctx, nil, AuditLog{UserId: 1, Username: username, ActorRole: common.RoleCommonUser})
					require.ErrorIs(t, err, context.DeadlineExceeded)
					require.Less(t, time.Since(started), time.Second)
				})
			}
		})
	}
}
