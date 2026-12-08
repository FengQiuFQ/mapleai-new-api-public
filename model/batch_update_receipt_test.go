package model

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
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

func TestBatchUpdateDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "batch.db"))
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "batch_receipt_test_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			oldDB := DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			t.Cleanup(func() {
				DB = oldDB
				common.SetDatabaseTypes(oldMain, oldLog)
				assert.NoError(t, connection.Close())
			})
			for _, table := range []any{&User{}, &Channel{}, &BatchUpdateReceipt{}} {
				require.False(t, db.Migrator().HasTable(table))
				require.NoError(t, db.AutoMigrate(table))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
			}
			fixture := func(t *testing.T) (User, Channel) {
				resetBatchUpdateTestState(t)
				common.BatchUpdateEnabled = true
				user := createReserveTestUser(t, 1000)
				channel := Channel{Name: "batch-channel", Key: "fixture", Status: 1, UsedQuota: 0}
				require.NoError(t, db.Create(&channel).Error)
				addNewRecord(BatchUpdateTypeUsedQuota, user.Id, 40)
				addNewRecord(BatchUpdateTypeRequestCount, user.Id, 1)
				addNewRecord(BatchUpdateTypeChannelUsedQuota, channel.Id, 40)
				return user, channel
			}
			read := func(t *testing.T, user User, channel Channel, used, count int) {
				t.Helper()
				var got User
				require.NoError(t, db.First(&got, user.Id).Error)
				assert.Equal(t, 1000, got.Quota, "statistics must not mutate the financial wallet")
				assert.Equal(t, used, got.UsedQuota)
				assert.Equal(t, count, got.RequestCount)
				var gotChannel Channel
				require.NoError(t, db.First(&gotChannel, channel.Id).Error)
				assert.Equal(t, int64(used), gotChannel.UsedQuota)
			}
			t.Run("stage failure retains same batch and new queued deltas", func(t *testing.T) {
				user, channel := fixture(t)
				injected := errors.New("fixture stage failure")
				const name = "batch_fixture:stage_failure"
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) { tx.AddError(injected) }))
				require.ErrorIs(t, flushBatchUpdates(context.Background()), injected)
				require.NoError(t, db.Callback().Create().Remove(name))
				require.NotNil(t, pendingBatchUpdate)
				id := pendingBatchUpdate.ID
				read(t, user, channel, 0, 0)
				addNewRecord(BatchUpdateTypeUsedQuota, user.Id, 10)
				addNewRecord(BatchUpdateTypeChannelUsedQuota, channel.Id, 10)
				require.NoError(t, flushBatchUpdates(context.Background()))
				read(t, user, channel, 50, 1)
				var stored BatchUpdateReceipt
				require.NoError(t, db.First(&stored, "id = ?", id).Error)
				assert.Positive(t, stored.AppliedAt)
			})
			t.Run("unknown stage acknowledgement reconciles original durable id", func(t *testing.T) {
				user, channel := fixture(t)
				injected := errors.New("fixture response lost after commit")
				const name = "batch_fixture:lost_stage_reply"
				require.NoError(t, db.Callback().Create().After("gorm:commit_or_rollback_transaction").Register(name, func(tx *gorm.DB) { tx.AddError(injected) }))
				require.ErrorIs(t, flushBatchUpdates(context.Background()), injected)
				require.NoError(t, db.Callback().Create().Remove(name))
				require.NotNil(t, pendingBatchUpdate)
				id := pendingBatchUpdate.ID
				var stored BatchUpdateReceipt
				require.NoError(t, db.First(&stored, "id = ?", id).Error)
				require.NoError(t, flushBatchUpdates(context.Background()))
				read(t, user, channel, 40, 1)
				require.NoError(t, applyBatchUpdate(context.Background(), id))
				read(t, user, channel, 40, 1)
			})
			t.Run("atomic apply failure survives restart and retries once", func(t *testing.T) {
				user, channel := fixture(t)
				injected := errors.New("fixture stats write failure")
				const name = "batch_fixture:apply_failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
					if tx.Statement.Table == db.NamingStrategy.TableName("User") {
						tx.AddError(injected)
					}
				}))
				require.ErrorIs(t, flushBatchUpdates(context.Background()), injected)
				require.NoError(t, db.Callback().Update().Remove(name))
				read(t, user, channel, 0, 0)
				assert.Nil(t, pendingBatchUpdate, "durable pending row owns recovery after staging")
				require.NoError(t, flushBatchUpdates(context.Background()))
				read(t, user, channel, 40, 1)
				require.NoError(t, flushBatchUpdates(context.Background()))
				read(t, user, channel, 40, 1)
			})
			t.Run("maintenance and cancellation preserve queued statistics", func(t *testing.T) {
				user, channel := fixture(t)
				_, finish, err := common.BeginMaintenance(context.Background())
				require.NoError(t, err)
				err = flushBatchUpdates(context.Background())
				finish(true)
				require.ErrorIs(t, err, common.ErrMaintenanceActive)
				cancelled, cancel := context.WithCancel(context.Background())
				cancel()
				require.ErrorIs(t, flushBatchUpdates(cancelled), context.Canceled)
				read(t, user, channel, 0, 0)
				require.NoError(t, flushBatchUpdates(context.Background()))
				read(t, user, channel, 40, 1)
			})
			t.Run("concurrent appliers reconcile one immutable receipt", func(t *testing.T) {
				user, channel := fixture(t)
				row, err := detachBatchUpdate()
				require.NoError(t, err)
				require.NotNil(t, row)
				require.NoError(t, stageBatchUpdate(context.Background(), row))
				connection.SetMaxOpenConns(6)
				defer connection.SetMaxOpenConns(1)
				finished := make(chan error, 6)
				for range 6 {
					go func() { finished <- applyBatchUpdate(context.Background(), row.ID) }()
				}
				for range 6 {
					err := <-finished
					if dialect != "sqlite" {
						require.NoError(t, err)
					}
				}
				// SQLite contenders may fail its single-writer transaction. A
				// replay of the same ID reconciles without duplicating increments.
				require.NoError(t, applyBatchUpdate(context.Background(), row.ID))
				read(t, user, channel, 40, 1)
				changed := *row
				changed.Payload += " "
				require.ErrorIs(t, stageBatchUpdate(context.Background(), &changed), ErrBatchUpdateConflict)
				read(t, user, channel, 40, 1)
			})
			t.Run("stop waits cancelled tick then flushes with live shutdown context", func(t *testing.T) {
				user, channel := fixture(t)
				oldInterval := common.BatchUpdateInterval
				common.BatchUpdateInterval = 1
				t.Cleanup(func() { common.BatchUpdateInterval = oldInterval })
				entered := make(chan struct{})
				var blocked atomic.Bool
				const name = "batch_fixture:cancelled_tick"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(name, func(tx *gorm.DB) {
					if blocked.CompareAndSwap(false, true) {
						close(entered)
						<-tx.Statement.Context.Done()
						tx.AddError(tx.Statement.Context.Err())
					}
				}))
				ctx, cancel := context.WithCancel(context.Background())
				t.Cleanup(cancel)
				InitBatchUpdater(ctx)
				select {
				case <-entered:
				case <-time.After(5 * time.Second):
					t.Fatal("updater did not enter real database write")
				}
				shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				require.NoError(t, StopBatchUpdater(shutdown))
				require.NoError(t, db.Callback().Update().Remove(name))
				select {
				case <-batchUpdater.done:
				default:
					t.Fatal("StopBatchUpdater returned before updater exited")
				}
				read(t, user, channel, 40, 1)
			})
		})
	}
}
