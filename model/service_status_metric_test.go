package model

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestServiceStatusMetricDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "service_status_contract_"}})
			require.NoError(t, err)
			conn, err := db.DB()
			require.NoError(t, err)
			conn.SetMaxOpenConns(1)
			if dialect != "sqlite" {
				conn.SetMaxOpenConns(8)
			}
			old, oldType := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			defer func() { DB = old; common.SetMainDatabaseType(oldType); require.NoError(t, conn.Close()) }()
			for _, entity := range ServiceStatusMigrationModels() {
				require.False(t, db.Migrator().HasTable(entity))
				require.NoError(t, db.AutoMigrate(entity))
				defer func() { require.NoError(t, db.Migrator().DropTable(entity)) }()
			}
			ctx := context.Background()
			sample := ServiceStatusMetric{SubsiteID: 7, Group: "shared", BucketTs: 100, UserID: 3, RequestCount: 2, SuccessCount: 1, LatencyCount: 1, LatencySumMs: 90, LatencyHistogram: []int64{0, 1}, CacheReadTokens: 40, CacheTotalTokens: 50, FirstSampleAt: 101, LastSampleAt: 105}
			t.Run("fresh repeat migration and idempotent receipt", func(t *testing.T) {
				require.NoError(t, ApplyServiceStatusMetricBatch(ctx, "batch-a", []ServiceStatusMetric{sample}))
				require.NoError(t, ApplyServiceStatusMetricBatch(ctx, "batch-a", []ServiceStatusMetric{sample}))
				for _, entity := range ServiceStatusMigrationModels() {
					require.NoError(t, db.AutoMigrate(entity))
				}
				rows, err := GetServiceStatusMetrics(ctx, 7, 0, 200, []string{"shared"})
				require.NoError(t, err)
				require.Len(t, rows, 1)
				require.EqualValues(t, 2, rows[0].RequestCount)
				require.Equal(t, []int64{0, 1}, rows[0].LatencyHistogram)
				rows, err = GetServiceStatusMetrics(ctx, 0, 0, 200, []string{"shared"})
				require.NoError(t, err)
				require.Empty(t, rows)
			})
			t.Run("concurrent independent batches add facts without lost updates", func(t *testing.T) {
				var wg sync.WaitGroup
				errs := make(chan error, 2)
				for _, id := range []string{"batch-b", "batch-c"} {
					wg.Add(1)
					go func() { defer wg.Done(); errs <- ApplyServiceStatusMetricBatch(ctx, id, []ServiceStatusMetric{sample}) }()
				}
				wg.Wait()
				close(errs)
				for err := range errs {
					require.NoError(t, err)
				}
				rows, err := GetServiceStatusMetrics(ctx, 7, 0, 200, []string{"shared"})
				require.NoError(t, err)
				require.EqualValues(t, 6, rows[0].RequestCount)
				require.Equal(t, []int64{0, 3}, rows[0].LatencyHistogram)
			})
			t.Run("write failure rolls receipt and counters back", func(t *testing.T) {
				injected := errors.New("fixture write failure")
				name := "service-status-fixture-failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "ServiceStatusMetric" {
						tx.AddError(injected)
					}
				}))
				require.ErrorIs(t, ApplyServiceStatusMetricBatch(ctx, "batch-failed", []ServiceStatusMetric{sample}), injected)
				require.NoError(t, db.Callback().Update().Remove(name))
				committed, err := ServiceStatusBatchCommitted(ctx, "batch-failed")
				require.NoError(t, err)
				require.False(t, committed)
				require.NoError(t, ApplyServiceStatusMetricBatch(ctx, "batch-failed", []ServiceStatusMetric{sample}))
				rows, err := GetServiceStatusMetrics(ctx, 7, 0, 200, []string{"shared"})
				require.NoError(t, err)
				require.EqualValues(t, 8, rows[0].RequestCount)
			})
		})
	}
}
