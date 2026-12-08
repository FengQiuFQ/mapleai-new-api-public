package model

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	mysqlconfig "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func appContentTestDB(t *testing.T, dialect string) *gorm.DB {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		driver = sqlite.Open(filepath.Join(t.TempDir(), "app-content.db") + "?_pragma=busy_timeout(10000)")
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
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "app_content_test_"}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	previous := DB
	DB = db
	models := append([]any{&User{}}, AppContentMigrationModels()...)
	t.Cleanup(func() {
		assert.NoError(t, db.Migrator().DropTable(models...))
		DB = previous
		assert.NoError(t, sqlDB.Close())
	})
	require.False(t, db.Migrator().HasTable(&User{}), "use an empty disposable fixture")
	require.NoError(t, db.AutoMigrate(&User{}))
	legacy := User{Username: "pre-app-content", AffCode: "pre-app-content", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&legacy).Error)
	for _, entity := range AppContentMigrationModels() {
		require.False(t, db.Migrator().HasTable(entity))
		require.NoError(t, db.AutoMigrate(entity))
	}
	for range 2 {
		require.NoError(t, db.AutoMigrate(models...))
	}
	var retained User
	require.NoError(t, db.First(&retained, legacy.Id).Error)
	assert.Equal(t, legacy.Username, retained.Username, "adding the new tables preserves existing accounts")
	return db
}

func TestAppShareDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "mysql_found_rows", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := appContentTestDB(t, dialect)
			ctx := context.Background()
			owner := User{Username: "share-owner", AffCode: "share-owner", Status: common.UserStatusEnabled, SubsiteID: 7}
			other := User{Username: "share-other", AffCode: "share-other", Status: common.UserStatusEnabled, SubsiteID: 7}
			rateOwner := User{Username: "share-rate", AffCode: "share-rate", Status: common.UserStatusEnabled}
			quotaOwner := User{Username: "share-quota", AffCode: "share-quota", Status: common.UserStatusEnabled}
			for _, user := range []*User{&owner, &other, &rateOwner, &quotaOwner} {
				require.NoError(t, db.Create(user).Error)
			}
			input := AppShareInput{Title: " Conversation ", Format: "maple_chat_v1", Messages: []AppShareMessage{{Role: "user", Content: "<script>alert('x')</script>", CreatedAt: 1}}, ExpiresIn: 604800}
			row, err := CreateAppShare(ctx, 7, owner.Id, input)
			require.NoError(t, err)
			require.True(t, validAppShareID(row.ID))
			require.Equal(t, "Conversation", row.Title)
			require.Equal(t, row.CreatedAt+604800, row.ExpiresAt)
			_, messages, err := ReadPublicAppShare(ctx, 7, row.ID)
			require.NoError(t, err)
			require.Equal(t, input.Messages, messages)
			_, _, err = ReadPublicAppShare(ctx, 0, row.ID)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			rows, err := ListAppShares(ctx, 7, owner.Id)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.EqualValues(t, 1, rows[0].Views)
			require.Empty(t, rows[0].Messages)
			rows, err = ListAppShares(ctx, 7, other.Id)
			require.NoError(t, err)
			require.Empty(t, rows)
			require.ErrorIs(t, RevokeAppShare(ctx, 0, owner.Id, row.ID), gorm.ErrRecordNotFound)
			require.ErrorIs(t, RevokeAppShare(ctx, 7, other.Id, row.ID), gorm.ErrRecordNotFound)
			require.NoError(t, RevokeAppShare(ctx, 7, owner.Id, row.ID))
			_, _, err = ReadPublicAppShare(ctx, 7, row.ID)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			var revoked AppShare
			require.NoError(t, db.First(&revoked, "id = ?", row.ID).Error)
			require.Equal(t, "[]", string(revoked.Messages))
			row, err = CreateAppShare(ctx, 7, owner.Id, input)
			require.NoError(t, err)
			require.NoError(t, db.Model(row).Update("expires_at", common.GetTimestamp()).Error)
			_, _, err = ReadPublicAppShare(ctx, 7, row.ID)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			_, err = CreateAppShare(ctx, 0, owner.Id, input)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			for range AppShareMinuteLimit - 1 {
				_, err := CreateAppShare(ctx, 0, rateOwner.Id, input)
				require.NoError(t, err)
			}
			var success atomic.Int64
			rejected := make(chan error, 12)
			var wait sync.WaitGroup
			for range 12 {
				wait.Add(1)
				go func() {
					defer wait.Done()
					if _, err := CreateAppShare(ctx, 0, rateOwner.Id, input); err == nil {
						success.Add(1)
					} else {
						rejected <- err
					}
				}()
			}
			wait.Wait()
			close(rejected)
			for err := range rejected {
				require.ErrorIs(t, err, ErrAppShareLimit, "concurrent rejections are quota decisions, not transient database failures")
			}
			require.EqualValues(t, 1, success.Load(), "concurrent creations share one durable quota boundary")
			var recent int64
			require.NoError(t, db.Model(&AppShare{}).Where("user_id = ?", rateOwner.Id).Count(&recent).Error)
			require.EqualValues(t, AppShareMinuteLimit, recent)
			rateShares, err := ListAppShares(ctx, 0, rateOwner.Id)
			require.NoError(t, err)
			for _, share := range rateShares {
				require.NoError(t, RevokeAppShare(ctx, 0, rateOwner.Id, share.ID))
			}
			_, err = CreateAppShare(ctx, 0, rateOwner.Id, input)
			require.ErrorIs(t, err, ErrAppShareLimit, "revocation must not bypass the durable minute limit")
			for i := range AppShareMaxSaved {
				require.NoError(t, db.Create(&AppShare{ID: fmt.Sprintf("saved-%d", i), UserID: quotaOwner.Id, Title: "old", Format: "maple_chat_v1", Messages: "[]", CreatedAt: common.GetTimestamp() - 120}).Error)
			}
			_, err = CreateAppShare(ctx, 0, quotaOwner.Id, input)
			require.ErrorIs(t, err, ErrAppShareCountLimit)
		})
	}
}

