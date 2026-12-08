package model

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestGeminiCacheStateDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect != "sqlite" {
				dsn := os.Getenv("TEST_" + strings.ToUpper(dialect) + "_DSN")
				if dsn == "" {
					t.Skip("disposable database DSN not configured")
				}
				if dialect == "mysql" {
					driver = mysql.Open(dsn)
				} else {
					driver = postgres.Open(dsn)
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "gcache_state_fixture_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previous := DB
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			DB = db
			entities := GeminiCachedContentMigrationModels()
			entities = append(entities, &User{})
			for _, entity := range entities {
				require.False(t, db.Migrator().HasTable(entity), "use an empty disposable fixture")
			}
			t.Cleanup(func() {
				require.NoError(t, db.Migrator().DropTable(entities...))
				DB = previous
				common.SetDatabaseTypes(previousMain, previousLog)
				require.NoError(t, connection.Close())
			})
			// Add the new cache tables beside an already persisted account, then
			// repeat startup to verify the upgrade preserves existing rows.
			require.NoError(t, db.AutoMigrate(&User{}))
			existing := User{Username: "cache-upgrade-existing", AffCode: "cache-upgrade", Quota: 123456}
			require.NoError(t, db.Create(&existing).Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(entities...))
			}
			var upgraded User
			require.NoError(t, db.First(&upgraded, existing.Id).Error)
			require.Equal(t, existing.Username, upgraded.Username)
			require.Equal(t, existing.Quota, upgraded.Quota)
			ctx := context.Background()
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			_, err = getDBTimestampTxStrict(db.WithContext(cancelled))
			require.ErrorIs(t, err, context.Canceled, "lease clock failure must not use application time")
			owner := GeminiCacheOwner{UserID: 11, TokenID: 22, SubsiteID: 33, Group: "Gemini"}
			row := &GeminiCachedContent{PublicID: "opaquecache", UserID: owner.UserID, TokenID: owner.TokenID, SubsiteID: owner.SubsiteID, GroupName: owner.Group, ChannelID: 4, CredentialHash: strings.Repeat("a", 64), UpstreamName: "cachedContents/private", Model: "gemini-test", UpstreamModel: "gemini-test", TotalTokenCount: 100, ExpireTime: time.Now().UTC().Add(time.Hour)}
			charge := &GeminiCachedContentCharge{RequestID: "gcache:create:opaquecache", UserID: owner.UserID, TokenID: owner.TokenID, SubsiteID: owner.SubsiteID, GroupName: owner.Group, Kind: "create", Quota: 100, FundingIntent: `{"source":"fixture"}`, UsageIntent: `{}`}
			require.NoError(t, CreateGeminiCachedContentCharged(ctx, row, charge))
			duplicate := *row
			duplicate.ID = 0
			require.Error(t, db.Create(&duplicate).Error, "the opaque public identity stays unique")
			_, err = GetGeminiCachedContentForOwner(ctx, owner, row.PublicID, time.Now())
			require.ErrorIs(t, err, ErrGeminiCachedContentNotFound, "unpaid resources stay private")
			require.NoError(t, CompleteGeminiCachedContentCharge(ctx, charge.ID, charge.RequestID))
			require.NoError(t, CompleteGeminiCachedContentCharge(ctx, charge.ID, charge.RequestID))
			row, err = GetGeminiCachedContentForOwner(ctx, owner, row.PublicID, time.Now())
			require.NoError(t, err)
			for _, wrong := range []GeminiCacheOwner{{UserID: 12, TokenID: 22, SubsiteID: 33, Group: "Gemini"}, {UserID: 11, TokenID: 23, SubsiteID: 33, Group: "Gemini"}, {UserID: 11, TokenID: 22, SubsiteID: 34, Group: "Gemini"}, {UserID: 11, TokenID: 22, SubsiteID: 33, Group: "Other"}} {
				_, err = GetGeminiCachedContentForOwner(ctx, wrong, row.PublicID, time.Now())
				require.ErrorIs(t, err, ErrGeminiCachedContentNotFound)
			}
			lease, err := BeginGeminiCachedContentMutation(ctx, row, "first", 2*time.Minute)
			require.NoError(t, err)
			_, err = BeginGeminiCachedContentMutation(ctx, row, "competing", 2*time.Minute)
			require.ErrorIs(t, err, ErrGeminiCachedContentConflict)
			require.NoError(t, db.Model(row).Update("mutation_lease_until", 0).Error)
			taken, err := TakeOverGeminiCachedContentMutation(ctx, row.ID, "recovery", 2*time.Minute)
			require.NoError(t, err)
			require.NotNil(t, taken)
			err = CommitGeminiCachedContentMutation(ctx, lease, time.Now().Add(2*time.Hour), nil)
			require.ErrorIs(t, err, ErrGeminiCachedContentConflict, "stale worker is fenced")
			require.NoError(t, ReleaseGeminiCachedContentMutation(ctx, lease))
			var stored GeminiCachedContent
			require.NoError(t, db.First(&stored, row.ID).Error)
			require.Equal(t, "recovery", stored.MutationToken)
			_, err = TakeOverGeminiCachedContentMutation(ctx, row.ID, "", 2*time.Minute)
			require.ErrorIs(t, err, ErrGeminiCachedContentInput)
			require.NoError(t, ReleaseGeminiCachedContentMutation(ctx, taken))
			row, err = GetGeminiCachedContentForOwner(ctx, owner, row.PublicID, time.Now())
			require.NoError(t, err)
			lease, err = BeginGeminiCachedContentMutation(ctx, row, "extend", 2*time.Minute)
			require.NoError(t, err)
			patch := *charge
			patch.ID = 0
			patch.RequestID = "gcache:patch:opaquecache:extension"
			patch.Status = ""
			patch.Kind = "patch"
			target := row.ExpireTime.Add(time.Hour)
			require.NoError(t, CommitGeminiCachedContentMutation(ctx, lease, target, &patch))
			_, err = GetGeminiCachedContentForOwner(ctx, owner, row.PublicID, time.Now())
			require.ErrorIs(t, err, ErrGeminiCachedContentNotFound)
			t.Run("manual_unknown_hold_decision", func(t *testing.T) {
				root := User{Username: "cache-root", AffCode: "gcache-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&root).Error)
				admin := User{Username: "cache-admin", AffCode: "gcache-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&admin).Error)
				tenantRoot := User{Username: "cache-tenant-root", AffCode: "gcache-tenant-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, SubsiteID: 1}
				require.NoError(t, db.Create(&tenantRoot).Error)
				disabledRoot := User{Username: "cache-disabled-root", AffCode: "gcache-disabled-root", Role: common.RoleRootUser, Status: common.UserStatusDisabled}
				require.NoError(t, db.Create(&disabledRoot).Error)
				submission := &GeminiCachedContentSubmission{RequestID: "gcache:create:unknown-result", PublicID: "unknownresult", UserID: owner.UserID, TokenID: owner.TokenID, SubsiteID: owner.SubsiteID, GroupName: owner.Group, Kind: "create", ChannelID: 4, CredentialHash: strings.Repeat("a", 64), FundingIntent: `{"source":"fixture-original-hold"}`}
				require.NoError(t, BeginGeminiCachedContentSubmission(ctx, submission))
				raw := []byte(`{"expected_version":2,"action":"release_hold","reason":"reviewed original reservation"}`)
				_, _, err := ReleaseGeminiCachedContentUnknownHold(ctx, submission.ID, 1, root.Id, "reviewed original reservation", raw)
				require.ErrorIs(t, err, ErrGeminiCachedContentConflict, "provider deadline has not elapsed")
				require.NoError(t, db.Model(submission).Update("created_at", time.Now().UTC().Add(-10*time.Minute)).Error)
				require.NoError(t, MarkGeminiCachedContentSubmissionUncertain(ctx, submission.RequestID))
				_, _, err = ReleaseGeminiCachedContentUnknownHold(ctx, submission.ID, 1, root.Id, "reviewed original reservation", raw)
				require.ErrorIs(t, err, ErrGeminiCachedContentConflict, "version is bound to the current fact")
				for _, actor := range []User{admin, tenantRoot, disabledRoot} {
					_, _, err = ReleaseGeminiCachedContentUnknownHold(ctx, submission.ID, 2, actor.Id, "reviewed original reservation", raw)
					require.ErrorIs(t, err, ErrGeminiCachedContentInput)
				}
				decision, refund, err := ReleaseGeminiCachedContentUnknownHold(ctx, submission.ID, 2, root.Id, "reviewed original reservation", raw)
				require.NoError(t, err)
				require.Equal(t, "uncertain", decision.OriginalState)
				require.Equal(t, "pending", decision.Status)
				require.Len(t, decision.BodyDigest, 64)
				require.Equal(t, submission.RequestID, refund.RequestID)
				require.Equal(t, submission.FundingIntent, refund.FundingIntent)
				require.True(t, refund.Refund)
				require.Zero(t, refund.Quota, "release uses the original ledger reservation, without a supplied amount")
				_, _, err = ReleaseGeminiCachedContentUnknownHold(ctx, submission.ID, 2, root.Id, "a duplicate decision", raw)
				require.ErrorIs(t, err, ErrGeminiCachedContentConflict)
				require.NoError(t, CompleteGeminiCachedContentCharge(ctx, refund.ID, refund.RequestID))
				require.NoError(t, CompleteGeminiCachedContentCharge(ctx, refund.ID, refund.RequestID))
				require.NoError(t, db.First(submission, submission.ID).Error)
				require.Equal(t, "uncertain", submission.State, "release does not rewrite provider facts")
				require.Equal(t, "released", submission.ResolutionState)
				require.NoError(t, db.First(decision, decision.ID).Error)
				require.Equal(t, "completed", decision.Status)
				unresolved, err := ListUncertainGeminiCachedContentSubmissions(ctx, 100)
				require.NoError(t, err)
				require.Empty(t, unresolved)
				var count int64
				require.NoError(t, db.Model(&GeminiCachedContentCharge{}).Where("request_id = ?", submission.RequestID).Count(&count).Error)
				require.EqualValues(t, 1, count)
			})
			require.NoError(t, CompleteGeminiCachedContentCharge(ctx, patch.ID, patch.RequestID))
			row, err = GetGeminiCachedContentForOwner(ctx, owner, row.PublicID, time.Now())
			require.NoError(t, err)
			require.WithinDuration(t, target, row.ExpireTime, time.Microsecond)
			invalid := *charge
			invalid.StorageTokenHours = math.Inf(1)
			require.False(t, validGeminiCacheCharge(row, &invalid))
			require.NoError(t, ForgetGeminiCachedContent(ctx, row.ID, ""))
			_, err = GetGeminiCachedContentForOwner(ctx, owner, row.PublicID, time.Now())
			require.ErrorIs(t, err, ErrGeminiCachedContentNotFound)
		})
	}
}
