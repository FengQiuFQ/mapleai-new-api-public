package model

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteUsageDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			previousLogs := LOG_DB
			LOG_DB = db
			t.Cleanup(func() { LOG_DB = previousLogs })
			require.NoError(t, db.AutoMigrate(&User{}, &Subsite{}, &SubsiteAuditLog{}, &SubsiteGroupConfig{}, &Log{}, &Token{}))
			owner := User{Username: "usage-owner", AffCode: "usage-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			other := User{Username: "usage-other-owner", AffCode: "usage-other-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&owner).Error)
			require.NoError(t, db.Create(&other).Error)
			site := Subsite{OwnerUserID: owner.Id, Status: SubsiteActive, SiteName: "Usage fixture"}
			otherSite := Subsite{OwnerUserID: other.Id, Status: SubsiteActive, SiteName: "Other fixture"}
			require.NoError(t, db.Create(&site).Error)
			require.NoError(t, db.Create(&otherSite).Error)
			require.NoError(t, db.Create(&SubsiteGroupConfig{SubsiteID: site.ID, Route: "route-fixture", DisplayName: "GPT"}).Error)
			user := User{Username: "usage-user", AffCode: "usage-user", SubsiteID: site.ID, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			foreign := User{Username: "foreign-user", AffCode: "usage-foreign", SubsiteID: otherSite.ID, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(&foreign).Error)
			now := time.Now().Unix()
			own := Log{UserId: user.Id, Username: user.Username, Type: LogTypeConsume, CreatedAt: now, Quota: 42, PromptTokens: 10, CompletionTokens: 5, ModelName: "model-fixture", Group: "route-fixture", TokenName: "key-name", Content: "raw upstream diagnostic", Other: `{"secret":"never-expose"}`, UpstreamRequestId: "private-provider-id", ChannelId: 99, Ip: "192.0.2.8"}
			require.NoError(t, createLog(&own))
			assert.Equal(t, site.ID, own.SubsiteID)
			private := Log{UserId: foreign.Id, Username: foreign.Username, SubsiteID: site.ID, Type: LogTypeConsume, CreatedAt: now, Quota: 999, ModelName: "foreign-model"}
			require.NoError(t, createLog(&private))
			assert.Equal(t, otherSite.ID, private.SubsiteID, "actual identity overrides a forged caller tenant")
			main := Log{UserId: owner.Id, Type: LogTypeConsume, CreatedAt: now, Quota: 888}
			require.NoError(t, createLog(&main))
			assert.Zero(t, main.SubsiteID)
			anonymous := Log{SubsiteID: site.ID, Type: LogTypeConsume, CreatedAt: now, Quota: 777}
			require.NoError(t, createLog(&anonymous))
			assert.Zero(t, anonymous.SubsiteID, "anonymous rows cannot assert a caller-supplied tenant")
			legacy := Log{UserId: user.Id, Type: LogTypeConsume, CreatedAt: now - 30, Quota: 8, PromptTokens: 2, ModelName: "legacy"}
			require.NoError(t, db.Create(&legacy).Error)
			for range 2 {
				require.NoError(t, MigrateSubsiteUsageLogTenants(t.Context()))
			}
			require.NoError(t, db.First(&legacy, legacy.Id).Error)
			assert.Equal(t, site.ID, legacy.SubsiteID)
			filter := SubsiteUsageFilter{Start: now - 3600, End: now + 1}
			rows, total, err := ListSubsiteUsage(t.Context(), site.ID, owner.Id, filter, 0, 20)
			require.NoError(t, err)
			assert.EqualValues(t, 2, total)
			require.Len(t, rows, 2)
			encoded, err := json.Marshal(rows)
			require.NoError(t, err)
			for _, secret := range []string{"never-expose", "raw upstream", "private-provider-id", "foreign-model", "route-fixture", "192.0.2.8", "\"channel\"", "\"other\""} {
				assert.NotContains(t, string(encoded), secret)
			}
			assert.Equal(t, "GPT", rows[0].Group)
			summary, err := GetSubsiteUsageSummary(t.Context(), site.ID, owner.Id, filter)
			require.NoError(t, err)
			assert.EqualValues(t, 50, summary.Quota)
			assert.EqualValues(t, 2, summary.Requests)
			for _, dimension := range []string{"trend", "models", "users"} {
				points, err := GetSubsiteUsageBreakdown(t.Context(), site.ID, owner.Id, filter, dimension)
				require.NoError(t, err)
				require.NotEmpty(t, points)
				var sum int64
				for _, p := range points {
					sum += p.Quota
				}
				assert.EqualValues(t, 50, sum)
				if dimension == "users" {
					require.Len(t, points, 1, "historical usernames must not split the same user")
					assert.Equal(t, user.Id, points[0].UserID)
					assert.Equal(t, user.Username, points[0].Name)
				}
			}
			_, _, err = ListSubsiteUsage(t.Context(), site.ID, other.Id, filter, 0, 20)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			filter.UserID = foreign.Id
			_, _, err = ListSubsiteUsage(t.Context(), site.ID, owner.Id, filter, 0, 20)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			filter.UserID = 0
			filter.Start = now - 32*86400
			_, _, err = ListSubsiteUsage(t.Context(), site.ID, owner.Id, filter, 0, 20)
			assert.ErrorIs(t, err, ErrSubsiteInvalid)
			require.NoError(t, db.Model(&site).Update("status", SubsiteSuspended).Error)
			filter.Start = now - 3600
			_, _, err = ListSubsiteUsage(t.Context(), site.ID, owner.Id, filter, 0, 20)
			require.NoError(t, err, "suspended console retains read-only usage")
		})
	}
}

func TestSubsiteUsageSeparateLogDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			mainDB := subsiteIdentityDatabase(t, dialect)
			logsDB := subsiteIdentityDatabase(t, dialect)
			DB = mainDB
			previousLogs := LOG_DB
			LOG_DB = logsDB
			t.Cleanup(func() { LOG_DB = previousLogs })
			require.NoError(t, mainDB.AutoMigrate(&User{}))
			require.NoError(t, logsDB.AutoMigrate(&Log{}))
			user := User{Username: "separate-log-user", AffCode: "separate-log-user", SubsiteID: 29, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			require.NoError(t, mainDB.Create(&user).Error)
			row := Log{UserId: user.Id, SubsiteID: 0, Type: LogTypeConsume, CreatedAt: time.Now().Unix(), Quota: 7}
			require.NoError(t, logsDB.Create(&row).Error)
			existing := Log{UserId: user.Id, SubsiteID: 31, Type: LogTypeConsume}
			require.NoError(t, logsDB.Create(&existing).Error)
			require.NoError(t, mainDB.Delete(&user).Error)
			for range 2 {
				require.NoError(t, MigrateSubsiteUsageLogTenants(t.Context()))
			}
			require.NoError(t, logsDB.First(&row, row.Id).Error)
			assert.Equal(t, 29, row.SubsiteID, "soft-deleted identities still backfill their immutable tenant")
			require.NoError(t, logsDB.First(&existing, existing.Id).Error)
			assert.Equal(t, 31, existing.SubsiteID, "existing nonzero snapshots are never rewritten")
			fresh := Log{UserId: user.Id, SubsiteID: 999, Type: LogTypeConsume}
			require.NoError(t, createLog(&fresh))
			assert.Equal(t, 29, fresh.SubsiteID)
		})
	}
}