func TestAppShareInputBoundary(t *testing.T) {
	valid := AppShareInput{Title: "Chat", Format: "maple_chat_v1", Messages: []AppShareMessage{{Role: "assistant", Content: "Hello"}}}
	for _, ttl := range []int64{0, 86400, 604800, 2592000} {
		valid.ExpiresIn = ttl
		_, err := validateAppShare(valid)
		require.NoError(t, err)
	}
	for _, mutate := range []func(*AppShareInput){
		func(v *AppShareInput) { v.Title = " " },
		func(v *AppShareInput) { v.Title = strings.Repeat("界", 201) },
		func(v *AppShareInput) { v.Format = "raw_tools" },
		func(v *AppShareInput) { v.ExpiresIn = -1 },
		func(v *AppShareInput) { v.ExpiresIn = 3600 },
		func(v *AppShareInput) { v.Messages = nil },
		func(v *AppShareInput) { v.Messages = []AppShareMessage{{Role: "tool", Content: "secret"}} },
		func(v *AppShareInput) {
			v.Messages = []AppShareMessage{{Role: "user", Content: strings.Repeat("a", AppShareMaxBodyBytes)}}
		},
	} {
		input := valid
		mutate(&input)
		_, err := validateAppShare(input)
		require.ErrorIs(t, err, ErrAppShareInput)
	}
	require.False(t, validAppShareID("s_predictable"))
}

func appReleaseFixture() AppReleaseConfig {
	return AppReleaseConfig{Enabled: true, Latest: &AppRelease{VersionName: "v1.1.0", VersionCode: 2026120701, PublishedAt: 1796600000, Notes: "Release notes", APK: AppReleaseAPK{URL: "https://downloads.example.com/MapleCode.apk", Size: 12345, SHA256: strings.Repeat("A", 64)}, SigningCertSHA256: strings.Repeat("B", 64)}, MinSupportedVersionCode: 2026120601}
}

func TestAppReleaseDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "mysql_found_rows", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			appContentTestDB(t, dialect)
			ctx := context.Background()
			config, err := LoadAppReleaseConfig(ctx, "android:stable")
			require.NoError(t, err)
			require.False(t, config.Enabled)
			require.Nil(t, config.Latest)
			config, err = SaveAppReleaseConfig(ctx, "android:stable", appReleaseFixture())
			require.NoError(t, err)
			require.EqualValues(t, 1, config.Revision)
			require.Equal(t, "1.1.0", config.Latest.VersionName)
			require.Equal(t, strings.Repeat("a", 64), config.Latest.APK.SHA256)
			loaded, err := LoadAppReleaseConfig(ctx, "android:stable")
			require.NoError(t, err)
			require.Equal(t, config, loaded)
			_, err = SaveAppReleaseConfig(ctx, "android:stable", appReleaseFixture())
			require.ErrorIs(t, err, ErrAppReleaseConflict)
			loaded.Enabled = false
			updated, err := SaveAppReleaseConfig(ctx, "android:stable", *loaded)
			require.NoError(t, err)
			require.EqualValues(t, 2, updated.Revision)
			_, err = SaveAppReleaseConfig(ctx, "android:stable", *loaded)
			require.ErrorIs(t, err, ErrAppReleaseConflict)
			beta, err := LoadAppReleaseConfig(ctx, "android:beta")
			require.NoError(t, err)
			require.Nil(t, beta.Latest)
		})
	}
}

func TestAppReleaseRejectsIncompleteArtifact(t *testing.T) {
	for _, mutate := range []func(*AppReleaseConfig){
		func(v *AppReleaseConfig) { v.Latest = nil },
		func(v *AppReleaseConfig) { v.Latest.VersionName = "latest" },
		func(v *AppReleaseConfig) { v.Latest.APK.URL = "http://downloads.example.com/app.apk" },
		func(v *AppReleaseConfig) { v.Latest.APK.URL = "https://127.0.0.1/app.apk" },
		func(v *AppReleaseConfig) { v.Latest.APK.URL = "https://user:password@example.com/app.apk" },
		func(v *AppReleaseConfig) { v.Latest.APK.SHA256 = "missing" },
		func(v *AppReleaseConfig) { v.Latest.SigningCertSHA256 = "" },
		func(v *AppReleaseConfig) { v.Latest.APK.Size = 0 },
		func(v *AppReleaseConfig) { v.Latest.PublishedAt = 1 << 62 },
		func(v *AppReleaseConfig) { v.MinSupportedVersionCode = v.Latest.VersionCode + 1 },
	} {
		config := appReleaseFixture()
		mutate(&config)
		require.ErrorIs(t, ValidateAppReleaseConfig(&config), ErrAppReleaseInput)
	}
	_, err := AppReleaseSlot("ios", "stable")
	require.ErrorIs(t, err, ErrAppReleaseInput)
}
