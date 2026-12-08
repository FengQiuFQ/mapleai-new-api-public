package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestSubscriptionWindowBoundaries(t *testing.T) {
	start := time.Date(2026, 12, 6, 23, 30, 0, 0, time.UTC).Unix()
	for _, mode := range []string{SubscriptionDailyCalendar, SubscriptionDailyAnchored} {
		t.Run(mode, func(t *testing.T) {
			sub := UserSubscription{StartTime: start, EndTime: start + 3*86400, DailyLimit: 100, WeeklyLimit: 500, MonthlyLimit: 1000, DailyResetMode: mode, WindowTimezone: "UTC"}
			maintainSubscriptionWindows(&sub, start+60, true)
			sub.DailyUsed, sub.WeeklyUsed, sub.MonthlyUsed = 80, 80, 80
			first := sub.DailyWindowStart
			maintainSubscriptionWindows(&sub, start+3600, true)
			if mode == SubscriptionDailyCalendar {
				assert.Greater(t, sub.DailyWindowStart, first)
				assert.Zero(t, sub.DailyUsed)
			} else {
				assert.Equal(t, first, sub.DailyWindowStart)
				assert.EqualValues(t, 80, sub.DailyUsed)
			}
			assert.EqualValues(t, 80, sub.WeeklyUsed)
			assert.EqualValues(t, 80, sub.MonthlyUsed)
			sub.EndTime = start + 86400
			assert.Zero(t, subscriptionDailyNext(&sub), "one-day card never receives a second daily allowance")
		})
	}
	t.Run("calendar DST follows local midnight while anchored stays 24h", func(t *testing.T) {
		loc, err := time.LoadLocation("America/New_York")
		require.NoError(t, err)
		day := time.Date(2026, 3, 8, 0, 0, 0, 0, loc).Unix()
		sub := UserSubscription{StartTime: day, EndTime: day + 10*86400, DailyLimit: 10, DailyWindowStart: day, WindowTimezone: "America/New_York"}
		assert.EqualValues(t, 23*3600, subscriptionDailyNext(&sub)-day)
		sub.DailyResetMode = SubscriptionDailyAnchored
		assert.EqualValues(t, 24*3600, subscriptionDailyNext(&sub)-day)
	})
}

