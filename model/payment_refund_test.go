package model

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strconv"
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

func TestPaymentRefundDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open("file:refund_matrix?mode=memory&cache=shared")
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
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "refund_matrix_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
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
				assert.NoError(t, connection.Close())
			})
			tables := append([]any{&User{}, &TopUp{}, &SubscriptionOrder{}, &SubscriptionPlan{}, &UserSubscription{}, &Subsite{}, &SubsiteAuditLog{}, &InvoiceSource{}}, PaymentRefundMigrationModels()...)
			for _, table := range tables {
				require.False(t, db.Migrator().HasTable(table))
				require.NoError(t, db.AutoMigrate(table))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
			}
			ctx := context.Background()
			root := User{Username: "refund-root", AffCode: "refund-root", Password: "unused", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&root).Error)
			cfg, err := ReadPaymentRefundConfig(ctx)
			require.NoError(t, err)
			cfg.StripeEnabled, cfg.EpayEnabled, cfg.AllowUserRefund, cfg.AllowSubsiteRefund = true, true, true, true
			require.NoError(t, db.Save(&cfg).Error)
			counter := 0
			fixture := func() (User, TopUp, PaymentRefundCreateInput) {
				counter++
				id := strconv.Itoa(counter)
				user := User{Username: "refund-user-" + id, AffCode: "refund-user-" + id, Password: "unused", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 500000}
				require.NoError(t, db.Create(&user).Error)
				event := VerifiedPaymentEvent{Provider: PaymentProviderStripe, EventID: "event-" + id, PaymentID: "cs_private_" + id, OrderNo: "order-" + id, Amount: "10000", Currency: "USD"}
				raw, err := common.Marshal(event)
				require.NoError(t, err)
				order := TopUp{UserId: user.Id, Amount: 1, Money: 1, TradeNo: event.OrderNo, PaymentProvider: event.Provider, StripeSessionID: event.PaymentID, Status: common.TopUpStatusSuccess, VerifiedEventReceipt: string(raw), RefundedPaymentAmount: "0", RefundProviderBinding: "fixture-private-binding"}
				require.NoError(t, db.Create(&order).Error)
				input := PaymentRefundCreateInput{ActorID: root.Id, SourceKind: "topup", SourceID: strconv.Itoa(order.Id), Amount: "2500", Reason: "Fixture refund", IdempotencyKey: fmt.Sprintf("fixture-refund-%016d", counter), Deduct: true, ProviderBinding: order.RefundProviderBinding}
				return user, order, input
			}
			finish := func(row PaymentRefund, state string) PaymentRefund {
				claim, err := ClaimPaymentRefundExecution(ctx, row.ID, row.Version, root.Id, "fixture-private-binding", false)
				require.NoError(t, err)
				result, err := FinishPaymentRefundAttempt(ctx, claim, PaymentRefundProviderReceipt{Status: state, RefundID: "refund-" + strconv.Itoa(row.ID), PaymentID: claim.PaymentID, AttemptKey: claim.AttemptKey, Amount: claim.Amount, Currency: claim.Currency})
				require.NoError(t, err)
				return result
			}
			t.Run("partial quota hold exact replay and cumulative ceiling", func(t *testing.T) {
				user, order, input := fixture()
				row, replay, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.False(t, replay)
				assert.Equal(t, 125000, row.ReservedQuota)
				assert.Equal(t, "25", row.DisplayAmount)
				again, replay, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.True(t, replay)
				assert.Equal(t, row.ID, again.ID)
				mutated := input
				mutated.Amount = "2501"
				_, _, err = CreatePaymentRefund(ctx, mutated)
				require.ErrorIs(t, err, ErrPaymentRefundConflict)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 375000, user.Quota)
				finish(row, PaymentRefundCompleted)
				require.NoError(t, db.First(&order, order.Id).Error)
				assert.Equal(t, "2500", order.RefundedPaymentAmount)
				input.IdempotencyKey += "-2"
				input.Amount = "7500"
				second, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.Equal(t, 375000, second.ReservedQuota)
				finish(second, PaymentRefundCompleted)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Zero(t, user.Quota)
				input.IdempotencyKey += "-3"
				input.Amount = "1"
				_, _, err = CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrPaymentRefundUnavailable)
			})
			t.Run("cancel and reject release once and enforce ownership", func(t *testing.T) {
				user, _, input := fixture()
				input.ActorID = user.Id
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				_, _, other := fixture()
				_, err = CancelPaymentRefund(ctx, row.ID, row.Version, other.ActorID+10000, 0)
				require.ErrorIs(t, err, ErrSubsiteForbidden)
				cancelled, err := CancelPaymentRefund(ctx, row.ID, row.Version, user.Id, 0)
				require.NoError(t, err)
				assert.Equal(t, PaymentRefundCancelled, cancelled.State)
				_, err = CancelPaymentRefund(ctx, row.ID, row.Version, user.Id, 0)
				require.ErrorIs(t, err, ErrPaymentRefundConflict)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 500000, user.Quota)
				input.IdempotencyKey += "reject"
				row, _, err = CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				row, err = RejectPaymentRefund(ctx, row.ID, row.Version, root.Id, "Fixture rejected")
				require.NoError(t, err)
				assert.Equal(t, PaymentRefundRejected, row.State)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 500000, user.Quota)
			})
			t.Run("unknown preserves hold wrong receipt and stale lease have zero effect", func(t *testing.T) {
				user, order, input := fixture()
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				first, err := ClaimPaymentRefundExecution(ctx, row.ID, row.Version, root.Id, input.ProviderBinding, false)
				require.NoError(t, err)
				receipt := PaymentRefundProviderReceipt{Status: PaymentRefundCompleted, RefundID: "fixture-refund", PaymentID: first.PaymentID, AttemptKey: first.AttemptKey, Amount: "1", Currency: first.Currency}
				_, err = FinishPaymentRefundAttempt(ctx, first, receipt)
				require.ErrorIs(t, err, ErrPaymentRefundConflict)
				mutated := first
				mutated.Amount = "1"
				_, err = FinishPaymentRefundAttempt(ctx, mutated, receipt)
				require.ErrorIs(t, err, ErrPaymentRefundConflict)
				receipt.Status, receipt.Amount = PaymentRefundUnknown, first.Amount
				unknown, err := FinishPaymentRefundAttempt(ctx, first, receipt)
				require.NoError(t, err)
				_, err = ClaimPaymentRefundExecution(ctx, unknown.ID, unknown.Version, root.Id, input.ProviderBinding, false)
				require.ErrorIs(t, err, ErrPaymentRefundConflict)
				second, err := ClaimPaymentRefundExecution(ctx, unknown.ID, unknown.Version, root.Id, input.ProviderBinding, true)
				require.NoError(t, err)
				receipt.Status = PaymentRefundCompleted
				_, err = FinishPaymentRefundAttempt(ctx, first, receipt)
				require.ErrorIs(t, err, ErrPaymentRefundConflict)
				_, err = FinishPaymentRefundAttempt(ctx, second, receipt)
				require.NoError(t, err)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 375000, user.Quota)
				require.NoError(t, db.First(&order, order.Id).Error)
				assert.Equal(t, "2500", order.RefundedPaymentAmount)
			})
			t.Run("provider failure restores hold even after customer soft deletion", func(t *testing.T) {
				user, _, input := fixture()
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				require.NoError(t, db.Delete(&user).Error)
				failed := finish(row, PaymentRefundFailed)
				assert.Equal(t, PaymentRefundFailed, failed.State)
				require.NoError(t, db.Unscoped().First(&user, user.Id).Error)
				assert.Equal(t, 500000, user.Quota)
			})
			t.Run("invoice reservations and refunds exclude each other", func(t *testing.T) {
				_, order, input := fixture()
				reservation := InvoiceSource{ID: "topup:" + strconv.Itoa(order.Id), UserID: order.UserId, ActiveInvoiceID: 123}
				require.NoError(t, db.Create(&reservation).Error)
				_, _, err := CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrInvoiceConflict)
				require.NoError(t, db.Model(&reservation).Update("active_invoice_id", 0).Error)
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				active, err := HasActivePaymentRefundTx(db, "topup", order.Id)
				require.NoError(t, err)
				assert.True(t, active)
				_, err = CancelPaymentRefund(ctx, row.ID, row.Version, root.Id, 0)
				require.NoError(t, err)
			})
			t.Run("forced shortfall and skipped deduction do not double deduct later partials", func(t *testing.T) {
				user, _, input := fixture()
				require.NoError(t, db.Model(&user).Update("quota", 50000).Error)
				_, _, err := CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrPaymentRefundUnavailable)
				input.Force = true
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.Equal(t, 50000, row.ReservedQuota)
				assert.Equal(t, 125000, row.HandledQuota)
				finish(row, PaymentRefundCompleted)
				input.IdempotencyKey += "-skip"
				input.Deduct = false
				row, _, err = CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.Zero(t, row.ReservedQuota)
				assert.Equal(t, 125000, row.HandledQuota)
				finish(row, PaymentRefundCompleted)
				input.IdempotencyKey += "-last"
				input.Amount = "5000"
				input.Deduct = true
				require.NoError(t, db.Model(&user).Update("quota", 500000).Error)
				row, _, err = CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.Equal(t, 250000, row.ReservedQuota)
			})
			t.Run("unverified historical and changed merchant sources remain closed", func(t *testing.T) {
				_, order, input := fixture()
				input.ProviderBinding = "other-merchant"
				_, _, err := CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrPaymentRefundUnavailable)
				input.ProviderBinding = order.RefundProviderBinding
				require.NoError(t, db.Model(&order).Update("refunded_payment_amount", "").Error)
				_, _, err = CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrPaymentRefundUnavailable)
				require.NoError(t, db.Model(&order).Updates(map[string]any{"refunded_payment_amount": "0", "verified_event_receipt": ""}).Error)
				_, _, err = CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrPaymentRefundUnavailable)
			})
			t.Run("tenant owner acts as owner with immutable customer scope", func(t *testing.T) {
				user, _, input := fixture()
				owner := User{Username: "refund-owner", AffCode: "refund-owner", Password: "unused", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&owner).Error)
				site := Subsite{OwnerUserID: owner.Id, SiteName: "refund-site", Status: SubsiteActive}
				require.NoError(t, db.Create(&site).Error)
				require.NoError(t, db.Model(&user).Update("subsite_id", site.ID).Error)
				input.ActorID, input.SubsiteID = owner.Id, site.ID
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.Equal(t, owner.Id, row.RequestedBy)
				assert.Equal(t, user.Id, row.UserID)
				assert.Equal(t, site.ID, row.SubsiteID)
				_, err = CancelPaymentRefund(ctx, row.ID, row.Version, root.Id, site.ID)
				require.ErrorIs(t, err, ErrSubsiteForbidden)
				_, err = CancelPaymentRefund(ctx, row.ID, row.Version, owner.Id, site.ID)
				require.NoError(t, err)
				input.IdempotencyKey += "-role"
				require.NoError(t, db.Model(&user).Update("role", common.RoleAdminUser).Error)
				_, _, err = CreatePaymentRefund(ctx, input)
				require.ErrorIs(t, err, ErrPaymentRefundUnavailable)
			})
			t.Run("subscription uses original object and real end time hold", func(t *testing.T) {
				user, topup, input := fixture()
				now := time.Now().Unix()
				sub := UserSubscription{UserId: user.Id, StartTime: now - 100, EndTime: now + 3600, Status: "active"}
				require.NoError(t, db.Create(&sub).Error)
				order := SubscriptionOrder{UserId: user.Id, TradeNo: topup.TradeNo, Status: topup.Status, PaymentProvider: topup.PaymentProvider, VerifiedEventReceipt: topup.VerifiedEventReceipt, RefundProviderBinding: topup.RefundProviderBinding, UserSubscriptionID: sub.Id, PurchasedDurationSeconds: 3600}
				require.NoError(t, db.Create(&order).Error)
				input.SourceKind, input.SourceID = "subscription", strconv.Itoa(order.Id)
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				assert.Equal(t, int64(900), row.ReservedSeconds)
				assert.Zero(t, row.ReservedQuota)
				require.NoError(t, db.First(&sub, sub.Id).Error)
				assert.Equal(t, now+2700, sub.EndTime)
				assert.Equal(t, row.ID, sub.RefundHoldID)
				_, err = CancelPaymentRefund(ctx, row.ID, row.Version, root.Id, 0)
				require.NoError(t, err)
				require.NoError(t, db.First(&sub, sub.Id).Error)
				assert.Equal(t, now+3600, sub.EndTime)
				assert.Zero(t, sub.RefundHoldID)
				source, err := PaymentRefundSourceTx(db, "topup", strconv.Itoa(topup.Id))
				require.NoError(t, err)
				assert.False(t, source.RefundSupported)
				input.IdempotencyKey += "-finish"
				input.Amount = "10000"
				row, _, err = CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				finish(row, PaymentRefundCompleted)
				require.NoError(t, db.First(&sub, sub.Id).Error)
				assert.Equal(t, "cancelled", sub.Status)
				assert.Zero(t, sub.RefundHoldID)
			})
			t.Run("transaction failure keeps source hold and receipt consistent", func(t *testing.T) {
				user, order, input := fixture()
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				claim, err := ClaimPaymentRefundExecution(ctx, row.ID, row.Version, root.Id, input.ProviderBinding, false)
				require.NoError(t, err)
				const hook = "refund_fixture:finish_failure"
				require.NoError(t, db.Callback().Update().Before("gorm:update").Register(hook, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(TopUp{}) {
						tx.AddError(fmt.Errorf("injected refund persistence failure"))
					}
				}))
				receipt := PaymentRefundProviderReceipt{Status: PaymentRefundCompleted, RefundID: "committed-external-fixture", PaymentID: claim.PaymentID, AttemptKey: claim.AttemptKey, Amount: claim.Amount, Currency: claim.Currency}
				_, err = FinishPaymentRefundAttempt(ctx, claim, receipt)
				require.Error(t, err)
				require.NoError(t, db.Callback().Update().Remove(hook))
				require.NoError(t, db.First(&order, order.Id).Error)
				assert.Equal(t, "0", order.RefundedPaymentAmount)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 375000, user.Quota)
				_, err = FinishPaymentRefundAttempt(ctx, claim, receipt)
				require.NoError(t, err)
				require.NoError(t, db.First(&order, order.Id).Error)
				assert.Equal(t, "2500", order.RefundedPaymentAmount)
			})
			t.Run("only one concurrent source hold wins", func(t *testing.T) {
				user, _, input := fixture()
				connection.SetMaxOpenConns(4)
				defer connection.SetMaxOpenConns(1)
				var group sync.WaitGroup
				var lock sync.Mutex
				wins := 0
				for i := 0; i < 4; i++ {
					candidate := input
					candidate.IdempotencyKey += strconv.Itoa(i)
					group.Go(func() {
						_, _, err := CreatePaymentRefund(ctx, candidate)
						if err == nil {
							lock.Lock()
							wins++
							lock.Unlock()
						}
					})
				}
				group.Wait()
				assert.Equal(t, 1, wins)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 375000, user.Quota)
			})
			t.Run("safe projection excludes payment identifiers and credentials", func(t *testing.T) {
				_, _, input := fixture()
				row, _, err := CreatePaymentRefund(ctx, input)
				require.NoError(t, err)
				raw, err := common.Marshal(row)
				require.NoError(t, err)
				for _, secret := range []string{input.ProviderBinding, "cs_private_", "attempt_key", "source_receipt", "provider_refund_id"} {
					assert.NotContains(t, string(raw), secret)
				}
			})
		})
	}
}
