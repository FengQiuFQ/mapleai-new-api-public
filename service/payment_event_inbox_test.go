package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// TopUp's released schema, before payment receipt columns were introduced.
type paymentLegacyTopUp struct {
	Id              int
	UserId          int
	Amount          int64
	Money           float64
	TradeNo         string `gorm:"unique;type:varchar(255);index"`
	PaymentMethod   string `gorm:"type:varchar(50)"`
	PaymentProvider string `gorm:"type:varchar(50);default:''"`
	CreateTime      int64
	CompleteTime    int64
	Status          string
}

func TestPaymentEventInboxDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "payments.sqlite"))
			case "mysql":
				if os.Getenv("TEST_MYSQL_DSN") == "" {
					t.Skip("TEST_MYSQL_DSN not configured")
				}
				driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
			case "postgres":
				if os.Getenv("TEST_POSTGRES_DSN") == "" {
					t.Skip("TEST_POSTGRES_DSN not configured")
				}
				driver = postgres.Open(os.Getenv("TEST_POSTGRES_DSN"))
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "payment_event_test_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB, previousLogDB := model.DB, model.LOG_DB
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			previousRedis, previousBatch := common.RedisEnabled, common.BatchUpdateEnabled
			model.DB, model.LOG_DB = db, db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.RedisEnabled, common.BatchUpdateEnabled = false, false
			t.Cleanup(func() {
				model.DB, model.LOG_DB = previousDB, previousLogDB
				common.SetDatabaseTypes(previousMain, previousLog)
				common.RedisEnabled, common.BatchUpdateEnabled = previousRedis, previousBatch
				assert.NoError(t, connection.Close())
			})
			for _, table := range []any{&model.User{}, &model.TopUp{}, &model.SubscriptionOrder{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.Log{}, &model.PaymentEventInbox{}, &model.PaymentEventAlias{}} {
				require.False(t, db.Migrator().HasTable(table), "use a clean isolated fixture")
				require.NoError(t, db.AutoMigrate(table))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
			}
			require.NoError(t, model.MigratePaymentEventInbox(db), "migration repeats without changing receipts")
			var version string
			versionQuery := "SELECT version()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)
			ctx := context.Background()
			makeEvent := func(id string) model.VerifiedPaymentEvent {
				return model.VerifiedPaymentEvent{Provider: model.PaymentProviderStripe, EventID: "event-" + id, PaymentID: "payment-" + id, OrderNo: "order-" + id, Amount: "100", Currency: "USD", CustomerID: "customer-" + id}
			}
			makeOrder := func(id string, status string) (model.User, model.TopUp, model.VerifiedPaymentEvent) {
				t.Helper()
				user := model.User{Username: "p-user-" + id, AffCode: "p-aff-" + id, Password: "unused", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				event := makeEvent(id)
				order := model.TopUp{UserId: user.Id, Amount: 1, Money: 1, TradeNo: event.OrderNo, PaymentProvider: event.Provider, StripeSessionID: event.PaymentID, Status: status}
				require.NoError(t, db.Create(&order).Error)
				return user, order, event
			}

			t.Run("released order schema upgrades twice while retaining data and trade uniqueness", func(t *testing.T) {
				const table = "payment_event_upgrade_top_ups"
				require.False(t, db.Migrator().HasTable(table))
				require.NoError(t, db.Table(table).AutoMigrate(&paymentLegacyTopUp{}))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
				legacy := paymentLegacyTopUp{UserId: 91, TradeNo: "legacy-paid-order", Amount: 2, Money: 2.5, PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusSuccess}
				require.NoError(t, db.Table(table).Create(&legacy).Error)
				for range 2 {
					require.NoError(t, db.Table(table).AutoMigrate(&model.TopUp{}))
				}
				var restored model.TopUp
				require.NoError(t, db.Table(table).First(&restored, legacy.Id).Error)
				assert.Equal(t, legacy.TradeNo, restored.TradeNo)
				assert.Equal(t, legacy.Status, restored.Status)
				assert.Equal(t, legacy.Money, restored.Money)
				assert.Empty(t, restored.PaymentReceipt)
				assert.Empty(t, restored.VerifiedEventReceipt)
				restored.Id = 0
				require.Error(t, db.Table(table).Create(&restored).Error)
			})

			t.Run("receipt aliases are idempotent and conflicting identity is rejected", func(t *testing.T) {
				event := makeEvent("aliases")
				row, err := model.RecordVerifiedPaymentEvent(ctx, event)
				require.NoError(t, err)
				event.EventID = "other-event-aliases"
				duplicate, err := model.RecordVerifiedPaymentEvent(ctx, event)
				require.NoError(t, err)
				assert.Equal(t, row.ID, duplicate.ID)
				event.Amount = "101"
				_, err = model.RecordVerifiedPaymentEvent(ctx, event)
				require.ErrorIs(t, err, model.ErrPaymentEventReceipt)
				encoded, err := json.Marshal(row)
				require.NoError(t, err)
				assert.NotContains(t, string(encoded), "receipt_hash")
				assert.NotContains(t, string(encoded), "customer-aliases")
				assert.NotContains(t, string(encoded), "lease_owner")
			})

			t.Run("one lease wins and stale completion never replaces a new claim", func(t *testing.T) {
				row, err := model.RecordVerifiedPaymentEvent(ctx, makeEvent("lease"))
				require.NoError(t, err)
				connection.SetMaxOpenConns(4)
				defer connection.SetMaxOpenConns(1)
				var group sync.WaitGroup
				results := make(chan model.PaymentEventInbox, 4)
				for range 4 {
					group.Go(func() {
						claim, ok, _ := model.ClaimPaymentEvent(ctx, row.ID, "manual", row.Version)
						if ok {
							results <- claim
						}
					})
				}
				group.Wait()
				close(results)
				var claims []model.PaymentEventInbox
				for claim := range results {
					claims = append(claims, claim)
				}
				require.Len(t, claims, 1)
				first := claims[0]
				require.NoError(t, db.Model(&model.PaymentEventInbox{}).Where("id = ?", row.ID).Update("lease_until", time.Now().Unix()-1).Error)
				second, ok, err := model.ClaimPaymentEvent(ctx, row.ID, "manual", first.Version)
				require.NoError(t, err)
				require.True(t, ok)
				require.ErrorIs(t, model.FinishPaymentEvent(ctx, first, true, false), model.ErrPaymentEventConflict)
				require.NoError(t, model.FinishPaymentEvent(ctx, second, true, false))
			})

			t.Run("automatic budget and manual review block callback bypass", func(t *testing.T) {
				row, err := model.RecordVerifiedPaymentEvent(ctx, makeEvent("budget"))
				require.NoError(t, err)
				for range model.PaymentEventMaxAttempts {
					require.NoError(t, db.Model(&model.PaymentEventInbox{}).Where("id = ?", row.ID).Update("retry_at", 0).Error)
					claim, ok, err := model.ClaimPaymentEvent(ctx, row.ID, "automatic", -1)
					require.NoError(t, err)
					require.True(t, ok)
					require.NoError(t, model.FinishPaymentEvent(ctx, claim, false, false))
				}
				row, err = model.ReadPaymentEvent(ctx, row.ID)
				require.NoError(t, err)
				require.Equal(t, "manual_review", row.State)
				for _, source := range []string{"automatic", "callback"} {
					_, _, err := model.ClaimPaymentEvent(ctx, row.ID, source, -1)
					require.ErrorIs(t, err, model.ErrPaymentEventConflict)
				}
				claim, ok, err := model.ClaimPaymentEvent(ctx, row.ID, "manual", row.Version)
				require.NoError(t, err)
				require.True(t, ok)
				require.NoError(t, model.FinishPaymentEvent(ctx, claim, true, false))
			})

			t.Run("recovery credits a late paid order once after fulfillment failure", func(t *testing.T) {
				user, order, event := makeOrder("late", common.TopUpStatusExpired)
				injected := errors.New("fixture wallet update failed")
				const hook = "payment_event:wallet_failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(model.User{}) {
						tx.AddError(injected)
					}
				}))
				require.Error(t, AcceptVerifiedPaymentEvent(ctx, event))
				require.NoError(t, db.Callback().Update().Remove(hook))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Zero(t, user.Quota)
				var row model.PaymentEventInbox
				require.NoError(t, db.Where("order_no = ?", order.TradeNo).First(&row).Error)
				require.Equal(t, "pending", row.State)
				require.NoError(t, db.Model(&row).Update("retry_at", 0).Error)
				require.NoError(t, RunPaymentEventRecoveryPass(ctx))
				require.NoError(t, AcceptVerifiedPaymentEvent(ctx, event))
				event.EventID = "late-second-event"
				require.NoError(t, AcceptVerifiedPaymentEvent(ctx, event))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, int(common.QuotaPerUnit), user.Quota)
				require.NoError(t, db.First(&row, row.ID).Error)
				assert.Equal(t, "completed", row.State)
			})

			t.Run("ambiguous post-credit result is recovered from the original receipt", func(t *testing.T) {
				user, _, event := makeOrder("unknown", common.TopUpStatusPending)
				const hook = "payment_event:finish_failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(model.PaymentEventInbox{}) {
						if values, ok := tx.Statement.Dest.(map[string]any); ok && values["state"] == "completed" {
							tx.AddError(errors.New("finish fixture failure"))
						}
					}
				}))
				require.Error(t, AcceptVerifiedPaymentEvent(ctx, event))
				require.NoError(t, db.Callback().Update().Remove(hook))
				require.NoError(t, db.Model(&model.PaymentEventInbox{}).Where("order_no = ?", event.OrderNo).Update("lease_until", time.Now().Unix()-1).Error)
				require.NoError(t, RunPaymentEventRecoveryPass(ctx))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, int(common.QuotaPerUnit), user.Quota)
			})

			t.Run("amount currency and provider mismatch have no money effect", func(t *testing.T) {
				for index, mutate := range []func(*model.VerifiedPaymentEvent){func(e *model.VerifiedPaymentEvent) { e.Amount = "101" }, func(e *model.VerifiedPaymentEvent) { e.Currency = "EUR" }, func(e *model.VerifiedPaymentEvent) { e.Provider = model.PaymentProviderCreem }} {
					user, order, event := makeOrder(fmt.Sprintf("mismatch-%d", index), common.TopUpStatusPending)
					require.NoError(t, db.Model(&order).Updates(map[string]any{"expected_payment_amount": "100", "expected_payment_currency": "USD"}).Error)
					mutate(&event)
					require.ErrorIs(t, AcceptVerifiedPaymentEvent(ctx, event), model.ErrPaymentEventReceipt)
					require.NoError(t, db.First(&user, user.Id).Error)
					assert.Zero(t, user.Quota)
					var row model.PaymentEventInbox
					require.NoError(t, db.Where("order_no = ?", order.TradeNo).First(&row).Error)
					assert.Equal(t, "manual_review", row.State)
				}
			})

			for _, provider := range []string{model.PaymentProviderStripe, model.PaymentProviderCreem, model.PaymentProviderWaffo, model.PaymentProviderEpay, model.PaymentProviderWaffoPancake} {
				t.Run(provider+" late paid receipt settles exactly once", func(t *testing.T) {
					user, order, event := makeOrder("provider-"+provider, common.TopUpStatusFailed)
					event.Provider, event.Amount = provider, "1.25"
					order.PaymentProvider, order.Money = provider, 1.25
					if provider == model.PaymentProviderStripe || provider == model.PaymentProviderCreem {
						event.Amount = "125"
					}
					if provider == model.PaymentProviderCreem {
						order.Amount = int64(common.QuotaPerUnit)
					}
					if provider == model.PaymentProviderEpay {
						event.Currency, event.PaymentMethod = "CNY", "alipay"
					}
					if provider == model.PaymentProviderWaffoPancake {
						event.CustomerID = fmt.Sprintf("new-api-user-%d", user.Id)
					}
					order.ExpectedPaymentAmount, order.ExpectedPaymentCurrency = event.Amount, event.Currency
					require.NoError(t, db.Save(&order).Error)
					require.NoError(t, AcceptVerifiedPaymentEvent(ctx, event))
					event.EventID += "-alias"
					require.NoError(t, AcceptVerifiedPaymentEvent(ctx, event))
					require.NoError(t, db.First(&user, user.Id).Error)
					credited := int(common.QuotaPerUnit)
					if provider == model.PaymentProviderStripe {
						credited = int(1.25 * common.QuotaPerUnit)
					}
					assert.Equal(t, credited, user.Quota)
					require.NoError(t, db.First(&order, order.Id).Error)
					assert.Equal(t, common.TopUpStatusSuccess, order.Status)
					assert.NotEmpty(t, order.VerifiedEventReceipt)
					if provider == model.PaymentProviderEpay {
						assert.Equal(t, event.PaymentMethod, order.PaymentMethod)
					}
				})
				if provider == model.PaymentProviderWaffo {
					continue // This gateway has no subscription checkout in the application.
				}
				t.Run(provider+" subscription receipt assigns once without wallet credit", func(t *testing.T) {
					user := model.User{Username: "subscription-" + provider, AffCode: "sub-aff-" + provider, Password: "unused", Status: common.UserStatusEnabled}
					require.NoError(t, db.Create(&user).Error)
					plan := model.SubscriptionPlan{Title: "Fixture " + provider, PriceAmount: 1, Currency: "USD", DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, TotalAmount: 1000, QuotaResetPeriod: model.SubscriptionResetNever, Enabled: true}
					require.NoError(t, db.Create(&plan).Error)
					event := makeEvent("subscription-" + provider)
					event.Provider = provider
					if provider != model.PaymentProviderStripe && provider != model.PaymentProviderCreem {
						event.Amount = "1"
					}
					if provider == model.PaymentProviderEpay {
						event.Currency, event.PaymentMethod = "CNY", "alipay"
					}
					if provider == model.PaymentProviderWaffoPancake {
						event.CustomerID = fmt.Sprintf("new-api-user-%d", user.Id)
					}
					order := model.SubscriptionOrder{UserId: user.Id, PlanId: plan.Id, TradeNo: event.OrderNo, Money: 1, PaymentProvider: provider, PaymentMethod: provider, ExpectedPaymentAmount: event.Amount, ExpectedPaymentCurrency: event.Currency, Status: common.TopUpStatusExpired}
					require.NoError(t, db.Create(&order).Error)
					require.NoError(t, AcceptVerifiedPaymentEvent(ctx, event))
					event.EventID += "-alias"
					require.NoError(t, AcceptVerifiedPaymentEvent(ctx, event))
					var count int64
					require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ?", user.Id).Count(&count).Error)
					assert.EqualValues(t, 1, count)
					require.NoError(t, db.First(&user, user.Id).Error)
					assert.Zero(t, user.Quota)
					var shadow model.TopUp
					require.NoError(t, db.Where("trade_no = ?", order.TradeNo).First(&shadow).Error)
					assert.Equal(t, provider, shadow.PaymentProvider)
					assert.Equal(t, event.Amount, shadow.ExpectedPaymentAmount)
					assert.Equal(t, event.Currency, shadow.ExpectedPaymentCurrency)
					assert.NotEmpty(t, shadow.VerifiedEventReceipt)
					assert.Equal(t, "0", shadow.RefundedPaymentAmount)
				})
			}

			t.Run("pancake wrong buyer identity remains unreconciled with no credit", func(t *testing.T) {
				user, order, event := makeOrder("wrong-pancake-buyer", common.TopUpStatusPending)
				order.PaymentProvider, order.ExpectedPaymentAmount, order.ExpectedPaymentCurrency = model.PaymentProviderWaffoPancake, "1", "USD"
				require.NoError(t, db.Save(&order).Error)
				event.Provider, event.Amount, event.CustomerID = order.PaymentProvider, "1", "new-api-user-0"
				require.ErrorIs(t, AcceptVerifiedPaymentEvent(ctx, event), model.ErrPaymentEventReceipt)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Zero(t, user.Quota)
				var row model.PaymentEventInbox
				require.NoError(t, db.Where("order_no = ?", order.TradeNo).First(&row).Error)
				assert.Equal(t, "manual_review", row.State)
			})

			t.Run("database reopen recovers a persisted expired lease without another credit", func(t *testing.T) {
				user, _, event := makeOrder("restart", common.TopUpStatusPending)
				row, err := model.RecordVerifiedPaymentEvent(ctx, event)
				require.NoError(t, err)
				claim, ok, err := model.ClaimPaymentEvent(ctx, row.ID, "callback", -1)
				require.NoError(t, err)
				require.True(t, ok)
				// Financial COMMIT succeeds but the process ends before the inbox ack.
				require.NoError(t, fulfillPaymentEvent(ctx, event))
				require.NoError(t, db.Model(&claim).Update("lease_until", time.Now().Unix()-1).Error)
				require.NoError(t, connection.Close())
				db, err = gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "payment_event_test_"}})
				require.NoError(t, err)
				connection, err = db.DB()
				require.NoError(t, err)
				connection.SetMaxOpenConns(1)
				model.DB, model.LOG_DB = db, db
				require.NoError(t, RunPaymentEventRecoveryPass(ctx))
				require.NoError(t, RunPaymentEventRecoveryPass(ctx))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, int(common.QuotaPerUnit), user.Quota)
				persisted, err := model.ReadPaymentEvent(ctx, row.ID)
				require.NoError(t, err)
				assert.Equal(t, "completed", persisted.State)
			})
		})
	}
}

func TestPaymentEventReplayCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, ReplayPaymentEvent(ctx, 1, true, 1), context.Canceled)
}
