package model

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	sqlmysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func groupNotificationMatrixFixture(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	name := fmt.Sprintf("group_watch_%d", time.Now().UnixNano())
	if dialect == "sqlite" {
		driver = sqlite.Open(t.TempDir() + "/groups.db?_pragma=busy_timeout(30000)&_pragma=journal_mode(WAL)&_txlock=immediate")
	} else {
		dsn := os.Getenv("TEST_MYSQL_DSN")
		if dialect == "postgres" {
			dsn = os.Getenv("TEST_POSTGRES_DSN")
		}
		if dsn == "" {
			t.Skip("isolated " + dialect + " fixture is not configured")
		}
		var adminDriver gorm.Dialector
		if dialect == "mysql" {
			adminDriver = mysql.Open(dsn)
		} else {
			adminDriver = postgres.Open(dsn)
		}
		admin, err := gorm.Open(adminDriver, &gorm.Config{})
		require.NoError(t, err)
		adminSQL, err := admin.DB()
		require.NoError(t, err)
		if dialect == "mysql" {
			require.NoError(t, admin.Exec("CREATE DATABASE "+name).Error)
			config, err := sqlmysql.ParseDSN(dsn)
			require.NoError(t, err)
			config.DBName = name
			driver = mysql.Open(config.FormatDSN())
			t.Cleanup(func() {
				require.NoError(t, admin.Exec("DROP DATABASE "+name).Error)
				require.NoError(t, adminSQL.Close())
			})
		} else {
			require.NoError(t, admin.Exec("CREATE SCHEMA "+name).Error)
			parsed, err := url.Parse(dsn)
			require.NoError(t, err)
			query := parsed.Query()
			query.Set("search_path", name)
			parsed.RawQuery = query.Encode()
			driver = postgres.Open(parsed.String())
			t.Cleanup(func() {
				require.NoError(t, admin.Exec("DROP SCHEMA "+name+" CASCADE").Error)
				require.NoError(t, adminSQL.Close())
			})
		}
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	previousDB, previousType := DB, common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	t.Cleanup(func() { DB = previousDB; common.SetMainDatabaseType(previousType); require.NoError(t, sqlDB.Close()) })
	var version string
	versionQuery := "SELECT version()"
	if dialect == "sqlite" {
		versionQuery = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database: %s %s", dialect, version)
	return db
}

func TestGroupNotificationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := groupNotificationMatrixFixture(t, dialect)
			// Simulate an existing release database before adding the four new tables.
			require.NoError(t, db.AutoMigrate(&User{}))
			owner := User{Username: "existing-owner", AffCode: "existing-owner", Email: "fixture@example.test", Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&owner).Error)
			entities := []any{&GroupNotificationPreference{}, &GroupNotificationSubscription{}, &GroupNotificationEvent{}, &GroupNotificationDelivery{}, &GroupNotificationHealthMetric{}}
			for range 2 {
				require.NoError(t, db.AutoMigrate(entities...))
			}
			var preserved User
			require.NoError(t, db.First(&preserved, owner.Id).Error)
			require.Equal(t, owner.Email, preserved.Email)
			ctx := context.Background()
			require.NoError(t, SetGroupNotificationSubscription(ctx, owner.Id, "public/group", true, 100))
			require.NoError(t, InitializeGroupNotificationBaseline(ctx, owner.Id, "public/group", "price-a", "available", 100))
			var sub GroupNotificationSubscription
			require.NoError(t, db.Where("user_id = ?", owner.Id).First(&sub).Error)
			_, err := SaveGroupNotificationPreference(ctx, owner.Id, map[string]any{"bark": true}, 100)
			require.NoError(t, err)
			var observers sync.WaitGroup
			results := make(chan error, 8)
			for range 8 {
				observers.Go(func() { results <- ObserveGroupNotification(ctx, sub, "price-b", "unavailable", 101) })
			}
			observers.Wait()
			close(results)
			for err := range results {
				require.NoError(t, err)
			}
			var events []GroupNotificationEvent
			var deliveries []GroupNotificationDelivery
			require.NoError(t, db.Find(&events).Error)
			require.NoError(t, db.Order("id").Find(&deliveries).Error)
			require.Len(t, events, 2, "concurrent observers create each event once")
			require.Len(t, deliveries, 4, "one email/Bark delivery per event")
			var claims atomic.Int64
			var claimers sync.WaitGroup
			claimErrors := make(chan error, 8)
			for index := range 8 {
				claimers.Go(func() {
					claimed, err := ClaimGroupNotificationDelivery(ctx, deliveries[0].ID, fmt.Sprintf("claim-%d", index), 102)
					if claimed {
						claims.Add(1)
					}
					claimErrors <- err
				})
			}
			claimers.Wait()
			close(claimErrors)
			for err := range claimErrors {
				require.NoError(t, err)
			}
			require.EqualValues(t, 1, claims.Load())
			saved, err := SaveGroupNotificationPreference(ctx, owner.Id, map[string]any{"enabled": false, "price_changes": false}, 103)
			require.NoError(t, err)
			require.False(t, saved.Enabled)
			require.False(t, saved.PriceChanges)
			var pending int64
			require.NoError(t, db.Model(&GroupNotificationDelivery{}).Where("state = ?", "pending").Count(&pending).Error)
			require.Zero(t, pending)
			t.Run("minute source receipts are idempotent across restart", func(t *testing.T) {
				metric := GroupNotificationHealthMetric{GroupName: "public/group", MinuteTs: 6000, SourceID: "source-one", RequestCount: 5, SuccessCount: 1}
				require.NoError(t, UpsertGroupNotificationHealthMetric(ctx, &metric))
				require.NoError(t, UpsertGroupNotificationHealthMetric(ctx, &metric))
				metric.RequestCount = 6
				metric.SuccessCount = 2
				require.NoError(t, UpsertGroupNotificationHealthMetric(ctx, &metric))
				metric.RequestCount = 5
				metric.SuccessCount = 1
				require.NoError(t, UpsertGroupNotificationHealthMetric(ctx, &metric))
				metric.SourceID = "source-two"
				metric.RequestCount = 3
				metric.SuccessCount = 3
				require.NoError(t, UpsertGroupNotificationHealthMetric(ctx, &metric))
				var persisted []GroupNotificationHealthMetric
				require.NoError(t, db.Session(&gorm.Session{NewDB: true}).Find(&persisted).Error)
				require.Len(t, persisted, 2)
				var requests, successes int64
				for _, row := range persisted {
					requests += row.RequestCount
					successes += row.SuccessCount
				}
				require.EqualValues(t, 9, requests)
				require.EqualValues(t, 5, successes)
			})
			t.Run("preference save serializes enqueue with and without an existing row", func(t *testing.T) {
				for _, existing := range []bool{false, true} {
					t.Run(fmt.Sprint(existing), func(t *testing.T) {
						userID := owner.Id + 100
						if existing {
							userID++
						}
						require.NoError(t, ActivateGroupNotificationSubscription(ctx, userID, "race-group", "old", "available", 200))
						if existing {
							_, err := SaveGroupNotificationPreference(ctx, userID, map[string]any{"price_changes": true}, 200)
							require.NoError(t, err)
						}
						var observed GroupNotificationSubscription
						require.NoError(t, db.Where("user_id = ?", userID).First(&observed).Error)
						entered, release := make(chan struct{}), make(chan struct{})
						var enteredOnce, releaseOnce sync.Once
						const callback = "fixture:group-enqueue-serialization"
						require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
							if event, ok := tx.Statement.Dest.(*GroupNotificationEvent); ok && event.UserID == userID {
								enteredOnce.Do(func() { close(entered) })
								<-release
							}
						}))
						t.Cleanup(func() { releaseOnce.Do(func() { close(release) }); db.Callback().Create().Remove(callback) })
						observedDone := make(chan error, 1)
						go func() { observedDone <- ObserveGroupNotification(ctx, observed, "new", "available", 201) }()
						select {
						case <-entered:
						case err := <-observedDone:
							t.Fatalf("observer exited early: %v", err)
						case <-time.After(5 * time.Second):
							t.Fatal("observer did not enqueue")
						}
						savedDone := make(chan error, 1)
						go func() {
							_, err := SaveGroupNotificationPreference(ctx, userID, map[string]any{"price_changes": false}, 202)
							savedDone <- err
						}()
						select {
						case err := <-savedDone:
							t.Fatalf("preference overtook an in-flight enqueue: %v", err)
						case <-time.After(50 * time.Millisecond):
						}
						releaseOnce.Do(func() { close(release) })
						require.NoError(t, <-observedDone)
						require.NoError(t, <-savedDone)
						require.NoError(t, db.Callback().Create().Remove(callback))
						_, err := SaveGroupNotificationPreference(ctx, userID, map[string]any{"price_changes": true}, 203)
						require.NoError(t, err)
						var pending int64
						require.NoError(t, db.Model(&GroupNotificationDelivery{}).Where("user_id = ? AND state = ?", userID, "pending").Count(&pending).Error)
						require.Zero(t, pending)
					})
				}
			})

			// Repeating the migration preserves the active subscription and unique indexes.
			for range 2 {
				require.NoError(t, db.AutoMigrate(entities...))
			}
			var repeated GroupNotificationSubscription
			require.NoError(t, db.First(&repeated, sub.ID).Error)
			require.True(t, repeated.Active)
			require.Equal(t, sub.Sequence+1, repeated.Sequence)
			require.NoError(t, SetGroupNotificationSubscription(ctx, owner.Id, "public/group", true, 104))
			var subscriptions int64
			require.NoError(t, db.Model(&GroupNotificationSubscription{}).Where("user_id = ?", owner.Id).Count(&subscriptions).Error)
			require.EqualValues(t, 1, subscriptions)
		})
	}
}
