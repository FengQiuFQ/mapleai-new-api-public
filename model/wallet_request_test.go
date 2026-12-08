package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestWalletRequestDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect != "sqlite" {
				env := "TEST_MYSQL_DSN"
				if dialect == "postgres" {
					env = "TEST_POSTGRES_DSN"
				}
				dsn := os.Getenv(env)
				if dsn == "" {
					t.Skip(env + " is not configured")
				}
				if dialect == "mysql" {
					driver = mysql.Open(dsn)
				} else {
					driver = postgres.Open(dsn)
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "wallet_request_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			oldDB, oldLog := DB, LOG_DB
			oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
			oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLog
				common.SetDatabaseTypes(oldMain, oldLogType)
				common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
				assert.NoError(t, sqlDB.Close())
			})
			entities := []any{&User{}, &Token{}, &Task{}, &Channel{}, &Subsite{}, &SubsiteUserPolicy{}, &SubsiteGroupConfig{}, &SubsiteUserGroupRate{}, &SubsiteWallet{}, &SubsiteCommissionLedger{}, &TokenAdmissionCharge{}}
			entities = append(entities, WalletRequestMigrationModels()...)
			for _, entity := range entities {
				require.False(t, db.Migrator().HasTable(entity), "use an empty disposable fixture")
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(entity)) })
			}
			for range 2 {
				require.NoError(t, db.AutoMigrate(WalletRequestMigrationModels()...))
			}
			var version string
			query := "SELECT version()"
			if dialect == "sqlite" {
				query = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(query).Scan(&version).Error)
			t.Logf("database version: %s", version)
			fixture := func(t *testing.T, siteID int, quota, tokenQuota int) (WalletRequestIdentity, *User, *Token) {
				t.Helper()
				nonce := common.GetRandomString(12)
				user := &User{Username: nonce, AffCode: nonce, SubsiteID: siteID, Role: common.RoleCommonUser, Quota: quota, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(user).Error)
				token := &Token{UserId: user.Id, SubsiteID: siteID, Key: "wallet-fixture-" + nonce, RemainQuota: tokenQuota, ExpiredTime: -1, Status: common.TokenStatusEnabled}
				require.NoError(t, db.Create(token).Error)
				return WalletRequestIdentity{UserID: user.Id, TokenID: token.Id, RequestID: "wallet-" + nonce}, user, token
			}
			load := func(t *testing.T, user *User, token *Token) {
				t.Helper()
				require.NoError(t, db.First(user, user.Id).Error)
				require.NoError(t, db.Unscoped().First(token, token.Id).Error)
			}
			t.Run("reconstructed cumulative reserve and concurrent finalization charge once", func(t *testing.T) {
				id, user, token := fixture(t, 0, 1000, 1000)
				first, err := ReserveWalletRequest(id, 200)
				require.NoError(t, err)
				second, err := ReserveWalletRequest(id, 200)
				require.NoError(t, err)
				assert.Equal(t, first.ID, second.ID)
				_, err = ReserveWalletRequest(id, 250)
				require.NoError(t, err)
				load(t, user, token)
				assert.Equal(t, 750, user.Quota)
				assert.Equal(t, 750, token.RemainQuota)
				var charges int64
				require.NoError(t, db.Model(&TokenAdmissionCharge{}).Where("token_id = ?", token.Id).Count(&charges).Error)
				assert.Zero(t, charges, "preauthorization is not actual spend")
				require.NoError(t, PrepareWalletRequestFinalization(id, 120, false))
				var wg sync.WaitGroup
				results := make(chan error, 4)
				for range 4 {
					wg.Go(func() {
						_, _, err := ApplyWalletRequestFinalization(context.Background(), id.RequestID)
						results <- err
					})
				}
				wg.Wait()
				close(results)
				for err := range results {
					require.NoError(t, err)
				}
				load(t, user, token)
				assert.Equal(t, 880, user.Quota)
				assert.Equal(t, 880, token.RemainQuota)
				assert.Equal(t, 120, token.UsedQuota)
				require.NoError(t, db.Model(&TokenAdmissionCharge{}).Where("token_id = ?", token.Id).Count(&charges).Error)
				assert.EqualValues(t, 1, charges)
				_, _, err = FinalizeWalletRequest(id, 121, false)
				require.ErrorIs(t, err, ErrWalletRequestConflict)
				_, _, err = FinalizeWalletRequest(id, 0, true)
				require.ErrorIs(t, err, ErrWalletRequestConflict)
			})
			t.Run("failed token reservation rolls back cash and receipt", func(t *testing.T) {
				id, user, token := fixture(t, 0, 1000, 50)
				_, err := ReserveWalletRequest(id, 100)
				require.ErrorIs(t, err, ErrWalletTokenQuota)
				load(t, user, token)
				assert.Equal(t, 1000, user.Quota)
				assert.Equal(t, 50, token.RemainQuota)
				var count int64
				require.NoError(t, db.Model(&WalletRequest{}).Where("request_id = ?", id.RequestID).Count(&count).Error)
				assert.Zero(t, count)
			})
			t.Run("zero price still validates token identity and funding domain", func(t *testing.T) {
				for _, changes := range []map[string]any{{"status": common.TokenStatusDisabled}, {"team_id": 99}, {"subsite_id": 99}} {
					id, user, token := fixture(t, 0, 1000, 1000)
					require.NoError(t, db.Model(token).Updates(changes).Error)
					_, err := ReserveWalletRequest(id, 0)
					require.Error(t, err)
					load(t, user, token)
					assert.Equal(t, 1000, user.Quota)
					assert.Equal(t, 1000, token.RemainQuota)
				}
			})
			t.Run("durable intent survives commit failure and late revocation", func(t *testing.T) {
				id, user, token := fixture(t, 0, 1000, 1000)
				_, err := ReserveWalletRequest(id, 200)
				require.NoError(t, err)
				require.NoError(t, PrepareWalletRequestFinalization(id, 150, false))
				injected := errors.New("wallet receipt write failed")
				const callback = "wallet_request_test:fail_receipt"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(WalletRequest{}) {
						tx.AddError(injected)
					}
				}))
				_, _, err = ApplyWalletRequestFinalization(context.Background(), id.RequestID)
				require.NoError(t, db.Callback().Update().Remove(callback))
				require.ErrorIs(t, err, injected)
				load(t, user, token)
				assert.Equal(t, 800, user.Quota)
				assert.Equal(t, 800, token.RemainQuota)
				var row WalletRequest
				require.NoError(t, db.Where("request_id = ?", id.RequestID).First(&row).Error)
				assert.Equal(t, WalletRequestPending, row.Status)
				var count int64
				require.NoError(t, db.Model(&TokenAdmissionCharge{}).Where("token_id = ?", token.Id).Count(&count).Error)
				assert.Zero(t, count)
				require.NoError(t, db.Model(user).Update("status", common.UserStatusDisabled).Error)
				require.NoError(t, db.Delete(token).Error)
				_, replay, err := ApplyWalletRequestFinalization(context.Background(), id.RequestID)
				require.NoError(t, err)
				assert.False(t, replay)
				load(t, user, token)
				assert.Equal(t, 850, user.Quota)
				assert.Equal(t, 850, token.RemainQuota)
				assert.Equal(t, 150, token.UsedQuota)
			})
			t.Run("release and refund are exact once and reject identity drift", func(t *testing.T) {
				id, user, token := fixture(t, 0, 1000, 1000)
				_, err := ReserveWalletRequest(id, 200)
				require.NoError(t, err)
				require.NoError(t, ReleaseWalletRequestReservation(id, 200, 50))
				require.NoError(t, ReleaseWalletRequestReservation(id, 200, 50))
				wrong := id
				wrong.TokenID++
				_, _, err = FinalizeWalletRequest(wrong, 0, true)
				require.ErrorIs(t, err, ErrWalletRequestConflict)
				_, replay, err := FinalizeWalletRequest(id, 0, true)
				require.NoError(t, err)
				assert.False(t, replay)
				_, replay, err = FinalizeWalletRequest(id, 0, true)
				require.NoError(t, err)
				assert.True(t, replay)
				load(t, user, token)
				assert.Equal(t, 1000, user.Quota)
				assert.Equal(t, 1000, token.RemainQuota)
				assert.Zero(t, token.UsedQuota)
			})
			t.Run("cash commission uses the dispatch snapshot after live configuration changes", func(t *testing.T) {
				site := &Subsite{OwnerUserID: 9902, Status: SubsiteActive, Revision: 1, SiteName: "snapshot", CommissionFreezeDays: 7}
				require.NoError(t, db.Create(site).Error)
				id, user, token := fixture(t, site.ID, 1000, 1000)
				id.Snapshot = &SubsiteBillingSnapshot{SiteID: site.ID, UserID: user.Id, OwnerUserID: site.OwnerUserID, Group: "fixture-route", EffectiveRate: 2, Floor: 1, SourceRoute: "distribution", FundingSource: "personal", CommissionFreezeDays: 7, Revision: 1}
				_, err := ReserveWalletRequest(id, 400)
				require.NoError(t, err)
				require.NoError(t, db.Model(site).Updates(map[string]any{"revision": 2, "commission_freeze_days": 0, "status": SubsiteSuspended}).Error)
				_, _, err = FinalizeWalletRequest(id, 200, false)
				require.NoError(t, err)
				load(t, user, token)
				assert.Equal(t, 800, user.Quota)
				var ledger SubsiteCommissionLedger
				require.NoError(t, db.Where("subsite_id = ?", site.ID).First(&ledger).Error)
				assert.Equal(t, 200, ledger.BilledQuota)
				assert.Equal(t, 100, ledger.PlatformCost)
				assert.Equal(t, 100, ledger.SpreadQuota)
				assert.Equal(t, "frozen", ledger.Status)
				assert.InDelta(t, float64(7*24), ledger.ThawAt.Sub(ledger.CreatedAt).Hours(), .01)
			})
			t.Run("bonus clamp preserves cash and creates no commission", func(t *testing.T) {
				site := &Subsite{OwnerUserID: 9901, Status: SubsiteActive, Revision: 1, SiteName: "fixture"}
				require.NoError(t, db.Create(site).Error)
				id, user, token := fixture(t, site.ID, 1000, 1000)
				id.Snapshot = &SubsiteBillingSnapshot{SiteID: site.ID, UserID: user.Id, OwnerUserID: site.OwnerUserID, Group: fmt.Sprintf("s%d:ch-1", site.ID), EffectiveRate: 2, Floor: 2, SourceRoute: "self_operated", FundingSource: "bonus", Revision: 1}
				require.NoError(t, db.Create(&SubsiteBonusWallet{SubsiteID: site.ID, UserID: user.Id, Balance: 100, TotalRedeemed: 100}).Error)
				_, err := ReserveWalletRequest(id, 80)
				require.NoError(t, err)
				row, _, err := FinalizeWalletRequest(id, 150, false)
				require.NoError(t, err)
				assert.Equal(t, 100, row.Charged)
				assert.Equal(t, 150, row.Actual)
				load(t, user, token)
				assert.Equal(t, 1000, user.Quota)
				assert.Equal(t, 850, token.RemainQuota)
				assert.Equal(t, 150, token.UsedQuota)
				bonus, err := GetSubsiteBonusWallet(context.Background(), site.ID, user.Id)
				require.NoError(t, err)
				assert.Zero(t, bonus.Balance)
				assert.Equal(t, 100, bonus.TotalConsumed)
				var count int64
				require.NoError(t, db.Model(&SubsiteCommissionLedger{}).Where("subsite_id = ?", site.ID).Count(&count).Error)
				assert.Zero(t, count)
				var charge TokenAdmissionCharge
				require.NoError(t, db.Where("token_id = ?", token.Id).First(&charge).Error)
				assert.EqualValues(t, 150, charge.Quota)
			})
			t.Run("task creation and request handoff share one transaction", func(t *testing.T) {
				id, user, token := fixture(t, 0, 1000, 1000)
				_, err := ReserveWalletRequest(id, 200)
				require.NoError(t, err)
				task := &Task{TaskID: "task-" + id.RequestID, UserId: user.Id, Quota: 200, Status: TaskStatusSuccess, PrivateData: TaskPrivateData{TokenId: token.Id, BillingSource: "wallet", WalletRequestID: id.RequestID}}
				require.NoError(t, task.Insert())
				var row WalletRequest
				require.NoError(t, db.Where("request_id = ?", id.RequestID).First(&row).Error)
				assert.Equal(t, task.ID, row.TaskID)
				delta, replay, err := FinishWalletTaskQuota(task, 120, false)
				require.NoError(t, err)
				assert.False(t, replay)
				assert.Equal(t, -80, delta)
				delta, replay, err = FinishWalletTaskQuota(task, 120, false)
				require.NoError(t, err)
				assert.True(t, replay)
				assert.Zero(t, delta)
				load(t, user, token)
				assert.Equal(t, 880, user.Quota)
				assert.Equal(t, 880, token.RemainQuota)
				require.NoError(t, db.First(task, task.ID).Error)
				assert.Equal(t, 120, task.Quota)
				other := &Task{TaskID: "second-" + id.RequestID, UserId: user.Id, PrivateData: task.PrivateData}
				require.ErrorIs(t, other.Insert(), ErrWalletRequestConflict)
				var count int64
				require.NoError(t, db.Model(&Task{}).Where("task_id = ?", other.TaskID).Count(&count).Error)
				assert.Zero(t, count)
			})
			t.Run("live channel funding edits affect only subsequent dispatches", func(t *testing.T) {
				site := &Subsite{OwnerUserID: 9903, Status: SubsiteActive, Revision: 1, SiteName: "funding"}
				require.NoError(t, db.Create(site).Error)
				id, user, token := fixture(t, site.ID, 1000, 1000)
				route := fmt.Sprintf("s%d:ch-99", site.ID)
				channel := &Channel{SubsiteID: site.ID, Key: "fixture", Status: common.ChannelStatusEnabled, Group: route, SubsiteFundingMode: "bonus_only"}
				require.NoError(t, db.Create(channel).Error)
				require.NoError(t, db.Create(&SubsiteGroupConfig{SubsiteID: site.ID, Route: route, Enabled: true, RateMultiplier: 2}).Error)
				require.NoError(t, db.Create(&SubsiteBonusWallet{SubsiteID: site.ID, UserID: user.Id, Balance: 300, TotalRedeemed: 300}).Error)
				id.Snapshot, err = ResolveSubsiteBillingSnapshot(context.Background(), site.ID, user.Id, route, false)
				require.NoError(t, err)
				assert.Equal(t, "bonus", id.Snapshot.FundingSource)
				_, err = ResolveSubsiteBillingSnapshot(context.Background(), site.ID, user.Id, route, true)
				require.ErrorIs(t, err, ErrSubsiteForbidden)
				_, err = ReserveWalletRequest(id, 80)
				require.NoError(t, err)
				require.NoError(t, db.Model(channel).Update("funding_mode", "balance_only").Error)
				nextSnapshot, err := ResolveSubsiteBillingSnapshot(context.Background(), site.ID, user.Id, route, false)
				require.NoError(t, err)
				assert.Equal(t, "personal", nextSnapshot.FundingSource)
				_, _, err = FinalizeWalletRequest(id, 100, false)
				require.NoError(t, err)
				load(t, user, token)
				assert.Equal(t, 1000, user.Quota)
				bonus, err := GetSubsiteBonusWallet(context.Background(), site.ID, user.Id)
				require.NoError(t, err)
				assert.Equal(t, 200, bonus.Balance)
				next := WalletRequestIdentity{UserID: user.Id, TokenID: token.Id, RequestID: id.RequestID + "-next", Snapshot: nextSnapshot}
				_, err = ReserveWalletRequest(next, 50)
				require.NoError(t, err)
				_, _, err = FinalizeWalletRequest(next, 50, false)
				require.NoError(t, err)
				load(t, user, token)
				assert.Equal(t, 950, user.Quota)
				var entries []SubsiteCommissionLedger
				require.NoError(t, db.Where("subsite_id = ?", site.ID).Find(&entries).Error)
				require.Len(t, entries, 1)
				assert.Equal(t, 50, entries[0].BilledQuota)
				assert.Equal(t, 2, entries[0].PlatformCost)
			})
		})
	}
}
