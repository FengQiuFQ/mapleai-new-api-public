package model

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAdminLogPrivacyDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_PRIVACY_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_PRIVACY_MYSQL_DSN is not configured")
				}
				config, err := mysqldriver.ParseDSN(dsn)
				require.NoError(t, err)
				require.Equal(t, "maple_privacy_test", config.DBName)
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_PRIVACY_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_PRIVACY_POSTGRES_DSN is not configured")
				}
				config, err := pgx.ParseConfig(dsn)
				require.NoError(t, err)
				require.Equal(t, "maple_privacy_test", config.Database)
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previousDB, previousLogDB := DB, LOG_DB
			previousType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			previousAdmin, previousMetadata := common.AdminActivityLoggingEnabled, common.ClientMetadataLoggingEnabled
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.AdminActivityLoggingEnabled, common.ClientMetadataLoggingEnabled = false, false
			t.Cleanup(func() {
				DB, LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousType, previousLogType)
				common.AdminActivityLoggingEnabled, common.ClientMetadataLoggingEnabled = previousAdmin, previousMetadata
				assert.NoError(t, db.Migrator().DropTable(&AuditLog{}, &Log{}, &UsageLogReceipt{}, &UserSession{}, &UserAccessToken{}, &SubsiteAuditLog{}, &OpsIncidentAction{}, &OpsIncident{}, &CryptoChainAudit{}, &User{}))
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&User{}, &AuditLog{}, &Log{}, &UsageLogReceipt{}, &UserSession{}, &UserAccessToken{}, &SubsiteAuditLog{}, &OpsIncident{}, &OpsIncidentAction{}, &CryptoChainAudit{}))
			users := []User{
				{Id: 910001, Username: "privacy-admin", Role: common.RoleAdminUser, Quota: 127, UsedQuota: 83, Setting: `{"record_ip_log":true}`, AffCode: "privacy-admin"},
				{Id: 910002, Username: "privacy-user", Role: common.RoleCommonUser, Quota: 241, UsedQuota: 39, AffCode: "privacy-user"},
			}
			require.NoError(t, db.Create(&users).Error)
			for _, role := range []int{common.RoleAdminUser, common.RoleRootUser} {
				require.NoError(t, RecordAuditLog(nil, AuditLog{
					UserId: users[0].Id, Username: users[0].Username, ActorRole: role,
					Category: AuditCategoryOperation, Action: "option.update", Success: true,
				}))
			}
			var count int64
			require.NoError(t, db.Model(&AuditLog{}).Count(&count).Error)
			assert.Zero(t, count, "administrator audit events are not retained")

			auditContext, _ := gin.CreateTestContext(nil)
			require.NoError(t, RecordAuditLog(auditContext, AuditLog{
				UserId: users[1].Id, Username: users[1].Username, ActorRole: common.RoleCommonUser,
				Category: AuditCategoryLogin, Ip: "192.0.2.10", UserAgent: "private-agent",
				Other: AuditOther{UserAgent: "private-agent"}, Success: true,
			}))
			var audit AuditLog
			require.NoError(t, db.First(&audit).Error)
			assert.Empty(t, audit.Ip)
			assert.Empty(t, audit.UserAgent)
			assert.Empty(t, audit.Other.UserAgent)
			assert.Equal(t, users[1].Id, audit.UserId, "regular account audit behavior is preserved")

			usage := &Log{UserId: users[0].Id, Type: LogTypeConsume, Ip: "192.0.2.11", Quota: 71, PromptTokens: 29, CompletionTokens: 13}
			require.NoError(t, createLog(usage))
			var storedUsage Log
			require.NoError(t, db.First(&storedUsage, usage.Id).Error)
			assert.Empty(t, storedUsage.Ip)
			assert.Equal(t, 71, storedUsage.Quota)
			assert.Equal(t, 29, storedUsage.PromptTokens)
			assert.Equal(t, 13, storedUsage.CompletionTokens)

			usageContext, _ := gin.CreateTestContext(httptest.NewRecorder())
			usageContext.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			usageContext.Request.RemoteAddr = "192.0.2.16:1000"
			usageContext.Set("username", users[0].Username)
			prepared, err := BuildConsumeLog(usageContext, users[0].Id, RecordConsumeLogParams{
				Quota: 71, PromptTokens: 29, CompletionTokens: 13, Other: NewLogOther(),
			})
			require.NoError(t, err)
			require.NotNil(t, prepared)
			assert.Empty(t, prepared.Ip, "transactional usage/outbox writes share the metadata policy")
			assert.Equal(t, 71, prepared.Quota)
			assert.Equal(t, 29, prepared.PromptTokens)
			assert.Equal(t, 13, prepared.CompletionTokens)

			now := time.Now().Unix()
			legacyIntent := &Log{UserId: users[0].Id, CreatedAt: now, Type: LogTypeConsume, Ip: "192.0.2.20", Quota: 37, PromptTokens: 19, CompletionTokens: 7, RequestId: "privacy-old-intent-" + dialect}
			require.NoError(t, LogWriteOnce(context.Background(), "privacy-old-event-"+dialect, legacyIntent))
			require.NoError(t, LogWriteOnce(context.Background(), "privacy-old-event-"+dialect, legacyIntent))
			var delivered Log
			require.NoError(t, db.Where("request_id = ?", legacyIntent.RequestId).First(&delivered).Error)
			assert.Empty(t, delivered.Ip, "old queued intents follow the current sink policy")
			assert.Equal(t, 37, delivered.Quota)
			assert.Equal(t, 19, delivered.PromptTokens)
			assert.Equal(t, 7, delivered.CompletionTokens)
			require.NoError(t, db.Model(&Log{}).Where("request_id = ?", legacyIntent.RequestId).Count(&count).Error)
			assert.EqualValues(t, 1, count)
			legacyIntent.Quota++
			require.ErrorIs(t, LogWriteOnce(context.Background(), "privacy-old-event-"+dialect, legacyIntent), ErrUsageLogConflict)
			session := newTestUserSession("privacy-session-"+dialect, users[0].Id, now)
			expectedHash := strings.Repeat("b", 64)
			session.RefreshHash = expectedHash
			require.NoError(t, createUserSessionWithTx(db, session))
			var storedSession UserSession
			require.NoError(t, db.First(&storedSession, "sid = ?", session.SID).Error)
			assert.Empty(t, storedSession.IP)
			assert.Empty(t, storedSession.UserAgent)
			assert.Equal(t, expectedHash, storedSession.RefreshHash)
			assert.Equal(t, UserSessionStatusActive, storedSession.Status)
			assert.Equal(t, session.ExpiresAt, storedSession.ExpiresAt)

			token := &UserAccessToken{UserId: users[0].Id, TokenHash: strings.Repeat("a", 64), LastUsedIp: "192.0.2.12"}
			require.NoError(t, db.Create(token).Error)
			require.NoError(t, TouchUserAccessToken(token.Id, "192.0.2.13", now))
			var storedToken UserAccessToken
			require.NoError(t, db.First(&storedToken, token.Id).Error)
			assert.Empty(t, storedToken.LastUsedIp)
			assert.Equal(t, token.TokenHash, storedToken.TokenHash)

			UpdateUserLastLoginAt(users[0].Id)
			UpdateUserLastLoginAt(users[1].Id)
			var admin, user User
			require.NoError(t, db.First(&admin, users[0].Id).Error)
			require.NoError(t, db.First(&user, users[1].Id).Error)
			assert.Zero(t, admin.LastLoginAt)
			assert.Positive(t, user.LastLoginAt)
			assert.Equal(t, users[0].Quota, admin.Quota)
			assert.Equal(t, users[0].UsedQuota, admin.UsedQuota)
			assert.Equal(t, users[0].Role, admin.Role)
			assert.Equal(t, users[1].Quota, user.Quota)

			require.NoError(t, recordSubsiteAudit(db, 1, users[0].Id, "site.update", "site", "1", ""))
			require.NoError(t, db.Model(&SubsiteAuditLog{}).Count(&count).Error)
			assert.Zero(t, count)
			require.NoError(t, recordSubsiteAudit(db, 1, users[1].Id, "subsite.application.submit", "application", "1", "opening fee quota 88"))
			require.NoError(t, db.Model(&SubsiteAuditLog{}).Count(&count).Error)
			assert.EqualValues(t, 1, count, "ordinary applicant financial evidence is retained")

			incident := &OpsIncident{Revision: 1, CreatedAt: now}
			require.NoError(t, db.Create(incident).Error)
			resolved, err := SetOpsIncidentResolution(context.Background(), incident.ID, 1, true, users[0].Id)
			require.NoError(t, err)
			assert.True(t, resolved.Resolved)
			assert.EqualValues(t, 2, resolved.Revision)
			assert.Zero(t, resolved.ResolvedBy)
			require.NoError(t, db.Model(&OpsIncidentAction{}).Count(&count).Error)
			assert.Zero(t, count, "incident resolution works without retaining the administrator action")
			require.NoError(t, recordCryptoChainAudit(db, CryptoChainAudit{ActorID: users[0].Id, Action: "configure"}))
			require.NoError(t, db.Model(&CryptoChainAudit{}).Count(&count).Error)
			assert.Zero(t, count)

			RecordTopupLog(users[0].Id, common.NewMessage("privacy top-up receipt"), "192.0.2.14", "alipay", "alipay")
			var topup Log
			require.NoError(t, db.Where("type = ?", LogTypeTopup).First(&topup).Error)
			assert.Empty(t, topup.Ip)
			assert.NotContains(t, topup.Other, "192.0.2.14")
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(topup.Other, &other))
			adminInfo, ok := other["admin_info"].(map[string]any)
			require.True(t, ok)
			assert.Empty(t, adminInfo["caller_ip"])
			assert.Empty(t, adminInfo["server_ip"])

			common.AdminActivityLoggingEnabled, common.ClientMetadataLoggingEnabled = true, true
			require.NoError(t, RecordAuditLog(nil, AuditLog{
				UserId: users[0].Id, Username: users[0].Username, ActorRole: common.RoleRootUser,
				Category: AuditCategoryOperation, Action: "option.update", Ip: "192.0.2.15", Success: true,
				EventId: fmt.Sprintf("privacy-default-%s", dialect),
			}))
			audit = AuditLog{}
			require.NoError(t, db.Where("event_id = ?", "privacy-default-"+dialect).First(&audit).Error)
			assert.Equal(t, "192.0.2.15", audit.Ip, "default behavior remains opt-in configurable")
		})
	}
}
