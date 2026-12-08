package model

import (
	"errors"
	"fmt"
	"os"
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

func TestTeamDatabaseMatrix(t *testing.T) {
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "team_contract_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			if dialect != "sqlite" {
				sqlDB.SetMaxOpenConns(8)
			}
			previousDB, previousMain, previousLog := DB, common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			common.SetDatabaseTypes(common.DatabaseType(dialect), previousLog)
			t.Cleanup(func() {
				DB = previousDB
				common.SetDatabaseTypes(previousMain, previousLog)
				assert.NoError(t, sqlDB.Close())
			})
			models := []any{&User{}, &Token{}, &Team{}, &TeamMember{}, &TeamInvitation{}, &TeamToken{}, &TeamWalletEntry{}, &TeamReservation{}, &TeamRequestFee{}, &TeamRequestBilling{}, &Subsite{}, &SubsiteWallet{}, &SubsiteCommissionLedger{}}
			models = append(models, TokenAdmissionMigrationModels()...)
			for _, entity := range models {
				require.False(t, db.Migrator().HasTable(entity), "use an empty disposable database")
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(entity)) })
			}
			for range 2 {
				require.NoError(t, MigrateTeams(db))
			}
			var version string
			query := "SELECT version()"
			if dialect == "sqlite" {
				query = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(query).Scan(&version).Error)
			t.Logf("database version: %s", version)
			owner := User{Username: "team-owner", AffCode: "team-owner", Status: common.UserStatusEnabled, Quota: 1000}
			member := User{Username: "team-member", AffCode: "team-member", Status: common.UserStatusEnabled, Quota: 1000}
			outsider := User{Username: "team-outsider", AffCode: "team-outsider", Status: common.UserStatusEnabled, Quota: 1000}
			for _, user := range []*User{&owner, &member, &outsider} {
				require.NoError(t, db.Create(user).Error)
			}
			team, err := CreateTeam(owner.Id, TeamCreate{Name: "Research", MaxMembers: 3, MaxKeys: 5, AllowMemberKeys: true})
			require.NoError(t, err)
			assert.Zero(t, team.Quota)
			require.NoError(t, db.Model(&Team{}).Where("id = ?", team.ID).Update("quota", 600).Error)
			invite, err := CreateTeamInvitation(team.ID, owner.Id, TeamInviteInput{InviteeID: member.Id, Role: TeamRoleMember, MaxUses: 1, TTLHours: 1})
			require.NoError(t, err)
			_, err = AcceptTeamInvitation(invite.Token, outsider.Id)
			require.ErrorIs(t, err, ErrTeamForbidden)
			joined, err := AcceptTeamInvitation(invite.Token, member.Id)
			require.NoError(t, err)
			assert.Equal(t, TeamRoleMember, joined.Role)
			_, err = AcceptTeamInvitation(invite.Token, member.Id)
			require.Error(t, err)
			limit := 200
			_, err = UpdateTeamMember(team.ID, owner.Id, member.Id, TeamMemberUpdate{QuotaLimit: &limit})
			require.NoError(t, err)
			key, err := CreateTeamToken(team.ID, member.Id, &Token{Name: "project", Key: "team-fixture-key-" + dialect, UnlimitedQuota: true, ExpiredTime: -1})
			require.NoError(t, err)
			t.Run("gateway admission rejects orphaned and inconsistent team credentials", func(t *testing.T) {
				personal := Token{UserId: owner.Id, Name: "personal", Key: "personal-admission-" + dialect, Status: common.TokenStatusEnabled}
				require.NoError(t, db.Create(&personal).Error)
				binding, err := AuthorizeTeamToken(personal.Id)
				require.NoError(t, err)
				assert.Nil(t, binding)
				_, err = AuthorizeTeamToken(0)
				require.ErrorIs(t, err, ErrTeamForbidden)
				_, err = AuthorizeTeamToken(personal.Id + 100000)
				require.ErrorIs(t, err, ErrTeamForbidden)
				var original TeamToken
				require.NoError(t, db.Where("token_id = ?", key.Id).First(&original).Error)
				otherTeam, err := CreateTeam(member.Id, TeamCreate{Name: "Another active team"})
				require.NoError(t, err)
				for _, test := range []struct {
					name   string
					mutate func()
				}{
					{"missing binding", func() { require.NoError(t, db.Delete(&TeamToken{}, original.ID).Error) }},
					{"token team", func() { require.NoError(t, db.Model(&Token{}).Where("id = ?", key.Id).Update("team_id", 0).Error) }},
					{"token owner", func() {
						require.NoError(t, db.Model(&Token{}).Where("id = ?", key.Id).Update("user_id", owner.Id).Error)
					}},
					{"token tenant", func() { require.NoError(t, db.Model(&Token{}).Where("id = ?", key.Id).Update("subsite_id", 44).Error) }},
					{"binding owner", func() {
						require.NoError(t, db.Model(&TeamToken{}).Where("id = ?", original.ID).Update("user_id", owner.Id).Error)
					}},
					{"binding team", func() {
						require.NoError(t, db.Model(&TeamToken{}).Where("id = ?", original.ID).Update("team_id", otherTeam.ID).Error)
					}},
					{"revoked binding", func() {
						require.NoError(t, db.Model(&TeamToken{}).Where("id = ?", original.ID).Update("revoked", true).Error)
					}},
				} {
					t.Run(test.name, func(t *testing.T) {
						test.mutate()
						_, err := AuthorizeTeamToken(key.Id)
						require.ErrorIs(t, err, ErrTeamForbidden)
						require.NoError(t, db.Model(&Token{}).Where("id = ?", key.Id).Updates(map[string]any{"team_id": team.ID, "user_id": member.Id, "subsite_id": team.SubsiteID}).Error)
						require.NoError(t, db.Where("id = ?", original.ID).Delete(&TeamToken{}).Error)
						require.NoError(t, db.Create(&original).Error)
						binding, err := AuthorizeTeamToken(key.Id)
						require.NoError(t, err)
						require.NotNil(t, binding)
						assert.Equal(t, team.ID, binding.TeamID)
					})
				}
				// A personal marker with an actual team binding is inconsistent too.
				require.NoError(t, db.Create(&TeamToken{TokenID: personal.Id, TeamID: team.ID, UserID: owner.Id}).Error)
				_, err = AuthorizeTeamToken(personal.Id)
				require.ErrorIs(t, err, ErrTeamForbidden)
			})
			t.Run("reservation is durable idempotent and settles actual usage once", func(t *testing.T) {
				first, err := ReserveTeamQuota(team.ID, member.Id, key.Id, "usage-one", 150)
				require.NoError(t, err)
				second, err := ReserveTeamQuota(team.ID, member.Id, key.Id, "usage-one", 150)
				require.NoError(t, err)
				assert.Equal(t, first.ID, second.ID)
				_, err = ReserveTeamQuota(team.ID, member.Id, key.Id, "usage-two", 100)
				require.ErrorIs(t, err, ErrTeamQuota)
				require.NoError(t, SettleTeamQuota(team.ID, member.Id, key.Id, "usage-one", 90, TeamUsage{InputTokens: 20, OutputTokens: 10}))
				require.NoError(t, SettleTeamQuota(team.ID, member.Id, key.Id, "usage-one", 90, TeamUsage{InputTokens: 20, OutputTokens: 10}))
				require.ErrorIs(t, SettleTeamQuota(team.ID, member.Id, key.Id, "usage-one", 91, TeamUsage{}), ErrTeamConflict)
				require.ErrorIs(t, RefundTeamQuota(team.ID, member.Id, key.Id, "usage-one"), ErrTeamConflict)
				var current Team
				require.NoError(t, db.First(&current, team.ID).Error)
				assert.Equal(t, 510, current.Quota)
				assert.Zero(t, current.ReservedQuota)
				assert.Equal(t, 90, current.UsedQuota)
			})
			t.Run("revocation blocks new requests but preserves in-flight settlement", func(t *testing.T) {
				_, err := ReserveTeamQuota(team.ID, member.Id, key.Id, "in-flight", 100)
				require.NoError(t, err)
				status := TeamMemberSuspended
				_, err = UpdateTeamMember(team.ID, owner.Id, member.Id, TeamMemberUpdate{Status: &status})
				require.NoError(t, err)
				_, err = AuthorizeTeamToken(key.Id)
				require.ErrorIs(t, err, ErrTeamForbidden)
				_, err = ReserveTeamQuota(team.ID, member.Id, key.Id, "after-revoke", 1)
				require.ErrorIs(t, err, ErrTeamForbidden)
				require.ErrorIs(t, DissolveTeam(team.ID, owner.Id), ErrTeamBusy)
				_, err = TransferTeamWallet(team.ID, owner.Id, 1, "withdraw", "withdraw-during-inflight", "")
				require.ErrorIs(t, err, ErrTeamBusy)
				require.NoError(t, RefundTeamQuota(team.ID, member.Id, key.Id, "in-flight"))
				require.NoError(t, RefundTeamQuota(team.ID, member.Id, key.Id, "in-flight"))
				var current Team
				require.NoError(t, db.First(&current, team.ID).Error)
				assert.Equal(t, 510, current.Quota)
				assert.Zero(t, current.ReservedQuota)
			})
			t.Run("ownership roles wallet boundaries and scope stay isolated", func(t *testing.T) {
				role := TeamRoleAdmin
				_, err := UpdateTeamMember(team.ID, member.Id, owner.Id, TeamMemberUpdate{Role: &role})
				require.ErrorIs(t, err, ErrTeamForbidden)
				_, err = ReserveTeamQuota(team.ID, owner.Id, key.Id, "wrong-owner", 1)
				require.ErrorIs(t, err, ErrTeamForbidden)
				_, err = ReserveTeamQuota(team.ID, owner.Id, 0, "negative", -1)
				require.Error(t, err)
				_, err = ReserveTeamQuota(team.ID, owner.Id, 0, "overflow", common.MaxWalletQuota+1)
				require.Error(t, err)
				var memberships int64
				require.NoError(t, db.Model(&TeamMember{}).Where("user_id = ?", outsider.Id).Count(&memberships).Error)
				assert.Zero(t, memberships)
				var preserved User
				require.NoError(t, db.First(&preserved, owner.Id).Error)
				assert.Equal(t, 1000, preserved.Quota)
				t.Log(fmt.Sprintf("preserved ordinary wallet: %d", preserved.Quota))
			})
			t.Run("personal and shared wallet transfer once in the same transaction", func(t *testing.T) {
				first, err := TransferTeamWallet(team.ID, owner.Id, 100, "deposit", "deposit-one", "")
				require.NoError(t, err)
				assert.False(t, first.Replay)
				assert.Equal(t, 610, first.Entry.TeamQuotaAfter)
				replay, err := TransferTeamWallet(team.ID, owner.Id, 100, "deposit", "deposit-one", "")
				require.NoError(t, err)
				assert.True(t, replay.Replay)
				assert.Equal(t, first.Entry.ID, replay.Entry.ID)
				_, err = TransferTeamWallet(team.ID, owner.Id, 101, "deposit", "deposit-one", "")
				require.ErrorIs(t, err, ErrTeamConflict)
				_, err = TransferTeamWallet(team.ID, owner.Id, 1100, "deposit", "deposit-too-large", "")
				require.ErrorIs(t, err, ErrWalletInsufficient)
				withdraw, err := TransferTeamWallet(team.ID, owner.Id, 100, "withdraw", "withdraw-one", "")
				require.NoError(t, err)
				assert.Equal(t, 510, withdraw.Entry.TeamQuotaAfter)
				assert.Equal(t, 1000, *withdraw.Entry.UserQuotaAfter)
				var entries int64
				require.NoError(t, db.Model(&TeamWalletEntry{}).Where("team_id = ?", team.ID).Count(&entries).Error)
				assert.EqualValues(t, 2, entries)
				matched, err := ListTeamWalletEntries(team.ID, owner.Id, 0, 20, "deposit-one")
				require.NoError(t, err)
				require.Len(t, matched, 1)
				assert.Equal(t, first.Entry.ID, matched[0].ID)
				matched, err = ListTeamWalletEntries(team.ID, owner.Id, 0, 20, "not-observed")
				require.NoError(t, err)
				assert.Empty(t, matched)
				_, err = ListTeamWalletEntries(team.ID, outsider.Id, 0, 20, "deposit-one")
				require.ErrorIs(t, err, ErrTeamForbidden)
			})
			t.Run("actual overage debt can be repaid and zero holds retain lifecycle", func(t *testing.T) {
				debtTeam, err := CreateTeam(owner.Id, TeamCreate{Name: "Actual usage"})
				require.NoError(t, err)
				_, err = TransferTeamWallet(debtTeam.ID, owner.Id, 10, "deposit", "opening", "")
				require.NoError(t, err)
				debtKey, err := CreateTeamToken(debtTeam.ID, owner.Id, &Token{Name: "actual", Key: "debt-fixture-key-" + dialect, UnlimitedQuota: true, ExpiredTime: -1})
				require.NoError(t, err)
				_, err = ReserveTeamQuota(debtTeam.ID, owner.Id, debtKey.Id, "overage", 10)
				require.NoError(t, err)
				require.NoError(t, SettleTeamQuota(debtTeam.ID, owner.Id, debtKey.Id, "overage", 25, TeamUsage{InputTokens: 10, OutputTokens: 5}))
				_, err = ReserveTeamQuota(debtTeam.ID, owner.Id, debtKey.Id, "while-in-debt", 1)
				require.ErrorIs(t, err, ErrTeamQuota)
				repaid, err := TransferTeamWallet(debtTeam.ID, owner.Id, 20, "deposit", "repayment", "real overage")
				require.NoError(t, err)
				assert.Equal(t, 5, repaid.Entry.TeamQuotaAfter)
				_, err = ReserveTeamQuota(debtTeam.ID, owner.Id, debtKey.Id, "zero-hold", 0)
				require.NoError(t, err)
				_, err = TransferTeamWallet(debtTeam.ID, owner.Id, 1, "withdraw", "while-zero-pending", "")
				require.ErrorIs(t, err, ErrTeamBusy)
				require.ErrorIs(t, TransferTeamOwnership(debtTeam.ID, owner.Id, member.Id), ErrTeamBusy)
				require.ErrorIs(t, DissolveTeam(debtTeam.ID, owner.Id), ErrTeamBusy)
				require.NoError(t, RefundTeamQuota(debtTeam.ID, owner.Id, debtKey.Id, "zero-hold"))
				require.NoError(t, RefundTeamQuota(debtTeam.ID, owner.Id, debtKey.Id, "zero-hold"))
				_, err = TransferTeamWallet(debtTeam.ID, owner.Id, 5, "withdraw", "after-zero-completed", "")
				require.NoError(t, err)
				require.NoError(t, DissolveTeam(debtTeam.ID, owner.Id))
			})
			t.Run("task terminal helper rolls back atomically and reports matching replay", func(t *testing.T) {
				taskTeam, err := CreateTeam(owner.Id, TeamCreate{Name: "Durable task"})
				require.NoError(t, err)
				_, err = TransferTeamWallet(taskTeam.ID, owner.Id, 10, "deposit", "opening", "")
				require.NoError(t, err)
				taskKey, err := CreateTeamToken(taskTeam.ID, owner.Id, &Token{Name: "task", Key: "task-fixture-key-" + dialect, Status: common.TokenStatusDisabled, UnlimitedQuota: true, ExpiredTime: -1})
				require.NoError(t, err)
				assert.Equal(t, common.TokenStatusDisabled, taskKey.Status)
				_, err = ReserveTeamQuota(taskTeam.ID, owner.Id, taskKey.Id, "task", 5)
				require.NoError(t, err)
				rollback := errors.New("task persistence failed")
				err = db.Transaction(func(tx *gorm.DB) error {
					replay, err := finishTeamQuotaTx(tx, taskTeam.ID, owner.Id, taskKey.Id, "task", 3, TeamUsage{}, false)
					require.NoError(t, err)
					assert.False(t, replay)
					return rollback
				})
				require.ErrorIs(t, err, rollback)
				var current Team
				require.NoError(t, db.First(&current, taskTeam.ID).Error)
				assert.Equal(t, 5, current.Quota)
				assert.Equal(t, 5, current.ReservedQuota)
				for _, expectedReplay := range []bool{false, true} {
					require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
						replay, err := finishTeamQuotaTx(tx, taskTeam.ID, owner.Id, taskKey.Id, "task", 3, TeamUsage{}, false)
						assert.Equal(t, expectedReplay, replay)
						return err
					}))
				}
				require.NoError(t, db.First(&current, taskTeam.ID).Error)
				assert.Equal(t, 7, current.Quota)
				assert.Zero(t, current.ReservedQuota)
				assert.Equal(t, 3, current.UsedQuota)
			})
			t.Run("concurrent transfer retries produce one financial effect", func(t *testing.T) {
				concurrentTeam, err := CreateTeam(owner.Id, TeamCreate{Name: "Concurrent transfers"})
				require.NoError(t, err)
				var before User
				require.NoError(t, db.First(&before, owner.Id).Error)
				var wait sync.WaitGroup
				results := make(chan *TeamTransferResult, 8)
				failures := make(chan error, 8)
				for range 8 {
					wait.Add(1)
					go func() {
						defer wait.Done()
						result, err := TransferTeamWallet(concurrentTeam.ID, owner.Id, 50, "deposit", "same-request", "concurrent")
						results <- result
						failures <- err
					}()
				}
				wait.Wait()
				close(results)
				close(failures)
				for err := range failures {
					require.NoError(t, err)
				}
				firstEffects := 0
				for result := range results {
					if !result.Replay {
						firstEffects++
					}
				}
				assert.Equal(t, 1, firstEffects)
				var after User
				require.NoError(t, db.First(&after, owner.Id).Error)
				assert.Equal(t, before.Quota-50, after.Quota)
				var current Team
				require.NoError(t, db.First(&current, concurrentTeam.ID).Error)
				assert.Equal(t, 50, current.Quota)
				var receipts int64
				require.NoError(t, db.Model(&TeamWalletEntry{}).Where("team_id = ?", concurrentTeam.ID).Count(&receipts).Error)
				assert.EqualValues(t, 1, receipts)
			})
			t.Run("concurrent link invitation accepts obey use count and member cap", func(t *testing.T) {
				inviteTeam, err := CreateTeam(owner.Id, TeamCreate{Name: "Concurrent invitations", MaxMembers: 2})
				require.NoError(t, err)
				link, err := CreateTeamInvitation(inviteTeam.ID, owner.Id, TeamInviteInput{Role: TeamRoleMember, MaxUses: 1, TTLHours: 1})
				require.NoError(t, err)
				var wait sync.WaitGroup
				results := make(chan error, 2)
				for _, userID := range []int{member.Id, outsider.Id} {
					wait.Add(1)
					go func(id int) {
						defer wait.Done()
						_, err := AcceptTeamInvitation(link.Token, id)
						results <- err
					}(userID)
				}
				wait.Wait()
				close(results)
				successes := 0
				for err := range results {
					if err == nil {
						successes++
					} else {
						assert.ErrorIs(t, err, ErrTeamForbidden)
					}
				}
				assert.Equal(t, 1, successes)
				var accepted TeamInvitation
				require.NoError(t, db.First(&accepted, link.ID).Error)
				assert.Equal(t, 1, accepted.UsedCount)
				assert.Equal(t, "accepted", accepted.Status)
				var memberCount int64
				require.NoError(t, db.Model(&TeamMember{}).Where("team_id = ?", inviteTeam.ID).Count(&memberCount).Error)
				assert.EqualValues(t, 2, memberCount)
			})
			t.Run("terminal team debit and immutable subsite commission commit together", func(t *testing.T) {
				site := Subsite{ID: 81, OwnerUserID: owner.Id, Status: SubsiteActive, Revision: 1, SiteName: "Team billing", CommissionFreezeDays: 7}
				require.NoError(t, db.Create(&site).Error)
				user := User{Username: "commission-team-user", AffCode: "commission-team-user", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, SubsiteID: site.ID, Quota: 1000}
				require.NoError(t, db.Create(&user).Error)
				commissionTeam, err := CreateTeam(user.Id, TeamCreate{Name: "Commission team"})
				require.NoError(t, err)
				require.NoError(t, db.Model(commissionTeam).Update("quota", 200).Error)
				key, err := CreateTeamToken(commissionTeam.ID, user.Id, &Token{Name: "commission", Key: "commission-team-" + dialect, UnlimitedQuota: true, ExpiredTime: -1})
				require.NoError(t, err)
				record, err := ReserveTeamQuota(commissionTeam.ID, user.Id, key.Id, "commission-request", 100)
				require.NoError(t, err)
				snapshot := &SubsiteBillingSnapshot{SiteID: site.ID, UserID: user.Id, OwnerUserID: owner.Id, Group: "default", EffectiveRate: 2, Floor: 1, SourceRoute: "distribution", FundingSource: "team", CommissionFreezeDays: 7, Revision: 1}
				invalid := *snapshot
				invalid.Floor = 3
				require.ErrorIs(t, SettleTeamQuota(commissionTeam.ID, user.Id, key.Id, record.RequestID, 90, TeamUsage{}, &invalid), ErrSubsiteInvalid)
				var pending TeamReservation
				require.NoError(t, db.First(&pending, record.ID).Error)
				assert.Equal(t, "reserved", pending.Status)
				assert.Nil(t, pending.SubsiteSnapshot)
				var current Team
				require.NoError(t, db.First(&current, commissionTeam.ID).Error)
				assert.Equal(t, 100, current.Quota)
				assert.Equal(t, 100, current.ReservedQuota)
				require.NoError(t, SettleTeamQuota(commissionTeam.ID, user.Id, key.Id, record.RequestID, 90, TeamUsage{}, snapshot))
				require.NoError(t, SettleTeamQuota(commissionTeam.ID, user.Id, key.Id, record.RequestID, 90, TeamUsage{}, snapshot))
				changed := *snapshot
				changed.EffectiveRate = 3
				require.ErrorIs(t, SettleTeamQuota(commissionTeam.ID, user.Id, key.Id, record.RequestID, 90, TeamUsage{}, &changed), ErrTeamConflict)
				require.NoError(t, db.First(&pending, record.ID).Error)
				assert.Equal(t, snapshot, pending.SubsiteSnapshot)
				var ledger []SubsiteCommissionLedger
				require.NoError(t, db.Where("subsite_id = ?", site.ID).Find(&ledger).Error)
				require.Len(t, ledger, 1)
				assert.Equal(t, fmt.Sprintf("team:%d:%d", commissionTeam.ID, record.ID), ledger[0].Reference)
				assert.Equal(t, 90, ledger[0].BilledQuota)
				assert.Equal(t, 45, ledger[0].PlatformCost)
				assert.Equal(t, 45, ledger[0].SpreadQuota)
				assert.NotEmpty(t, ledger[0].BillingDigest)
				require.NoError(t, db.First(&current, commissionTeam.ID).Error)
				assert.Equal(t, 110, current.Quota)
				assert.Zero(t, current.ReservedQuota)
				var personal User
				require.NoError(t, db.First(&personal, user.Id).Error)
				assert.Equal(t, 1000, personal.Quota)
				zero, err := ReserveTeamQuota(commissionTeam.ID, user.Id, key.Id, "commission-refund", 5)
				require.NoError(t, err)
				// Revocation after dispatch does not block the original receipt.
				require.NoError(t, db.Delete(&user).Error)
				require.NoError(t, RefundTeamQuota(commissionTeam.ID, user.Id, key.Id, zero.RequestID, snapshot))
				require.NoError(t, RefundTeamQuota(commissionTeam.ID, user.Id, key.Id, zero.RequestID, snapshot))
				require.ErrorIs(t, RefundTeamQuota(commissionTeam.ID, user.Id, key.Id, zero.RequestID, &changed), ErrTeamConflict)
				var refunded SubsiteCommissionLedger
				require.NoError(t, db.Where("subsite_id = ? AND reference = ?", site.ID, fmt.Sprintf("team:%d:%d", commissionTeam.ID, zero.ID)).First(&refunded).Error)
				assert.Zero(t, refunded.BilledQuota)
				assert.Zero(t, refunded.SpreadQuota)
				assert.NotEmpty(t, refunded.BillingDigest)
			})
			t.Run("team tenant identity is derived from owner and legacy migration revokes cross tenant grants", func(t *testing.T) {
				tenantUser := User{Username: "tenant-team-owner", AffCode: "tenant-team-owner", Status: common.UserStatusEnabled, Quota: 1000, SubsiteID: 44}
				require.NoError(t, db.Create(&tenantUser).Error)
				mainTeam, err := CreateTeam(owner.Id, TeamCreate{Name: "Main scope", AllowMemberKeys: true})
				require.NoError(t, err)
				assert.Zero(t, mainTeam.SubsiteID)
				tenantTeam, err := CreateTeam(tenantUser.Id, TeamCreate{Name: "Tenant scope", AllowMemberKeys: true})
				require.NoError(t, err)
				assert.Equal(t, 44, tenantTeam.SubsiteID)
				tenantKey, err := CreateTeamToken(tenantTeam.ID, tenantUser.Id, &Token{Name: "tenant scoped", Key: "tenant-scope-key-" + dialect, UnlimitedQuota: true, ExpiredTime: -1})
				require.NoError(t, err)
				assert.Equal(t, 44, tenantKey.SubsiteID)
				_, err = CreateTeamInvitation(mainTeam.ID, owner.Id, TeamInviteInput{InviteeID: tenantUser.Id})
				require.ErrorIs(t, err, ErrTeamInput)
				link, err := CreateTeamInvitation(mainTeam.ID, owner.Id, TeamInviteInput{})
				require.NoError(t, err)
				_, err = AcceptTeamInvitation(link.Token, tenantUser.Id)
				require.ErrorIs(t, err, ErrTeamForbidden)
				legacyMember := TeamMember{TeamID: mainTeam.ID, UserID: tenantUser.Id, Role: TeamRoleMember, Status: TeamMemberActive, ReservedQuota: 10}
				require.NoError(t, db.Create(&legacyMember).Error)
				legacyKey := Token{UserId: tenantUser.Id, Name: "legacy cross tenant", Key: "legacy-tenant-key-" + dialect, Status: common.TokenStatusEnabled, UnlimitedQuota: true, ExpiredTime: -1}
				require.NoError(t, db.Create(&legacyKey).Error)
				require.NoError(t, db.Create(&TeamToken{TeamID: mainTeam.ID, UserID: tenantUser.Id, TokenID: legacyKey.Id}).Error)
				require.NoError(t, db.Model(mainTeam).Updates(map[string]any{"quota": 100, "reserved_quota": 10}).Error)
				require.NoError(t, db.Create(&TeamReservation{TeamID: mainTeam.ID, UserID: tenantUser.Id, TokenID: legacyKey.Id, RequestID: "legacy-admitted", Status: "reserved", Reserved: 10}).Error)
				_, err = GetTeam(mainTeam.ID, tenantUser.Id)
				require.ErrorIs(t, err, ErrTeamForbidden)
				require.ErrorIs(t, TransferTeamOwnership(mainTeam.ID, owner.Id, tenantUser.Id), ErrTeamBusy)
				listed, err := ListUserTeams(tenantUser.Id)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				assert.Equal(t, tenantTeam.ID, listed[0].ID)
				// Recreate the real old schema, then run the production migration.
				require.NoError(t, db.Migrator().DropColumn(&Team{}, "SubsiteID"))
				if dialect == "postgres" {
					// An actual binary upgrade starts with a fresh pool. Drop the
					// old SELECT * prepared plans after this in-process old-DDL fixture.
					sqlDB.SetMaxIdleConns(0)
					sqlDB.SetMaxIdleConns(8)
				}
				require.NoError(t, MigrateTeams(db))
				var migratedMain, migratedTenant Team
				require.NoError(t, db.First(&migratedMain, mainTeam.ID).Error)
				require.NoError(t, db.First(&migratedTenant, tenantTeam.ID).Error)
				assert.Zero(t, migratedMain.SubsiteID)
				assert.Equal(t, 44, migratedTenant.SubsiteID)
				assert.Equal(t, 100, migratedMain.Quota)
				assert.Equal(t, 10, migratedMain.ReservedQuota)
				require.NoError(t, db.First(&legacyMember, legacyMember.ID).Error)
				assert.Equal(t, TeamMemberRemoved, legacyMember.Status)
				_, err = AuthorizeTeamToken(legacyKey.Id)
				require.ErrorIs(t, err, ErrTeamForbidden)
				// An admitted request retains its real terminal settlement after revocation.
				require.NoError(t, SettleTeamQuota(mainTeam.ID, tenantUser.Id, legacyKey.Id, "legacy-admitted", 5, TeamUsage{InputTokens: 2}))
				require.NoError(t, db.First(&migratedMain, mainTeam.ID).Error)
				assert.Equal(t, 105, migratedMain.Quota)
				assert.Zero(t, migratedMain.ReservedQuota)
				require.ErrorIs(t, TransferTeamOwnership(mainTeam.ID, owner.Id, tenantUser.Id), ErrTeamForbidden)
			})
			t.Run("repeat migration preserves populated wallets and durable receipts", func(t *testing.T) {
				var before, after []Team
				require.NoError(t, db.Order("id").Find(&before).Error)
				var receiptsBefore, receiptsAfter []TeamReservation
				require.NoError(t, db.Order("id").Find(&receiptsBefore).Error)
				for range 2 {
					require.NoError(t, MigrateTeams(db))
				}
				require.NoError(t, db.Order("id").Find(&after).Error)
				require.NoError(t, db.Order("id").Find(&receiptsAfter).Error)
				assert.Equal(t, before, after)
				assert.Equal(t, receiptsBefore, receiptsAfter)
			})
		})
	}
}
