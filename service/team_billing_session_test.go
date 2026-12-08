package service

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestTeamBillingSessionDatabaseMatrix(t *testing.T) {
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "team_session_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			oldDB, oldLogDB := model.DB, model.LOG_DB
			oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
			oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
			model.DB, model.LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				model.DB, model.LOG_DB = oldDB, oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
				require.NoError(t, sqlDB.Close())
			})
			entities := []any{&model.User{}, &model.Token{}, &model.Task{}, &model.Channel{}, &model.Log{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}, &model.Team{}, &model.TeamMember{}, &model.TeamInvitation{}, &model.TeamToken{}, &model.TeamWalletEntry{}, &model.TeamReservation{}, &model.TeamRequestFee{}, &model.TeamRequestBilling{}}
			entities = append(entities, model.WalletRequestMigrationModels()...)
			entities = append(entities, model.TokenAdmissionMigrationModels()...)
			for _, entity := range entities {
				require.False(t, db.Migrator().HasTable(entity), "use an empty disposable database")
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(entity)) })
			}
			fixture := func(t *testing.T, quota, tokenQuota int) (*gin.Context, *relaycommon.RelayInfo, *model.Team, *model.Token) {
				t.Helper()
				nonce := common.GetRandomString(8)
				user := model.User{Username: "billing-" + nonce, AffCode: nonce, Quota: 0, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				team, err := model.CreateTeam(user.Id, model.TeamCreate{Name: "Billing " + nonce})
				require.NoError(t, err)
				require.NoError(t, db.Model(team).Update("quota", quota).Error)
				token, err := model.CreateTeamToken(team.ID, user.Id, &model.Token{Name: "team", Key: "team-billing-" + nonce, RemainQuota: tokenQuota, ExpiredTime: -1})
				require.NoError(t, err)
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
				info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key, RequestId: "request-" + nonce, UserSetting: dto.UserSetting{BillingPreference: "subscription_only"}, ForcePreConsume: true}
				return ctx, info, team, token
			}
			loadReservation := func(t *testing.T, info *relaycommon.RelayInfo) model.TeamReservation {
				t.Helper()
				var record model.TeamReservation
				require.NoError(t, db.Where("team_id = ? AND request_id = ?", info.TeamID, info.RequestId).First(&record).Error)
				return record
			}
			for _, batch := range []bool{false, true} {
				t.Run(fmt.Sprintf("team request batch=%t", batch), func(t *testing.T) {
					common.BatchUpdateEnabled = batch
					ctx, info, team, token := fixture(t, 600, 1000)
					require.Nil(t, PreConsumeBilling(ctx, 100, info))
					assert.Equal(t, BillingSourceTeam, info.BillingSource)
					assert.Equal(t, "reserved", loadReservation(t, info).Status)
					setBillingUsage(info, &dto.Usage{PromptTokens: 80, CompletionTokens: 20, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 30}})
					require.NoError(t, info.Billing.Settle(100), "equal-price settlement must finalize the hold")
					require.NoError(t, info.Billing.Settle(100))
					require.ErrorIs(t, info.Billing.Settle(101), model.ErrTeamConflict)
					record := loadReservation(t, info)
					assert.Equal(t, "settled", record.Status)
					assert.Equal(t, 100, record.Actual)
					assert.Equal(t, 80, record.InputTokens)
					assert.Equal(t, 20, record.OutputTokens)
					assert.Equal(t, 30, record.CacheTokens)
					require.NoError(t, db.First(team, team.ID).Error)
					assert.Equal(t, 500, team.Quota)
					assert.Zero(t, team.ReservedQuota)
					assert.Equal(t, 100, team.UsedQuota)
					require.NoError(t, db.First(token, token.Id).Error)
					assert.Equal(t, 900, token.RemainQuota)
					personal, err := model.GetUserQuota(info.UserId, true)
					require.NoError(t, err)
					assert.Zero(t, personal)
				})
			}
			t.Run("zero price creates and finalizes durable reservations", func(t *testing.T) {
				for _, refund := range []bool{false, true} {
					ctx, info, _, _ := fixture(t, 0, 0)
					require.Nil(t, PreConsumeFreeBilling(ctx, info))
					require.NotNil(t, info.Billing)
					assert.True(t, info.Billing.NeedsRefund())
					if refund {
						info.Billing.Refund(ctx)
						info.Billing.Refund(ctx)
						require.Eventually(t, func() bool {
							var r model.TeamReservation
							return db.Where("team_id = ? AND request_id = ?", info.TeamID, info.RequestId).First(&r).Error == nil && r.Status == "refunded"
						}, 3*time.Second, 10*time.Millisecond)
					} else {
						require.NoError(t, info.Billing.Settle(0))
						assert.Equal(t, "settled", loadReservation(t, info).Status)
					}
				}
			})
			t.Run("token top-up failure releases only the added team hold", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 120)
				require.Nil(t, PreConsumeBilling(ctx, 100, info))
				require.Error(t, info.Billing.ReserveBeforeSubmit(200))
				assert.Equal(t, 100, info.Billing.GetPreConsumedQuota())
				require.NoError(t, db.First(team, team.ID).Error)
				assert.Equal(t, 500, team.Quota)
				assert.Equal(t, 100, team.ReservedQuota)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 20, token.RemainQuota)
				info.Billing.Refund(ctx)
				require.Eventually(t, func() bool {
					var r model.TeamReservation
					return db.Where("team_id = ? AND request_id = ?", info.TeamID, info.RequestId).First(&r).Error == nil && r.Status == "refunded"
				}, 3*time.Second, 10*time.Millisecond)
				require.Eventually(t, func() bool { var v model.Token; return db.First(&v, token.Id).Error == nil && v.RemainQuota == 120 }, 3*time.Second, 10*time.Millisecond)
			})
			t.Run("revocation never falls back to personal funding", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 1000)
				require.NoError(t, model.RevokeTeamToken(team.ID, info.UserId, token.Id))
				_, apiErr := NewBillingSession(ctx, info, 100)
				require.NotNil(t, apiErr)
				require.Nil(t, info.Billing)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 1000, token.RemainQuota)
			})
			t.Run("asynchronous finalization commits team token and task atomically", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 1000)
				require.Nil(t, PreConsumeBilling(ctx, 100, info))
				task := model.Task{TaskID: "task-" + info.RequestId, UserId: info.UserId, Quota: 80, Status: model.TaskStatusInProgress, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceTeam, TeamID: team.ID, TeamRequestID: info.RequestId, TokenId: token.Id}}
				require.NoError(t, db.Create(&task).Error)
				require.NoError(t, SettleTaskSubmission(ctx, info, &task))
				assert.False(t, info.Billing.NeedsRefund())
				assert.Equal(t, "reserved", loadReservation(t, info).Status)
				const callback = "team_session:fail_terminal_task_update"
				injected := errors.New("task receipt storage failed")
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
					if tx.Statement.Table == "team_session_test_tasks" {
						tx.AddError(injected)
					}
				}))
				_, _, err := model.FinishTeamTaskQuota(&task, 60, model.TeamUsage{OutputTokens: 25}, false)
				require.ErrorIs(t, err, injected)
				require.NoError(t, db.Callback().Update().Remove(callback))
				assert.Equal(t, "reserved", loadReservation(t, info).Status)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 900, token.RemainQuota)
				delta, replay, err := model.FinishTeamTaskQuota(&task, 60, model.TeamUsage{OutputTokens: 25}, false)
				require.NoError(t, err)
				assert.False(t, replay)
				assert.Equal(t, -20, delta)
				_, replay, err = model.FinishTeamTaskQuota(&task, 60, model.TeamUsage{OutputTokens: 25}, false)
				require.NoError(t, err)
				assert.True(t, replay)
				require.NoError(t, db.First(team, team.ID).Error)
				assert.Equal(t, 540, team.Quota)
				assert.Zero(t, team.ReservedQuota)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 940, token.RemainQuota)
				assert.Equal(t, 60, token.UsedQuota)
				assert.Equal(t, 60, task.Quota)
			})
			t.Run("realtime response holds are reconciled once", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 1000)
				require.Nil(t, PreConsumeBilling(ctx, 50, info))
				session := info.Billing.(*BillingSession)
				require.NoError(t, session.ReserveRealtime(40))
				require.NoError(t, session.ReserveRealtime(40))
				assert.Equal(t, 80, session.GetPreConsumedQuota())
				require.NoError(t, session.Settle(80))
				require.NoError(t, db.First(team, team.ID).Error)
				assert.Equal(t, 520, team.Quota)
				assert.Equal(t, 80, team.UsedQuota)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 920, token.RemainQuota)
			})
			t.Run("completed work is retained when settlement storage fails", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 1000)
				require.Nil(t, PreConsumeBilling(ctx, 100, info))
				injected := errors.New("team settlement failed")
				const callback = "team_session:funding_failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
					if tx.Statement.Table == "team_session_test_teams" {
						tx.AddError(injected)
					}
				}))
				require.ErrorIs(t, info.Billing.Settle(80), injected)
				assert.False(t, info.Billing.NeedsRefund())
				info.Billing.Refund(ctx)
				require.NoError(t, db.Callback().Update().Remove(callback))
				assert.Equal(t, "reserved", loadReservation(t, info).Status)
				require.NoError(t, info.Billing.Settle(80))
				require.NoError(t, db.First(team, team.ID).Error)
				assert.Equal(t, 520, team.Quota)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 920, token.RemainQuota)
			})
			t.Run("team request fees have an independent atomic receipt", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 1000)
				require.Nil(t, PreConsumeBilling(ctx, 100, info))
				require.NoError(t, info.Billing.Settle(100))
				applied, err := model.ChargeTeamRequestFee(team.ID, info.UserId, token.Id, info.RequestId, 30)
				require.NoError(t, err)
				assert.True(t, applied)
				applied, err = model.ChargeTeamRequestFee(team.ID, info.UserId, token.Id, info.RequestId, 30)
				require.NoError(t, err)
				assert.False(t, applied)
				_, err = model.ChargeTeamRequestFee(team.ID, info.UserId, token.Id, info.RequestId, 31)
				require.ErrorIs(t, err, model.ErrTeamConflict)
				require.NoError(t, db.First(team, team.ID).Error)
				assert.Equal(t, 470, team.Quota)
				assert.Equal(t, 130, team.UsedQuota)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 870, token.RemainQuota)
				assert.Equal(t, 130, token.UsedQuota)
				var requests, fees int64
				require.NoError(t, db.Model(&model.TeamReservation{}).Where("team_id = ?", team.ID).Count(&requests).Error)
				require.NoError(t, db.Model(&model.TeamRequestFee{}).Where("team_id = ?", team.ID).Count(&fees).Error)
				assert.EqualValues(t, 1, requests)
				assert.EqualValues(t, 1, fees)
			})
			t.Run("asynchronous team refunds are idempotent for money and tokens", func(t *testing.T) {
				ctx, info, team, token := fixture(t, 600, 1000)
				require.Nil(t, PreConsumeBilling(ctx, 100, info))
				task := model.Task{TaskID: "task-" + info.RequestId, UserId: info.UserId, Quota: 100, Status: model.TaskStatusInProgress, PrivateData: model.TaskPrivateData{BillingSource: BillingSourceTeam, TeamID: team.ID, TeamRequestID: info.RequestId, TokenId: token.Id}}
				require.NoError(t, db.Create(&task).Error)
				require.NoError(t, SettleTaskSubmission(ctx, info, &task))
				// Settle via the model seam to keep this matrix focused on financial
				// atomicity; log/statistics integration has its own polling tests.
				_, replay, err := model.FinishTeamTaskQuota(&task, 0, model.TeamUsage{}, true)
				require.NoError(t, err)
				assert.False(t, replay)
				_, replay, err = model.FinishTeamTaskQuota(&task, 0, model.TeamUsage{}, true)
				require.NoError(t, err)
				assert.True(t, replay)
				require.NoError(t, db.First(team, team.ID).Error)
				assert.Equal(t, 600, team.Quota)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 1000, token.RemainQuota)
				assert.Zero(t, token.UsedQuota)
				assert.Equal(t, "refunded", loadReservation(t, info).Status)
			})
			t.Run("ordinary wallet and subscription paths remain intact", func(t *testing.T) {
				for _, preference := range []string{"wallet_only", "subscription_only"} {
					nonce := common.GetRandomString(8)
					user := model.User{Username: "ordinary-" + nonce, AffCode: nonce, Quota: 1000, Status: common.UserStatusEnabled}
					require.NoError(t, db.Create(&user).Error)
					token := model.Token{UserId: user.Id, Key: "ordinary-" + nonce, RemainQuota: 1000, Status: common.TokenStatusEnabled}
					require.NoError(t, db.Create(&token).Error)
					plan := model.SubscriptionPlan{Title: "Plan " + nonce, QuotaResetPeriod: "never", TotalAmount: 1000}
					require.NoError(t, db.Create(&plan).Error)
					sub := model.UserSubscription{UserId: user.Id, PlanId: plan.Id, AmountTotal: 1000, Status: "active", StartTime: time.Now().Unix(), EndTime: time.Now().Add(time.Hour).Unix()}
					require.NoError(t, db.Create(&sub).Error)
					ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
					ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
					info := &relaycommon.RelayInfo{UserId: user.Id, TokenId: token.Id, TokenKey: token.Key, RequestId: nonce, ForcePreConsume: true, UserSetting: dto.UserSetting{BillingPreference: preference}}
					require.Nil(t, PreConsumeBilling(ctx, 100, info))
					require.NoError(t, info.Billing.Settle(80))
					require.NoError(t, db.First(&user, user.Id).Error)
					require.NoError(t, db.First(&sub, sub.Id).Error)
					if preference == "wallet_only" {
						assert.Equal(t, 920, user.Quota)
						assert.Zero(t, sub.AmountUsed)
					} else {
						assert.Equal(t, 1000, user.Quota)
						assert.EqualValues(t, 80, sub.AmountUsed)
					}
				}
			})
		})
	}
}
