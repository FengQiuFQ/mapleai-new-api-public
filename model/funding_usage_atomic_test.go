package model

import (
	"context"
	"errors"
	"os"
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

func TestFundingUsageAtomicDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect != "sqlite" {
				env := "TEST_MYSQL_DSN"
				if dialect == "postgres" {
					env = "TEST_POSTGRES_DSN"
				}
				if os.Getenv(env) == "" {
					t.Skip(env + " is not configured")
				}
				if dialect == "mysql" {
					driver = mysql.Open(os.Getenv(env))
				} else {
					driver = postgres.Open(os.Getenv(env))
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "funding_usage_atomic_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			oldDB, oldMain, oldLog, oldRedis, oldBatch := DB, common.MainDatabaseType(), common.LogDatabaseType(), common.RedisEnabled, common.BatchUpdateEnabled
			DB = db
			common.SetDatabaseTypes(common.DatabaseType(dialect), oldLog)
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				DB = oldDB
				common.SetDatabaseTypes(oldMain, oldLog)
				common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
				assert.NoError(t, sqlDB.Close())
			})
			entities := []any{&User{}, &Token{}, &Task{}, &SubscriptionPlan{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &Team{}, &TeamMember{}, &TeamInvitation{}, &TeamToken{}, &TeamWalletEntry{}, &TeamReservation{}, &TeamRequestFee{}, &TeamRequestBilling{}, &TokenAdmissionCharge{}}
			entities = append(entities, WalletRequestMigrationModels()...)
			entities = append(entities, UsageLogOutboxMigrationModels()...)
			for _, entity := range entities {
				require.False(t, db.Migrator().HasTable(entity))
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(entity)) })
			}
			for _, source := range []string{"wallet", "subscription", "team"} {
				t.Run(source, func(t *testing.T) {
					for _, asynchronous := range []bool{false, true} {
						t.Run(map[bool]string{false: "synchronous", true: "task"}[asynchronous], func(t *testing.T) {
							nonce := common.GetRandomString(10)
							user := User{Username: "funding-" + nonce, AffCode: nonce, Status: common.UserStatusEnabled, Quota: 1000}
							require.NoError(t, db.Create(&user).Error)
							token := Token{UserId: user.Id, Name: "fixture", Status: common.TokenStatusEnabled, RemainQuota: 1000, ExpiredTime: -1}
							require.NoError(t, PrepareTokenCredential(&token, "funding-fixture-"+nonce))
							require.NoError(t, db.Create(&token).Error)
							requestID := "funding-" + nonce
							wid := WalletRequestIdentity{UserID: user.Id, TokenID: token.Id, RequestID: requestID}
							sid := SubscriptionRequestIdentity{UserID: user.Id, TokenID: token.Id, RequestID: requestID, Group: "gpt", Model: "fixture"}
							teamID, subscriptionID := 0, 0
							switch source {
							case "wallet":
								_, err = ReserveWalletRequest(wid, 80)
							case "subscription":
								plan := SubscriptionPlan{Title: "fixture", Enabled: true, DurationUnit: "day", DurationValue: 7, TotalAmount: 1000, DailyLimit: 100, GroupName: "gpt"}
								require.NoError(t, db.Create(&plan).Error)
								require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
									sub, e := CreateUserSubscriptionFromPlanTx(tx, user.Id, &plan, "admin")
									if e == nil {
										subscriptionID = sub.Id
									}
									return e
								}))
								_, err = ReserveSubscriptionRequest(sid, 80)
							case "team":
								team, e := CreateTeam(user.Id, TeamCreate{Name: "fixture", MaxMembers: 3, MaxKeys: 5})
								require.NoError(t, e)
								teamID = team.ID
								require.NoError(t, db.Model(team).Update("quota", 1000).Error)
								// The team grant belongs to this same API key.
								require.NoError(t, db.Create(&TeamToken{TeamID: teamID, UserID: user.Id, TokenID: token.Id}).Error)
								_, err = ReserveTeamRequestQuota(teamID, user.Id, token.Id, requestID, 80)
							}
							require.NoError(t, err)
							log := &Log{UserId: user.Id, TokenId: token.Id, RequestId: requestID, Type: LogTypeConsume, CreatedAt: common.GetTimestamp(), Quota: 30, ModelName: "fixture", Group: "gpt"}
							count := func() int64 { var n int64; require.NoError(t, db.Model(&UsageLogOutbox{}).Count(&n).Error); return n }
							before := count()
							injected := errors.New("fixture usage outbox write failed")
							const callback = "funding_usage_atomic:outbox"
							fail := func() {
								require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
									if tx.Statement.Table == "funding_usage_atomic_usage_log_outboxes" {
										tx.AddError(injected)
									}
								}))
							}
							resume := func() { require.NoError(t, db.Callback().Create().Remove(callback)) }
							if asynchronous {
								task := Task{TaskID: requestID, UserId: user.Id, Quota: 80, Status: TaskStatusSuccess, Group: "gpt", PrivateData: TaskPrivateData{BillingSource: source, TokenId: token.Id, TeamID: teamID, SubscriptionId: subscriptionID}}
								switch source {
								case "team":
									task.PrivateData.TeamRequestID = requestID
								case "wallet":
									task.PrivateData.WalletRequestID = requestID
								case "subscription":
									task.PrivateData.SubscriptionRequestID = requestID
								}
								log.Quota = 80
								require.NoError(t, SetTaskInitialUsageLog(&task, log))
								fail()
								require.ErrorIs(t, task.Insert(), injected)
								resume()
								assert.Equal(t, before, count())
								var rows int64
								require.NoError(t, db.Model(&Task{}).Where("task_id = ?", requestID).Count(&rows).Error)
								assert.Zero(t, rows)
								task.ID = 0
								require.NoError(t, task.Insert())
								assert.Equal(t, before+1, count())
								log.Type, log.Quota = LogTypeRefund, 50
								prepare := func(value *Log) error {
									switch source {
									case "team":
										return PrepareTeamTaskTerminalLog(&task, value)
									case "wallet":
										return PrepareWalletTaskTerminalLog(&task, value)
									default:
										return PrepareSubscriptionTaskTerminalLog(&task, value)
									}
								}
								finish := func() error {
									switch source {
									case "team":
										_, _, e := FinishTeamTaskQuota(&task, 30, TeamUsage{}, false)
										return e
									case "wallet":
										_, _, e := FinishWalletTaskQuota(&task, 30, false)
										return e
									default:
										_, _, e := FinishSubscriptionTaskQuota(&task, 30, false)
										return e
									}
								}
								require.NoError(t, prepare(log))
								fail()
								require.ErrorIs(t, finish(), injected)
								resume()
								assert.Equal(t, before+1, count())
								require.NoError(t, finish())
								assert.Equal(t, before+2, count())
								require.NoError(t, prepare(nil))
								require.NoError(t, finish())
								assert.Equal(t, before+2, count())
							} else {
								finish := func() error {
									switch source {
									case "team":
										_, e := FinishTeamRequestQuota(teamID, user.Id, token.Id, requestID, 30, TeamUsage{}, false, nil, log)
										return e
									case "wallet":
										_, _, e := FinalizeWalletRequest(wid, 30, false, log)
										return e
									default:
										return FinishSubscriptionRequest(sid, 30, false, log)
									}
								}
								fail()
								require.ErrorIs(t, finish(), injected)
								resume()
								assert.Equal(t, before, count())
								// The pending intent and immutable payload survive the apply failure.
								switch source {
								case "team":
									require.NoError(t, RecoverTeamRequestBilling(context.Background(), 100))
								case "wallet":
									_, _, e := ApplyWalletRequestFinalization(context.Background(), requestID)
									require.NoError(t, e)
								case "subscription":
									require.NoError(t, RecoverSubscriptionRequests(context.Background(), 100))
								}
								assert.Equal(t, before+1, count())
								require.NoError(t, finish())
								assert.Equal(t, before+1, count())
								changed := *log
								changed.TokenId++
								switch source {
								case "team":
									_, e := FinishTeamRequestQuota(teamID, user.Id, token.Id, requestID, 30, TeamUsage{}, false, nil, &changed)
									require.ErrorIs(t, e, ErrUsageLogConflict)
								case "wallet":
									_, _, e := FinalizeWalletRequest(wid, 30, false, &changed)
									require.ErrorIs(t, e, ErrUsageLogConflict)
								case "subscription":
									require.ErrorIs(t, FinishSubscriptionRequest(sid, 30, false, &changed), ErrUsageLogConflict)
								}
							}
							require.NoError(t, db.First(&token, token.Id).Error)
							assert.Equal(t, 970, token.RemainQuota)
						})
					}
				})
			}
		})
	}
}
