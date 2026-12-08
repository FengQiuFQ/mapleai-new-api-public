package model

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestRequestCaptureStoreDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:capture_" + uuid.NewString() + "?mode=memory&cache=shared")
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "capture_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			tables := RequestCaptureMigrationModels()
			require.NoError(t, db.Migrator().DropTable(tables...))
			t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(tables...)); require.NoError(t, sqlDB.Close()) })
			for range 2 {
				require.NoError(t, db.AutoMigrate(tables...))
			}
			ctx := context.Background()
			store := &RequestCaptureStore{DB: db}
			now := time.Now().UTC()
			taskID, otherID := uuid.NewString(), uuid.NewString()
			for _, id := range []string{taskID, otherID} {
				require.NoError(t, store.SaveTask(ctx, &requestcapture.Task{ID: id, InstanceID: "instance-a", CreatedAt: now, Status: "running"}))
			}
			for i, shape := range []string{"null", "{}", "\"bad\"", "[null,3,{},\"bad\"]"} {
				r := &requestcapture.Record{ID: uuid.NewString(), TaskID: taskID, InstanceID: "instance-a", Meta: requestcapture.Meta{RequestID: fmt.Sprintf("request-%d", i), ClientRequestID: "client-id", SessionID: "session-id", ThreadID: "thread-id"}, CreatedAt: now, FinishedAt: &now, IsError: true, Attempts: []requestcapture.Attempt{{UpstreamRequestID: fmt.Sprintf("upstream-%d", i)}}}
				require.NoError(t, store.SaveRecord(ctx, r))
				// Emulate malformed legacy attempt JSON while keeping structured identity.
				require.NoError(t, db.Model(&RequestCaptureRecord{}).Where("id = ?", r.ID).Update("data", fmt.Sprintf(`{"id":%q,"task_id":%q,"instance_id":"instance-a","request_id":%q,"created_at":%q,"finished_at":%q,"is_error":true,"attempts":%s}`, r.ID, taskID, r.RequestID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), shape)).Error)
				for _, rid := range []string{r.RequestID, fmt.Sprintf("upstream-%d", i)} {
					rows, err := store.Records(ctx, taskID, rid, true, 25, 0)
					require.NoError(t, err)
					require.Len(t, rows, 1)
					require.Equal(t, r.ID, rows[0].ID)
				}
				_, err = store.Record(ctx, taskID, r.ID)
				require.NoError(t, err)
				rows, err := store.Records(ctx, otherID, r.RequestID, true, 25, 0)
				require.NoError(t, err)
				require.Empty(t, rows)
			}
			rows, err := store.Records(ctx, taskID, "client-id", true, 100, 0)
			require.NoError(t, err)
			require.Len(t, rows, 4)
			for _, rid := range []string{"session-id", "thread-id"} {
				rows, err = store.Records(ctx, taskID, rid, true, 100, 0)
				require.NoError(t, err)
				require.Len(t, rows, 4)
			}
			err = store.DeleteTask(ctx, "wrong-instance", taskID)
			require.NoError(t, err)
			_, err = store.Task(ctx, "instance-a", taskID)
			require.NoError(t, err)
			require.NoError(t, store.DeleteTask(ctx, "instance-a", taskID))
			rows, err = store.Records(ctx, taskID, "", false, 100, 0)
			require.NoError(t, err)
			require.Empty(t, rows)
			var lookupCount int64
			require.NoError(t, db.Model(&RequestCaptureLookup{}).Count(&lookupCount).Error)
			require.Zero(t, lookupCount)
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			_, err = store.Tasks(cancelled, "instance-a", 25, 0)
			require.Error(t, err)
		})
	}
}