func TestSubscriptionRequestDatabaseMatrix(t *testing.T) {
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "subscription_window_test_"}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			oldDB, oldLogDB, oldMain, oldLog := DB, LOG_DB, common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			LOG_DB = db
			common.SetDatabaseTypes(common.DatabaseType(dialect), oldLog)
			t.Cleanup(func() {
				DB = oldDB
				LOG_DB = oldLogDB
				common.SetDatabaseTypes(oldMain, oldLog)
				assert.NoError(t, sqlDB.Close())
			})
			entities := []any{&User{}, &Token{}, &Task{}, &SubscriptionPlan{}, &UserSubscription{}, &SubscriptionPreConsumeRecord{}, &SubscriptionOrder{}, &TopUp{}, &Log{}}
			entities = append(entities, TokenAdmissionMigrationModels()...)
			for _, entity := range entities {
				require.False(t, db.Migrator().HasTable(entity), "use empty disposable database")
				require.NoError(t, db.AutoMigrate(entity))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(entity)) })
			}
			for _, entity := range entities {
				require.NoError(t, db.AutoMigrate(entity))
			}
			fixture := func(t *testing.T, planOptions ...func(*SubscriptionPlan)) (SubscriptionRequestIdentity, *UserSubscription, *Token) {
				nonce := common.GetRandomString(10)
				user := User{Username: "window-" + nonce, AffCode: nonce, Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				token := Token{UserId: user.Id, Name: "fixture", Status: common.TokenStatusEnabled, RemainQuota: 1000, ExpiredTime: -1}
				require.NoError(t, PrepareTokenCredential(&token, "window-secret-"+nonce))
				require.NoError(t, db.Create(&token).Error)
				plan := SubscriptionPlan{Title: "window", DurationUnit: SubscriptionDurationDay, DurationValue: 60, TotalAmount: 5000, GroupName: "gpt", DailyLimit: 100, WeeklyLimit: 300, MonthlyLimit: 500, DailyResetMode: SubscriptionDailyAnchored, WindowTimezone: "UTC"}
				for _, option := range planOptions {
					option(&plan)
				}
				require.NoError(t, db.Create(&plan).Error)
				var sub *UserSubscription
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
					var e error
					sub, e = CreateUserSubscriptionFromPlanTx(tx, user.Id, &plan, "admin")
					return e
				}))
				return SubscriptionRequestIdentity{RequestID: "window-" + nonce, UserID: user.Id, TokenID: token.Id, Group: "gpt", Model: "fixture"}, sub, &token
			}
			t.Run("checkout and reset terms survive plan edits and deletion", func(t *testing.T) {
				id, sub, _ := fixture(t, func(plan *SubscriptionPlan) {
					plan.QuotaResetPeriod = SubscriptionResetCustom
					plan.QuotaResetCustomSeconds = 3600
				})
				var plan SubscriptionPlan
				require.NoError(t, db.First(&plan, sub.PlanId).Error)
				order := SubscriptionOrder{UserId: id.UserID, PlanId: plan.Id, Money: 1, TradeNo: common.GetRandomString(24), Status: common.TopUpStatusPending}
				require.NoError(t, order.Insert(&plan))
				require.NoError(t, db.Model(&plan).Updates(map[string]any{"daily_limit": 1, "total_amount": 2, "group_name": "changed", "quota_reset_period": SubscriptionResetNever}).Error)
				require.NoError(t, CompleteSubscriptionOrder(order.TradeNo, "", "", ""))
				require.NoError(t, db.First(&order, order.Id).Error)
				var purchased UserSubscription
				require.NoError(t, db.First(&purchased, order.UserSubscriptionID).Error)
				assert.Equal(t, "gpt", purchased.GroupName)
				assert.EqualValues(t, 100, purchased.DailyLimit)
				assert.EqualValues(t, 5000, purchased.AmountTotal)
				assert.Equal(t, SubscriptionResetCustom, purchased.QuotaResetPeriod)
				assert.EqualValues(t, 3600, purchased.QuotaResetCustomSeconds)
				now := getDBTimestampTx(db)
				sub.LastResetTime, sub.NextResetTime, sub.AmountUsed = now-3700, now-100, 90
				require.NoError(t, db.Save(sub).Error)
				require.NoError(t, db.Delete(&plan).Error)
				_, err := ReserveSubscriptionRequest(id, 25)
				require.NoError(t, err)
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 25, sub.AmountUsed)
				assert.Greater(t, sub.NextResetTime, now)
				sub.Status, sub.EndTime = "expired", now-1
				require.NoError(t, db.Save(sub).Error)
				require.NoError(t, ExtendUserSubscription(sub.Id, 7200))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 3600, sub.NextResetTime-sub.StartTime)
			})
			t.Run("simultaneous caps route isolation and exact replay", func(t *testing.T) {
				id, sub, token := fixture(t)
				wrong := id
				wrong.Group = "claude"
				_, err := ReserveSubscriptionRequest(wrong, 60)
				require.ErrorContains(t, err, "no active subscription")
				_, err = ReserveSubscriptionRequest(id, 60)
				require.NoError(t, err)
				_, err = ReserveSubscriptionRequest(id, 60)
				require.NoError(t, err)
				wrong = id
				wrong.Model = "changed"
				_, err = ReserveSubscriptionRequest(wrong, 60)
				require.ErrorIs(t, err, ErrSubscriptionRequestConflict)
				replay, err := FinishSubscriptionRequestWithReceipt(id, 40, false)
				require.NoError(t, err)
				require.False(t, replay)
				replay, err = FinishSubscriptionRequestWithReceipt(id, 40, false)
				require.NoError(t, err)
				require.True(t, replay)
				require.ErrorIs(t, FinishSubscriptionRequest(id, 41, false), ErrSubscriptionRequestConflict)
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 40, sub.DailyUsed)
				assert.EqualValues(t, 40, sub.WeeklyUsed)
				assert.EqualValues(t, 40, sub.MonthlyUsed)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 960, token.RemainQuota)
				next := id
				next.RequestID += "-2"
				_, err = ReserveSubscriptionRequest(next, 61)
				require.ErrorContains(t, err, "subscription quota insufficient")
				allowed, err := HasActiveUserSubscriptionForGroup(id.UserID, "claude")
				require.NoError(t, err)
				assert.False(t, allowed)
			})
			t.Run("refund never credits a reset generation", func(t *testing.T) {
				id, sub, token := fixture(t)
				_, err := ReserveSubscriptionRequest(id, 80)
				require.NoError(t, err)
				require.NoError(t, ResetSubscriptionWindows(sub.Id, true, false, false))
				next := id
				next.RequestID += "-new"
				_, err = ReserveSubscriptionRequest(next, 50)
				require.NoError(t, err)
				require.NoError(t, FinishSubscriptionRequest(id, 0, true))
				require.NoError(t, FinishSubscriptionRequest(id, 0, true))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 50, sub.DailyUsed)
				assert.EqualValues(t, 50, sub.WeeklyUsed)
				assert.EqualValues(t, 50, sub.MonthlyUsed)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 950, token.RemainQuota)
			})
			t.Run("failed settlement persists intent and recovers once", func(t *testing.T) {
				id, sub, token := fixture(t)
				_, err := ReserveSubscriptionRequest(id, 70)
				require.NoError(t, err)
				injected := errors.New("fixture token write failure")
				const cb = "subscription_window:fail_token"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(cb, func(tx *gorm.DB) {
					if tx.Statement.Table == "subscription_window_test_tokens" {
						tx.AddError(injected)
					}
				}))
				replay, err := FinishSubscriptionRequestWithReceipt(id, 30, false)
				require.ErrorIs(t, err, injected)
				require.False(t, replay)
				require.NoError(t, db.Callback().Update().Remove(cb))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 70, sub.DailyUsed)
				require.NoError(t, RecoverSubscriptionRequests(context.Background(), 100))
				require.NoError(t, RecoverSubscriptionRequests(context.Background(), 100))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 30, sub.DailyUsed)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 970, token.RemainQuota)
			})
			t.Run("parallel requests cannot overrun a daily allowance", func(t *testing.T) {
				id, sub, _ := fixture(t)
				var wg sync.WaitGroup
				results := make(chan error, 8)
				for i := range 8 {
					wg.Add(1)
					go func(i int) {
						defer wg.Done()
						request := id
						request.RequestID = fmt.Sprintf("%s-%d", id.RequestID, i)
						_, e := ReserveSubscriptionRequest(request, 20)
						results <- e
					}(i)
				}
				wg.Wait()
				close(results)
				passed := 0
				for e := range results {
					if e == nil {
						passed++
					} else {
						require.ErrorContains(t, e, "subscription quota insufficient")
					}
				}
				assert.Equal(t, 5, passed)
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 100, sub.DailyUsed)
			})
			t.Run("weekly and monthly caps remain concurrent", func(t *testing.T) {
				id, sub, _ := fixture(t)
				for i := range 3 {
					require.NoError(t, ResetSubscriptionWindows(sub.Id, true, false, false))
					next := id
					next.RequestID = fmt.Sprintf("%s-week-%d", id.RequestID, i)
					_, err := ReserveSubscriptionRequest(next, 100)
					require.NoError(t, err)
				}
				require.NoError(t, ResetSubscriptionWindows(sub.Id, true, false, false))
				next := id
				next.RequestID += "-week-full"
				_, err := ReserveSubscriptionRequest(next, 1)
				require.ErrorContains(t, err, "subscription quota insufficient")
				require.NoError(t, ResetSubscriptionWindows(sub.Id, true, true, false))
				for i := range 2 {
					require.NoError(t, ResetSubscriptionWindows(sub.Id, true, false, false))
					next.RequestID = fmt.Sprintf("%s-month-%d", id.RequestID, i)
					_, err = ReserveSubscriptionRequest(next, 100)
					require.NoError(t, err)
				}
				require.NoError(t, ResetSubscriptionWindows(sub.Id, true, true, false))
				next.RequestID += "-monthly-full"
				_, err = ReserveSubscriptionRequest(next, 1)
				require.ErrorContains(t, err, "subscription quota insufficient")
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 500, sub.MonthlyUsed)
			})
			t.Run("task receipt and terminal quota commit together", func(t *testing.T) {
				id, sub, token := fixture(t)
				_, err := ReserveSubscriptionRequest(id, 80)
				require.NoError(t, err)
				task := Task{TaskID: id.RequestID, UserId: id.UserID, Quota: 80, Status: TaskStatusSuccess, PrivateData: TaskPrivateData{BillingSource: "subscription", SubscriptionId: sub.Id, SubscriptionRequestID: id.RequestID, TokenId: token.Id}}
				require.NoError(t, task.Insert())
				const cb = "subscription_window:fail_task"
				injected := errors.New("fixture task receipt write failure")
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(cb, func(tx *gorm.DB) {
					if tx.Statement.Table == "subscription_window_test_tasks" {
						tx.AddError(injected)
					}
				}))
				_, _, err = FinishSubscriptionTaskQuota(&task, 30, false)
				require.ErrorIs(t, err, injected)
				require.NoError(t, db.Callback().Update().Remove(cb))
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 920, token.RemainQuota)
				require.NoError(t, RecoverSubscriptionRequests(context.Background(), 100))
				require.NoError(t, db.First(&task, task.ID).Error)
				assert.Equal(t, 30, task.Quota)
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.EqualValues(t, 30, sub.DailyUsed)
				require.NoError(t, db.First(token, token.Id).Error)
				assert.Equal(t, 970, token.RemainQuota)
				_, replay, err := FinishSubscriptionTaskQuota(&task, 30, false)
				require.NoError(t, err)
				assert.True(t, replay)
			})
			t.Run("active extension keeps cadence expired extension starts a new grant", func(t *testing.T) {
				id, sub, _ := fixture(t)
				_, err := ReserveSubscriptionRequest(id, 60)
				require.NoError(t, err)
				originalStart, originalEnd := sub.StartTime, sub.EndTime
				require.NoError(t, ExtendUserSubscription(sub.Id, 86400))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.Equal(t, originalStart, sub.StartTime)
				assert.Equal(t, originalEnd+86400, sub.EndTime)
				assert.EqualValues(t, 60, sub.DailyUsed)
				require.NoError(t, db.Model(sub).Updates(map[string]any{"end_time": common.GetTimestamp() - 1, "status": "expired"}).Error)
				require.NoError(t, ExtendUserSubscription(sub.Id, 2*86400))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.Equal(t, "active", sub.Status)
				assert.Zero(t, sub.DailyUsed)
				require.NoError(t, FinishSubscriptionRequest(id, 0, true))
				require.NoError(t, db.First(sub, sub.Id).Error)
				assert.Zero(t, sub.AmountUsed)
			})
		})
	}
}
