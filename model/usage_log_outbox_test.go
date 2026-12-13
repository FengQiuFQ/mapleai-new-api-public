package model

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestUsageLogOutboxDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "mysql_found_rows", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:usage_outbox_" + uuid.NewString() + "?mode=memory&cache=shared")
			case "mysql", "mysql_found_rows":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				if dialect == "mysql_found_rows" {
					config, err := mysqldriver.ParseDSN(dsn)
					require.NoError(t, err)
					config.ClientFoundRows = true
					dsn = config.FormatDSN()
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			mainDB, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "usage_outbox_main_"}})
			require.NoError(t, err)
			sqlDB, err := mainDB.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			logDB, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "usage_outbox_log_"}})
			require.NoError(t, err)
			logSQL, err := logDB.DB()
			require.NoError(t, err)
			logSQL.SetMaxOpenConns(1)
			previousMain, previousLog := DB, LOG_DB
			previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = mainDB, logDB
			databaseType := common.DatabaseType(driver.Name())
			common.SetDatabaseTypes(databaseType, databaseType)
			mainModels := []any{&UsageLogOutbox{}, &User{}, &QuotaData{}}
			logModels := []any{&UsageLogReceipt{}, &Log{}}
			require.NoError(t, mainDB.Migrator().DropTable(mainModels...))
			require.NoError(t, logDB.Migrator().DropTable(logModels...))
			t.Cleanup(func() {
				require.NoError(t, mainDB.Migrator().DropTable(mainModels...))
				require.NoError(t, logDB.Migrator().DropTable(logModels...))
				DB, LOG_DB = previousMain, previousLog
				common.SetDatabaseTypes(previousMainType, previousLogType)
				require.NoError(t, sqlDB.Close())
				require.NoError(t, logSQL.Close())
			})
			for range 2 {
				require.NoError(t, mainDB.AutoMigrate(mainModels...))
				require.NoError(t, logDB.AutoMigrate(logModels...))
			}
			ctx := context.Background()
			t.Run("quota aggregate is atomic immutable and restart independent", func(t *testing.T) {
				oldExport, oldNode := common.DataExportEnabled, common.NodeName
				t.Cleanup(func() { common.DataExportEnabled, common.NodeName = oldExport, oldNode })
				common.DataExportEnabled, common.NodeName = true, "origin-node"
				log := &Log{UserId: 1, Username: "alice", CreatedAt: 3661, Type: LogTypeConsume, Quota: 25,
					PromptTokens: 11, CompletionTokens: 3, TokenId: 7, ChannelId: 8, Group: "vip", ModelName: "aggregate-model",
					Other: `{"cache_tokens":5,"cache_write_tokens":7}`}
				freezeQuotaData(log, common.NodeName)
				key, _, payload, err := usageLogIdentity("aggregate-event", log)
				require.NoError(t, err)
				restored, err := decodeUsageLogIntent(payload)
				require.NoError(t, err)
				common.DataExportEnabled, common.NodeName = false, "recovery-node"
				var count int64
				require.Error(t, mainDB.Transaction(func(tx *gorm.DB) error {
					if err := EnqueueUsageLogWithTx(tx, "aggregate-event", restored); err != nil {
						return err
					}
					return errors.New("fixture financial rollback")
				}))
				require.NoError(t, mainDB.Model(&QuotaData{}).Count(&count).Error)
				require.Zero(t, count)
				const failure = "fixture_aggregate_down"
				require.NoError(t, mainDB.Callback().Create().Before("gorm:create").Register(failure, func(tx *gorm.DB) {
					if strings.HasSuffix(tx.Statement.Table, "quota_data") {
						tx.AddError(errors.New("fixture aggregate unavailable"))
					}
				}))
				t.Cleanup(func() { _ = mainDB.Callback().Create().Remove(failure) })
				require.Error(t, EnqueueUsageLogWithTx(mainDB, "aggregate-event", restored))
				require.NoError(t, mainDB.Model(&UsageLogOutbox{}).Where("event_key = ?", key).Count(&count).Error)
				require.Zero(t, count, "failed aggregate must roll back the usage receipt")
				require.NoError(t, mainDB.Callback().Create().Remove(failure))
				for range 2 {
					require.NoError(t, EnqueueUsageLogWithTx(mainDB, "aggregate-event", restored))
				}
				sqlDB.SetMaxOpenConns(6)
				completed := make(chan error, 6)
				for range 6 {
					go func() { completed <- EnqueueUsageLogWithTx(mainDB, "aggregate-event", restored) }()
				}
				for range 6 {
					err := <-completed
					if dialect != "sqlite" {
						require.NoError(t, err)
					}
				}
				sqlDB.SetMaxOpenConns(1)
				require.NoError(t, EnqueueUsageLogWithTx(mainDB, "aggregate-event", restored))
				var data []QuotaData
				require.NoError(t, mainDB.Find(&data).Error)
				require.Len(t, data, 1)
				require.Equal(t, QuotaData{DashboardUsageDetails: DashboardUsageDetails{PromptTokens: 11, CompletionTokens: 3, TokenSplitCount: 1, DetailsVersion: 1}, Id: data[0].Id, UserID: 1, Username: "alice", ModelName: "aggregate-model", CreatedAt: 3600,
					UseGroup: "vip", TokenID: 7, ChannelID: 8, NodeName: "origin-node", Count: 1, Quota: 25, TokenUsed: 14, CacheReadTokens: 5, CacheCreationTokens: 7}, data[0])
				conflict := *restored
				changedData := *conflict.quotaData
				changedData.NodeName = "different-origin"
				conflict.quotaData = &changedData
				require.ErrorIs(t, EnqueueUsageLogWithTx(mainDB, "aggregate-event", &conflict), ErrUsageLogConflict)
				// The financial request retry reuses its original export/node
				// snapshot even when another process currently disables export.
				incoming := *restored
				incoming.CreatedAt++
				incoming.quotaData = nil
				prepared, err := prepareFundingUsageSnapshot(string(payload), &incoming, "aggregate-event", 1, 7, 0)
				require.NoError(t, err)
				require.Equal(t, string(payload), prepared)
				require.NoError(t, mainDB.Where("event_key = ?", key).Delete(&UsageLogOutbox{}).Error)
				require.NoError(t, mainDB.Delete(&data).Error)
			})
			log := &Log{UserId: 1, SubsiteID: 7, CreatedAt: time.Now().Unix(), Type: LogTypeConsume, RequestId: "same-historical-request", Quota: 17, PromptTokens: 10, CompletionTokens: 2, Group: "Claude", Other: "{}"}
			// Historical duplicate request IDs remain valid. Only the new sink's own
			// event identity is unique, never the request_id on all usage history.
			for range 2 {
				copy := *log
				require.NoError(t, logDB.Create(&copy).Error)
			}
			var count int64
			require.NoError(t, logDB.Model(&Log{}).Count(&count).Error)
			require.EqualValues(t, 2, count)
			user := User{Username: "usage-outbox-user", AffCode: "usageob", Status: common.UserStatusEnabled, Quota: 100}
			require.NoError(t, mainDB.Create(&user).Error)
			err = mainDB.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, tx.Model(&User{}).Where("id = ?", user.Id).Update("quota", 90).Error)
				require.NoError(t, EnqueueUsageLogWithTx(tx, "rollback-event", log))
				return errors.New("fixture rollback")
			})
			require.Error(t, err)
			require.NoError(t, mainDB.Model(&UsageLogOutbox{}).Count(&count).Error)
			require.Zero(t, count)
			require.NoError(t, mainDB.First(&user, user.Id).Error)
			require.Equal(t, 100, user.Quota)
			require.NoError(t, mainDB.Transaction(func(tx *gorm.DB) error {
				if err := tx.Model(&User{}).Where("id = ?", user.Id).Update("quota", 83).Error; err != nil {
					return err
				}
				return EnqueueUsageLogWithTx(tx, "event-1", log)
			}))
			require.NoError(t, EnqueueUsageLogWithTx(mainDB, "event-1", log))
			changed := *log
			changed.Quota++
			require.ErrorIs(t, EnqueueUsageLogWithTx(mainDB, "event-1", &changed), ErrUsageLogConflict)
			// The sink commit succeeds, then the main DB acknowledgment fails. A
			// restarted owner replays the same immutable event and creates no log.
			require.NoError(t, mainDB.Callback().Update().Before("gorm:update").Register("fixture_usage_ack_failure", func(tx *gorm.DB) {
				if strings.HasSuffix(tx.Statement.Table, "usage_log_outboxes") {
					if value, ok := tx.Statement.Dest.(map[string]any); ok && value["status"] == "delivered" {
						tx.AddError(errors.New("fixture lost acknowledgment"))
					}
				}
			}))
			_, err = DeliverUsageLogOutbox(ctx, "owner-a", 25)
			require.Error(t, err)
			require.NoError(t, mainDB.Callback().Update().Remove("fixture_usage_ack_failure"))
			require.NoError(t, logDB.Model(&Log{}).Count(&count).Error)
			require.EqualValues(t, 3, count)
			require.NoError(t, logDB.Model(&UsageLogReceipt{}).Count(&count).Error)
			require.EqualValues(t, 1, count)
			require.NoError(t, mainDB.Model(&UsageLogOutbox{}).Where("status = ?", "pending").Update("lease_until", 0).Error)
			delivered, err := DeliverUsageLogOutbox(ctx, "owner-after-restart", 25)
			require.NoError(t, err)
			require.Equal(t, 1, delivered)
			delivered, err = DeliverUsageLogOutbox(ctx, "owner-other", 25)
			require.NoError(t, err)
			require.Zero(t, delivered)
			require.NoError(t, logDB.Model(&Log{}).Count(&count).Error)
			require.EqualValues(t, 3, count)
			// The direct sink shares the same single-use identity and rejects a
			// conflicting payload even when its request ID is otherwise identical.
			require.NoError(t, LogWriteOnce(ctx, "direct-event", log))
			require.NoError(t, LogWriteOnce(ctx, "direct-event", log))
			require.ErrorIs(t, LogWriteOnce(ctx, "direct-event", &changed), ErrUsageLogConflict)
			var saved Log
			require.NoError(t, logDB.Order("id DESC").First(&saved).Error)
			require.Equal(t, 7, saved.SubsiteID)
			require.NoError(t, logDB.Callback().Create().Before("gorm:create").Register("fixture_usage_log_failure", func(tx *gorm.DB) {
				if strings.HasSuffix(tx.Statement.Table, "logs") {
					tx.AddError(errors.New("fixture log persistence failure"))
				}
			}))
			require.Error(t, LogWriteOnce(ctx, "failed-sink", log))
			require.NoError(t, logDB.Callback().Create().Remove("fixture_usage_log_failure"))
			require.NoError(t, LogWriteOnce(ctx, "failed-sink", log))
			require.NoError(t, logDB.Model(&UsageLogReceipt{}).Count(&count).Error)
			require.EqualValues(t, 3, count)
			// One unavailable log event must not starve later financial events.
			bad := *log
			bad.ModelName = "fixture-reject"
			require.NoError(t, EnqueueUsageLogWithTx(mainDB, "unavailable-event", &bad))
			require.NoError(t, EnqueueUsageLogWithTx(mainDB, "following-event", log))
			require.NoError(t, logDB.Callback().Create().Before("gorm:create").Register("fixture_usage_one_sink_failure", func(tx *gorm.DB) {
				if value, ok := tx.Statement.Dest.(*Log); ok && value.ModelName == "fixture-reject" {
					tx.AddError(errors.New("fixture one unavailable event"))
				}
			}))
			delivered, err = DeliverUsageLogOutbox(ctx, "owner-continues", 25)
			require.Equal(t, 1, delivered)
			require.Error(t, err)
			require.NoError(t, logDB.Callback().Create().Remove("fixture_usage_one_sink_failure"))
			delivered, err = DeliverUsageLogOutbox(ctx, "owner-respects-backoff", 25)
			require.NoError(t, err)
			require.Zero(t, delivered)
			// Another owner can schedule a retry after this worker selected IDs.
			// The claim must recheck the ready time, not just the lease.
			require.NoError(t, EnqueueUsageLogWithTx(mainDB, "raced-backoff-event", log))
			require.NoError(t, mainDB.Callback().Query().After("gorm:query").Register("fixture_usage_claim_backoff", func(tx *gorm.DB) {
				if _, ok := tx.Statement.Dest.(*[]int64); ok && strings.HasSuffix(tx.Statement.Table, "usage_log_outboxes") {
					tx.AddError(mainDB.Model(&UsageLogOutbox{}).Where("status = ?", "pending").Update("next_attempt_at", time.Now().Unix()+60).Error)
				}
			}))
			delivered, err = DeliverUsageLogOutbox(ctx, "owner-raced-backoff", 25)
			require.NoError(t, err)
			require.Zero(t, delivered)
			require.NoError(t, mainDB.Callback().Query().Remove("fixture_usage_claim_backoff"))
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			require.Error(t, LogWriteOnce(cancelled, "cancelled", log))
		})
	}
}
