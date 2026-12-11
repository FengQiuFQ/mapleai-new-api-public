package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestCyberPolicyDatabaseMatrix(t *testing.T) {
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "cyber_fixture_"}})
			require.NoError(t, err)
			versionSQL := "SELECT version()"
			if dialect == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			var version string
			require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
			t.Logf("database version: %s", version)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB, previousRedis := DB, common.RedisEnabled
			DB, common.RedisEnabled = db, false
			entities := []any{&CyberPolicyEvent{}, &UserSession{}, &UserAccessToken{}, &User{}}
			require.NoError(t, db.Migrator().DropTable(entities...))
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(entities...))
				DB, common.RedisEnabled = previousDB, previousRedis
				assert.NoError(t, connection.Close())
			})
			// Upgrade an existing account schema, then repeat startup migration.
			require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &UserAccessToken{}))
			user := User{Username: "cyber-member", AffCode: "cyber-member", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, SubsiteID: 9}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.AutoMigrate(&CyberPolicyEvent{}))
			require.NoError(t, db.AutoMigrate(&CyberPolicyEvent{}))
			policy := types.CyberPolicySettings{Enabled: true, BanThreshold: 3, WindowMinutes: 60, NotifyEvery: 2, NotifyOnBan: true}
			event := CyberPolicyEvent{UserID: user.Id, SubsiteID: 9, RouteGroup: "enterprise", ChannelID: 25, Model: "gpt-test", Category: "cyber_policy", CreatedAt: time.Now().Unix(), RequestAuthVersion: user.AuthVersion}
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("first")))
			entry, err := RecordCyberPolicyEvent(context.Background(), event, types.CyberPolicySettings{})
			require.NoError(t, err)
			assert.Nil(t, entry)
			wrongTenant := event
			wrongTenant.SubsiteID = 10
			_, err = RecordCyberPolicyEvent(context.Background(), wrongTenant, policy)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			require.NotNil(t, entry)
			assert.EqualValues(t, 1, entry.TriggerCount)
			assert.Equal(t, "none", entry.DeliveryState)
			duplicate, err := RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			assert.Nil(t, duplicate)
			// The same user in another group does not consume this group's limit.
			other := event
			other.RouteGroup = "other"
			other.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("other")))
			entry, err = RecordCyberPolicyEvent(context.Background(), other, policy)
			require.NoError(t, err)
			assert.EqualValues(t, 1, entry.TriggerCount)
			// An expired-window event must not count toward the current window.
			old := event
			old.EventKey, old.CreatedAt = fmt.Sprintf("%x", sha256.Sum256([]byte("old"))), time.Now().Unix()-7200
			require.NoError(t, db.Create(&old).Error)
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("second")))
			entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			assert.EqualValues(t, 2, entry.TriggerCount)
			assert.Equal(t, "pending", entry.DeliveryState)
			assert.False(t, entry.Banned)
			// Password/security changes rotate auth versions, not policy counters.
			_, err = IncrementUserAuthVersionWithTx(db, user.Id)
			require.NoError(t, err)
			session := UserSession{SID: "cyber-session", UserID: user.Id, Status: UserSessionStatusActive}
			require.NoError(t, db.Create(&session).Error)
			require.NoError(t, db.Create(&UserAccessToken{UserId: user.Id, SubsiteID: 9, TokenHash: fmt.Sprintf("%x", sha256.Sum256([]byte("fixture")))}).Error)
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("third")))
			entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			require.NotNil(t, entry)
			assert.EqualValues(t, 3, entry.TriggerCount)
			assert.True(t, entry.Banned)
			assert.Equal(t, "pending", entry.DeliveryState, "the ban notice replaces, rather than duplicates, a periodic warning")
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, common.UserStatusDisabled, user.Status)
			assert.Greater(t, user.AuthVersion, entry.AuthVersion)
			require.NoError(t, db.First(&session).Error)
			assert.Equal(t, UserSessionStatusRevoked, session.Status)
			assert.Equal(t, "cyber_policy", session.RevokedReason)
			var personalTokens int64
			require.NoError(t, db.Model(&UserAccessToken{}).Where("user_id = ?", user.Id).Count(&personalTokens).Error)
			assert.Zero(t, personalTokens)
			// Restoring an account starts a new authentication generation.
			require.NoError(t, db.Model(&User{}).Where("id = ?", user.Id).Update("status", common.UserStatusEnabled).Error)
			event.RequestAuthVersion = entry.AuthVersion
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("late-before-ban")))
			late, err := RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			assert.Nil(t, late, "a pre-ban request must not consume a restored account's new cycle")
			event.RequestAuthVersion = user.AuthVersion
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("restored")))
			entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			assert.EqualValues(t, 1, entry.TriggerCount)
			assert.False(t, entry.Banned)
			// A failure inside account mutation rolls back the event and mail intent.
			fixtureErr := errors.New("fixture account mutation failure")
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register("cyber_fixture:fail_account", func(tx *gorm.DB) {
				if tx.Statement.Table == "cyber_fixture_users" {
					tx.AddError(fixtureErr)
				}
			}))
			policy.BanThreshold = 1
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("rollback")))
			_, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.ErrorIs(t, err, fixtureErr)
			require.NoError(t, db.Callback().Update().Remove("cyber_fixture:fail_account"))
			var rolledBack int64
			require.NoError(t, db.Model(&CyberPolicyEvent{}).Where("event_key = ?", event.EventKey).Count(&rolledBack).Error)
			assert.Zero(t, rolledBack)
			policy.NotifyEvery, policy.NotifyOnBan = 0, false
			event.EventKey = fmt.Sprintf("%x", sha256.Sum256([]byte("silent-ban")))
			entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			assert.True(t, entry.Banned)
			assert.Equal(t, "none", entry.DeliveryState)
			administrator := User{Username: "cyber-admin", AffCode: "cyber-admin", Role: common.RoleRootUser, Status: common.UserStatusEnabled, SubsiteID: 9}
			require.NoError(t, db.Create(&administrator).Error)
			event.UserID, event.EventKey = administrator.Id, fmt.Sprintf("%x", sha256.Sum256([]byte("admin")))
			entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
			require.NoError(t, err)
			assert.False(t, entry.Banned, "automatic policy enforcement must not lock out administrators")
			// Requests observed out of order still share the serialized decision window.
			outOfOrder := User{Username: "cyber-out-of-order", AffCode: "cyber-out-of-order", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, SubsiteID: 9}
			require.NoError(t, db.Create(&outOfOrder).Error)
			policy.BanThreshold = 3
			for i, observedAt := range []int64{time.Now().Unix(), time.Now().Unix() + 1, time.Now().Unix() - 1} {
				event.UserID, event.CreatedAt = outOfOrder.Id, observedAt
				event.EventKey = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "out-of-order-%d", i)))
				entry, err = RecordCyberPolicyEvent(context.Background(), event, policy)
				require.NoError(t, err)
				require.NotNil(t, entry)
				assert.EqualValues(t, i+1, entry.TriggerCount)
			}
			assert.True(t, entry.Banned)
		})
	}
}
