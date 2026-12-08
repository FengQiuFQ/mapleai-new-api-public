package model

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/glebarez/sqlite"
	mysqlconfig "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func smallStoreFixture(t *testing.T, dialect string) *SmallRequestStore {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open("file:small_" + uuid.NewString() + "?mode=memory&cache=shared&_pragma=busy_timeout(5000)")
	case "mysql", "mysql_found_rows":
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dsn == "" {
			t.Skip("TEST_MYSQL_DSN is not configured")
		}
		config, err := mysqlconfig.ParseDSN(dsn)
		require.NoError(t, err)
		config.ClientFoundRows = dialect == "mysql_found_rows"
		driver = mysql.Open(config.FormatDSN())
	case "postgres":
		dsn := os.Getenv("TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not configured")
		}
		driver = postgres.Open(dsn)
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "small_test_"}})
	require.NoError(t, err)
	sql, err := db.DB()
	require.NoError(t, err)
	sql.SetMaxOpenConns(5)
	t.Cleanup(func() { require.NoError(t, sql.Close()) })
	tables := SmallRequestMigrationModels()
	require.NoError(t, db.Migrator().DropTable(tables...))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(tables...)) })
	for range 2 {
		require.NoError(t, db.AutoMigrate(tables...))
	}
	return &SmallRequestStore{DB: db}
}
func preparedSmallFixture(t *testing.T, seen time.Time, requestID, response string) requestcapture.PreparedSmallExchange {
	t.Helper()
	exchange := requestcapture.SmallExchange{StartedAt: seen, Method: http.MethodPost, Path: "/v1/chat/completions?api_key=credential-fixture", UserID: 11, APIKeyID: 12, GroupID: 13, RequestHeaders: http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer credential-fixture"}}, ResponseHeaders: http.Header{"Content-Type": {"application/json"}}, RequestBody: []byte(`{"model":"fixture-model","messages":[{"role":"user","content":"hello"}],"api_key":"credential-fixture"}`), ResponseBody: []byte(fmt.Sprintf(`{"answer":%q,"api_key":"credential-fixture"}`, response)), Status: 200, Usage: requestcapture.SmallUsage{RequestID: requestID, Model: "fixture-model", InputTokens: 999, OutputTokens: 5, ActualCost: "0.00000001", Settlement: "settled"}}
	prepared, reason := requestcapture.PrepareSmallExchange(exchange, nil)
	require.Empty(t, reason)
	return prepared
}
func TestSmallRequestStoreDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "mysql_found_rows", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			store := smallStoreFixture(t, dialect)
			ctx := context.Background()
			require.True(t, store.Ready(ctx))
			// The first sample is just outside a precise 24-hour cutoff, in the same
			// hourly bucket as the independently dated live occurrence.
			now := time.Now().UTC()
			seen := now.Add(-23*time.Hour - 40*time.Minute).Truncate(time.Hour).Add(10 * time.Minute)
			if seen.Before(now.Add(-24 * time.Hour)) {
				seen = seen.Add(time.Hour)
			}
			first := preparedSmallFixture(t, seen, "first-private-id", "response-0")
			second := preparedSmallFixture(t, seen.Add(2*time.Minute), "second-id", "response-0")
			require.NoError(t, store.Save(ctx, first))
			require.NoError(t, store.Save(ctx, second))
			list, err := store.List(ctx, requestcapture.SmallFilter{Limit: 25})
			require.NoError(t, err)
			require.Len(t, list, 1)
			require.EqualValues(t, 2, list[0].RepeatCount)
			var blobs int64
			require.NoError(t, store.DB.Model(&SmallRequestBlob{}).Count(&blobs).Error)
			require.LessOrEqual(t, blobs, int64(4))
			detail, err := store.Detail(ctx, list[0].ID)
			require.NoError(t, err)
			raw, err := common.Marshal(detail)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "credential-fixture")
			require.Contains(t, detail.Curl, "https://example.invalid")
			require.Equal(t, "0.00000002", detail.Record.ActualCost)
			trimmed, err := store.detailAt(ctx, list[0].ID, seen.Add(time.Minute))
			require.NoError(t, err)
			require.EqualValues(t, 1, trimmed.Record.RepeatCount)
			require.Nil(t, trimmed.Record.Data.FirstUsage)
			require.Empty(t, trimmed.Record.Data.RequestVolatileHeaders)
			require.Nil(t, trimmed.Responses[0].Data.Usage)
			for index := 1; index <= 7; index++ {
				p := preparedSmallFixture(t, seen.Add(time.Duration(index+2)*time.Minute), fmt.Sprintf("request-%d", index), fmt.Sprintf("response-%d", index))
				require.NoError(t, store.Save(ctx, p))
			}
			detail, err = store.Detail(ctx, list[0].ID)
			require.NoError(t, err)
			require.Len(t, detail.Responses, 5)
			require.Contains(t, detail.Responses[0].Body, "response-0")
			require.EqualValues(t, 3, detail.Record.OmittedResponses)
			stats, err := store.Stats(ctx)
			require.NoError(t, err)
			require.EqualValues(t, 9, stats.Requests)
			require.EqualValues(t, 8, stats.Duplicates)
			require.Greater(t, stats.StoredBytes, int64(0))
			var actual int64
			require.NoError(t, store.DB.Model(&SmallRequestBlob{}).Select("COALESCE(SUM(stored_size),0)").Scan(&actual).Error)
			require.Equal(t, actual, stats.StoredBytes)
			// Concurrent nodes share quota/reference ownership, not a process-only counter.
			var workers sync.WaitGroup
			failures := make(chan error, 6)
			for index := 0; index < 6; index++ {
				workers.Add(1)
				go func(index int) {
					defer workers.Done()
					p := second
					p.StartedAt = seen.Add(20 * time.Minute)
					p.Usage.RequestID = fmt.Sprintf("concurrent-%d", index)
					failures <- store.Save(ctx, p)
				}(index)
			}
			workers.Wait()
			close(failures)
			for err := range failures {
				require.NoError(t, err)
			}
			require.NoError(t, store.Clear(ctx))
			require.NoError(t, store.Save(ctx, second))
			list, err = store.List(ctx, requestcapture.SmallFilter{Limit: 25})
			require.NoError(t, err)
			require.Empty(t, list, "a queued pre-clear copy must not repopulate any node")
			require.NoError(t, store.DB.Model(&SmallRequestState{}).Where("id = ?", 1).Update("stored_bytes", requestcapture.SmallStoredBytesLimit).Error)
			fresh := preparedSmallFixture(t, time.Now().Add(time.Millisecond), "quota-request", "quota-response")
			require.ErrorIs(t, store.Save(ctx, fresh), requestcapture.ErrSmallQuotaFull)
			var occurrences int64
			require.NoError(t, store.DB.Model(&SmallRequestOccurrence{}).Count(&occurrences).Error)
			require.Zero(t, occurrences, "quota failure rolls back the entire occurrence and blob refs")
			require.NoError(t, store.Clear(ctx))
			fresh.StartedAt = time.Now().Add(time.Millisecond)
			require.NoError(t, store.Save(ctx, fresh))
			require.NoError(t, store.Cleanup(ctx, time.Now().Add(25*time.Hour)))
			stats, err = store.Stats(ctx)
			require.NoError(t, err)
			require.Zero(t, stats.StoredBytes)
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			require.ErrorIs(t, store.Save(cancelled, fresh), context.Canceled)
		})
	}
}

func TestSmallRequestCleanupExpiredResponseDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "mysql_found_rows", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			store := smallStoreFixture(t, dialect)
			ctx := context.Background()
			seen := time.Now().Add(-time.Hour).Truncate(time.Hour).Add(10 * time.Minute)
			first := preparedSmallFixture(t, seen, "old-request", "old-response")
			live := preparedSmallFixture(t, seen.Add(time.Minute), "live-request", "live-response")
			require.NoError(t, store.Save(ctx, first))
			require.NoError(t, store.Save(ctx, live))
			cutoff := seen.Add(30 * time.Second)
			require.NoError(t, store.Cleanup(ctx, cutoff.Add(24*time.Hour)))
			var records []SmallRequestRecord
			require.NoError(t, store.DB.Find(&records).Error)
			require.Len(t, records, 1)
			detail, err := store.detailAt(ctx, records[0].ID, cutoff)
			require.NoError(t, err)
			require.EqualValues(t, 1, detail.Record.RepeatCount)
			require.Len(t, detail.Responses, 1)
			require.Contains(t, detail.Responses[0].Body, "live-response")
			require.NotContains(t, detail.Responses[0].Body, "old-response")
			var stale int64
			require.NoError(t, store.DB.Model(&SmallRequestResponse{}).Where("fingerprint = ?", first.ResponseFingerprint).Count(&stale).Error)
			require.Zero(t, stale)
			require.NoError(t, store.DB.Model(&SmallRequestBlob{}).Where("hash = ?", first.ResponseBodyBlob.Hash).Count(&stale).Error)
			require.Zero(t, stale)
			stored, err := store.StoredBytes(ctx)
			require.NoError(t, err)
			var actual int64
			require.NoError(t, store.DB.Model(&SmallRequestBlob{}).Select("COALESCE(SUM(stored_size),0)").Scan(&actual).Error)
			require.Equal(t, actual, stored)
		})
	}
}
