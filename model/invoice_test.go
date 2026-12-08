package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestInvoiceDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "invoice_port_test_"}})
			require.NoError(t, err)
			sql, err := db.DB()
			require.NoError(t, err)
			sql.SetMaxOpenConns(1)
			previous := DB
			previousRedis := common.RedisEnabled
			previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
			DB = db
			common.RedisEnabled = false
			dbType := common.DatabaseTypeSQLite
			if dialect == "mysql" {
				dbType = common.DatabaseTypeMySQL
			} else if dialect == "postgres" {
				dbType = common.DatabaseTypePostgreSQL
			}
			common.SetDatabaseTypes(dbType, dbType)
			t.Cleanup(func() {
				DB = previous
				common.RedisEnabled = previousRedis
				common.SetDatabaseTypes(previousMain, previousLog)
				assert.NoError(t, sql.Close())
			})
			tables := append([]any{&User{}, &TopUp{}, &Redemption{}, &SubscriptionOrder{}, &PaymentRefundSourceLock{}}, InvoiceMigrationModels()...)
			for _, table := range tables {
				require.False(t, db.Migrator().HasTable(table))
				require.NoError(t, db.AutoMigrate(table))
				t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(table)) })
			}
			for _, table := range InvoiceMigrationModels() {
				require.NoError(t, db.AutoMigrate(table))
			}
			cfg, err := ReadInvoiceConfig(context.Background())
			require.NoError(t, err)
			cfg.Enabled = true
			cfg.APIBaseURL = "https://invoice.example"
			require.NoError(t, db.Save(&cfg).Error)
			counter := 0
			fixture := func() (User, Redemption) {
				counter++
				user := User{Username: fmt.Sprintf("invoice%d", counter), AffCode: fmt.Sprintf("invoice%d", counter), Password: "unused", Status: common.UserStatusEnabled, Quota: 4000000}
				require.NoError(t, db.Create(&user).Error)
				code := Redemption{Key: fmt.Sprintf("%032d", counter), Name: "invoice fixture", Status: common.RedemptionCodeStatusUsed, Quota: 500000, UsedUserId: user.Id, RedeemedTime: 1, InvoiceSourceType: "balance", InvoiceAmountCNY: "100.00"}
				require.NoError(t, db.Create(&code).Error)
				return user, code
			}
			create := func(user User, code Redemption, key string) (InvoiceRequest, bool, error) {
				return CreateInvoiceRequest(context.Background(), InvoiceCreateInput{Request: InvoiceRequest{InvoiceNo: "INV-" + key, UserID: user.Id, IdempotencyKey: key, PayloadHash: key, BuyerName: "Fixture"}, SourceIDs: []string{fmt.Sprintf("redeem:%d", code.Id)}, ConfigVersion: cfg.Version, UserFeeRate: decimal.NewFromInt(1)})
			}
			t.Run("fee sources and replay share one durable receipt", func(t *testing.T) {
				user, code := fixture()
				row, replay, err := create(user, code, "first")
				require.NoError(t, err)
				assert.False(t, replay)
				assert.Equal(t, 500000, row.FeeQuota)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 3500000, user.Quota)
				again, replay, err := create(user, code, "first")
				require.NoError(t, err)
				assert.True(t, replay)
				assert.Equal(t, row.ID, again.ID)
				_, _, err = create(user, code, "second")
				require.ErrorIs(t, err, ErrInvoiceConflict)
				var count int64
				require.NoError(t, db.Model(&InvoiceFeeEntry{}).Where("invoice_id = ?", row.ID).Count(&count).Error)
				assert.EqualValues(t, 1, count)
				_, err = RejectInvoice(context.Background(), row.ID, row.Version, user.Id, "Rejected fixture", false)
				require.NoError(t, err)
				_, err = RejectInvoice(context.Background(), row.ID, row.Version, user.Id, "Rejected fixture", false)
				require.ErrorIs(t, err, ErrInvoiceConflict)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 4000000, user.Quota)
				_, _, err = create(user, code, "third")
				require.NoError(t, err)
			})
			t.Run("snapshot failure rolls back debit and source claim", func(t *testing.T) {
				user, code := fixture()
				injected := errors.New("snapshot failed")
				name := "invoice_fixture:fail_snapshot"
				require.NoError(t, db.Callback().Create().Before("gorm:create").Register(name, func(tx *gorm.DB) {
					if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(InvoiceRequestSource{}) {
						tx.AddError(injected)
					}
				}))
				_, _, err := create(user, code, "failure")
				require.ErrorIs(t, err, injected)
				require.NoError(t, db.Callback().Create().Remove(name))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 4000000, user.Quota)
				var count int64
				require.NoError(t, db.Model(&InvoiceSource{}).Where("id = ?", fmt.Sprintf("redeem:%d", code.Id)).Count(&count).Error)
				assert.Zero(t, count)
				_, _, err = create(user, code, "failure")
				require.NoError(t, err)
			})
			t.Run("unknown submission retains source and never resubmits", func(t *testing.T) {
				user, code := fixture()
				row, _, err := create(user, code, "unknown")
				require.NoError(t, err)
				_, err = ClaimInvoiceSubmission(context.Background(), row.ID, row.Version, user.Id, cfg.APIBaseURL, cfg.Version-1, "fixture-sealed")
				require.ErrorIs(t, err, ErrInvoiceConflict)
				row, err = ClaimInvoiceSubmission(context.Background(), row.ID, row.Version, user.Id, cfg.APIBaseURL, cfg.Version, "fixture-sealed")
				require.NoError(t, err)
				require.NoError(t, InvoiceSubmissionFailed(context.Background(), row.ID, row.Version, false))
				latest, err := GetInvoice(context.Background(), row.ID, user.Id)
				require.NoError(t, err)
				assert.Equal(t, InvoiceUnknown, latest.Status)
				_, err = ClaimInvoiceSubmission(context.Background(), latest.ID, latest.Version, user.Id, cfg.APIBaseURL, cfg.Version, "fixture-sealed")
				require.ErrorIs(t, err, ErrInvoiceConflict)
				_, _, err = create(user, code, "unknown-other")
				require.ErrorIs(t, err, ErrInvoiceConflict)
			})
			t.Run("webhook sequence terminal refund and source release are atomic", func(t *testing.T) {
				user, code := fixture()
				row, _, err := create(user, code, "webhook")
				require.NoError(t, err)
				row, err = ClaimInvoiceSubmission(context.Background(), row.ID, row.Version, user.Id, cfg.APIBaseURL, cfg.Version, "fixture-sealed")
				require.NoError(t, err)
				input := InvoiceSnapshotUpdate{InvoiceNo: row.InvoiceNo, UpstreamID: "upstream-fixture", Status: InvoiceCompleted, Downloadable: true, EventID: "event-complete", Sequence: 10}
				row, err = ApplyInvoiceSnapshot(context.Background(), input)
				require.NoError(t, err)
				assert.Equal(t, InvoiceCompleted, row.Status)
				input.Status = InvoiceQueued
				input.EventID = "event-stale"
				input.Sequence = 9
				row, err = ApplyInvoiceSnapshot(context.Background(), input)
				require.NoError(t, err)
				assert.Equal(t, InvoiceCompleted, row.Status)
				input.EventID = "event-red"
				input.Sequence = 11
				input.RedFlushStatus = "COMPLETED"
				row, err = ApplyInvoiceSnapshot(context.Background(), input)
				require.NoError(t, err)
				assert.True(t, row.FeeRefunded)
				assert.False(t, row.Downloadable)
				_, err = ApplyInvoiceSnapshot(context.Background(), input)
				require.NoError(t, err)
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, 4000000, user.Quota)
				var count int64
				require.NoError(t, db.Model(&InvoiceFeeEntry{}).Where("invoice_id = ? AND operation = ?", row.ID, "refund").Count(&count).Error)
				assert.EqualValues(t, 1, count)
			})
			t.Run("provenance excludes admin crypto payment shadow and tenants", func(t *testing.T) {
				user, code := fixture()
				for _, kind := range []string{"admin_balance", "payment_balance", "invoice_fee", "invoice_fee_refund"} {
					code.InvoiceSourceType = kind
					source := resolveInvoiceRedemption(code, cfg)
					assert.False(t, source.Eligible)
				}
				code.InvoiceSourceType = "balance"
				code.InvoiceSourceRef = "crypto_deposit:abc"
				assert.False(t, resolveInvoiceRedemption(code, cfg).Eligible)
				topup := TopUp{RefundedPaymentAmount: "0", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, PaymentReceipt: `{"session_id":"cs_fixture","amount_total":10000,"currency":"CNY"}`}
				assert.True(t, resolveInvoiceTopup(topup).Eligible)
				topup.PaymentReceipt = `{"session_id":"cs_fixture","amount_total":10000,"currency":"USD"}`
				assert.False(t, resolveInvoiceTopup(topup).Eligible)
				require.NoError(t, db.Model(&user).Update("subsite_id", 7).Error)
				_, err := ReadInvoiceSources(context.Background(), user.Id, cfg, nil)
				require.ErrorIs(t, err, ErrInvoiceDisabled)
			})
			t.Run("refund guard rejects active invoice and next invoice uses net cash", func(t *testing.T) {
				user, _ := fixture()
				topup := TopUp{UserId: user.Id, TradeNo: "invoice-refund-fixture", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, PaymentReceipt: `{"session_id":"cs_fixture","amount_total":10000,"currency":"CNY"}`, RefundedPaymentAmount: "0"}
				require.NoError(t, db.Create(&topup).Error)
				createTopup := func(key string) (InvoiceRequest, error) {
					row, _, err := CreateInvoiceRequest(context.Background(), InvoiceCreateInput{Request: InvoiceRequest{InvoiceNo: "INV-" + key, UserID: user.Id, IdempotencyKey: key, PayloadHash: key}, SourceIDs: []string{fmt.Sprintf("topup:%d", topup.Id)}, ConfigVersion: cfg.Version, UserFeeRate: decimal.NewFromInt(1)})
					return row, err
				}
				row, err := createTopup("before-refund")
				require.NoError(t, err)
				assert.Equal(t, "100.00", row.InvoiceAmountCNY)
				refund := func(amount string) error {
					return db.Transaction(func(tx *gorm.DB) error {
						if err := InvoiceSourceRefundGuardTx(tx, user.Id, "topup", topup.Id); err != nil {
							return err
						}
						return tx.Model(&TopUp{}).Where("id = ?", topup.Id).Update("refunded_payment_amount", amount).Error
					})
				}
				require.ErrorIs(t, refund("2000"), ErrInvoiceConflict)
				require.NoError(t, db.First(&topup, topup.Id).Error)
				assert.Equal(t, "0", topup.RefundedPaymentAmount)
				_, err = RejectInvoice(context.Background(), row.ID, row.Version, user.Id, "Refund requested", true)
				require.NoError(t, err)
				require.NoError(t, refund("2000"))
				row, err = createTopup("after-refund")
				require.NoError(t, err)
				assert.Equal(t, "80.00", row.InvoiceAmountCNY)
				require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
					return InvoiceSourceRefundGuardTx(tx, user.Id, "topup", -1)
				}), ErrInvoiceInput)
			})
			t.Run("refund evidence is mandatory and bounded", func(t *testing.T) {
				topup := TopUp{Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, PaymentReceipt: `{"session_id":"cs_fixture","amount_total":10000,"currency":"CNY"}`}
				for _, amount := range []string{"", "-1", "10001", "1e2147483647", "broken"} {
					topup.RefundedPaymentAmount = amount
					assert.False(t, resolveInvoiceTopup(topup).Eligible, amount)
				}
				topup.RefundedPaymentAmount = "2500"
				source := resolveInvoiceTopup(topup)
				assert.True(t, source.Eligible)
				assert.Equal(t, "75.00", source.AmountCNY)
				topup.PaymentReceipt = ""
				topup.ExpectedPaymentAmount, topup.ExpectedPaymentCurrency = "100", "CNY"
				assert.False(t, resolveInvoiceTopup(topup).Eligible)
			})
			t.Run("refund hold blocks invoice and subscription shadow is not another source", func(t *testing.T) {
				user, code := fixture()
				key := fmt.Sprintf("redeem:%d", code.Id)
				hold := PaymentRefundSourceLock{SourceKey: key, ActiveRefundID: 42}
				require.NoError(t, db.Create(&hold).Error)
				_, _, err := create(user, code, "refund-hold")
				require.ErrorIs(t, err, ErrInvoiceConflict)
				page, err := ReadInvoiceSourcesPage(context.Background(), user.Id, cfg, InvoiceSourceCursor{})
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				assert.False(t, page.Items[0].Eligible)
				assert.Contains(t, page.Items[0].Reason, "active refund")
				require.NoError(t, db.Model(&hold).Update("active_refund_id", 0).Error)
				_, _, err = create(user, code, "after-refund-hold")
				require.NoError(t, err)
				topup := TopUp{UserId: user.Id, TradeNo: "invoice-subscription-shadow", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, PaymentReceipt: `{"session_id":"cs_fixture","amount_total":10000,"currency":"CNY"}`, RefundedPaymentAmount: "0"}
				require.NoError(t, db.Create(&topup).Error)
				require.NoError(t, db.Create(&SubscriptionOrder{UserId: user.Id, TradeNo: topup.TradeNo, Status: common.TopUpStatusSuccess}).Error)
				sources, err := ReadInvoiceSources(context.Background(), user.Id, cfg, []string{fmt.Sprintf("topup:%d", topup.Id)})
				require.NoError(t, err)
				require.Len(t, sources, 1)
				assert.False(t, sources[0].Eligible)
				assert.Contains(t, sources[0].Reason, "Subscription shadow")
			})
			t.Run("source cursors retain access to older funding", func(t *testing.T) {
				user, _ := fixture()
				codes := make([]Redemption, 100)
				for i := range codes {
					codes[i] = Redemption{Key: fmt.Sprintf("page%010d%018d", user.Id, i), Name: "older source fixture", Status: common.RedemptionCodeStatusUsed, Quota: 500000, UsedUserId: user.Id, RedeemedTime: 1, InvoiceSourceType: "balance", InvoiceAmountCNY: "1.00"}
				}
				require.NoError(t, db.CreateInBatches(codes, 50).Error)
				page, err := ReadInvoiceSourcesPage(context.Background(), user.Id, cfg, InvoiceSourceCursor{})
				require.NoError(t, err)
				require.Len(t, page.Items, 100)
				assert.Equal(t, -1, page.NextTopup)
				require.Positive(t, page.NextRedeem)
				older, err := ReadInvoiceSourcesPage(context.Background(), user.Id, cfg, InvoiceSourceCursor{TopupBefore: page.NextTopup, RedeemBefore: page.NextRedeem})
				require.NoError(t, err)
				require.Len(t, older.Items, 1)
				assert.Equal(t, -1, older.NextRedeem)
				assert.Less(t, older.Items[0].SourceID, page.Items[len(page.Items)-1].SourceID)
			})
			t.Run("concurrent refund completes before application captures its net source", func(t *testing.T) {
				if dialect != "sqlite" {
					sql.SetMaxOpenConns(3)
					defer sql.SetMaxOpenConns(1)
				}
				user, _ := fixture()
				topup := TopUp{UserId: user.Id, TradeNo: "invoice-concurrent-refund", Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe, PaymentReceipt: `{"session_id":"cs_fixture","amount_total":10000,"currency":"CNY"}`, RefundedPaymentAmount: "0"}
				require.NoError(t, db.Create(&topup).Error)
				tx := db.Begin()
				require.NoError(t, tx.Error)
				defer tx.Rollback()
				require.NoError(t, InvoiceSourceRefundGuardTx(tx, user.Id, "topup", topup.Id))
				type outcome struct {
					row InvoiceRequest
					err error
				}
				result := make(chan outcome, 1)
				go func() {
					row, _, err := CreateInvoiceRequest(context.Background(), InvoiceCreateInput{Request: InvoiceRequest{InvoiceNo: "INV-concurrent-net-source", UserID: user.Id, IdempotencyKey: "concurrent-net-source", PayloadHash: "concurrent-net-source"}, SourceIDs: []string{fmt.Sprintf("topup:%d", topup.Id)}, ConfigVersion: cfg.Version, UserFeeRate: decimal.NewFromInt(1)})
					result <- outcome{row, err}
				}()
				select {
				case <-result:
					t.Fatal("invoice did not wait for the in-flight refund transaction")
				case <-time.After(50 * time.Millisecond):
				}
				require.NoError(t, tx.Model(&topup).Update("refunded_payment_amount", "2000").Error)
				require.NoError(t, tx.Commit().Error)
				select {
				case finished := <-result:
					require.NoError(t, finished.err)
					assert.Equal(t, "80.00", finished.row.InvoiceAmountCNY)
					assert.Equal(t, 400000, finished.row.FeeQuota)
				case <-time.After(10 * time.Second):
					t.Fatal("invoice did not resume after the refund committed")
				}
			})
			t.Run("merged face value respects the issuer maximum even with zero fee", func(t *testing.T) {
				user, first := fixture()
				require.NoError(t, db.Model(&first).Update("invoice_amount_cny", "6000000000").Error)
				second := Redemption{Key: fmt.Sprintf("maximum%025d", user.Id), Name: "maximum fixture", Status: common.RedemptionCodeStatusUsed, Quota: 500000, UsedUserId: user.Id, InvoiceSourceType: "balance", InvoiceAmountCNY: "6000000000"}
				require.NoError(t, db.Create(&second).Error)
				_, _, err := CreateInvoiceRequest(context.Background(), InvoiceCreateInput{Request: InvoiceRequest{InvoiceNo: "INV-over-maximum", UserID: user.Id, IdempotencyKey: "over-maximum", PayloadHash: "over-maximum"}, SourceIDs: []string{fmt.Sprintf("redeem:%d", first.Id), fmt.Sprintf("redeem:%d", second.Id)}, ConfigVersion: cfg.Version, UserFeeRate: decimal.Zero})
				require.ErrorIs(t, err, ErrInvoiceInput)
			})
			t.Run("completed reconciliation reserves priority for active submissions", func(t *testing.T) {
				user, _ := fixture()
				for i := 0; i < 21; i++ {
					row := InvoiceRequest{InvoiceNo: fmt.Sprintf("INV-old-completed-%d", i), IdempotencyKey: fmt.Sprintf("old-completed-%d", i), UserID: user.Id, Status: InvoiceCompleted, RedFlushStatus: "NONE", Version: 1, UpdatedAt: time.Now().Add(-8 * time.Hour).Unix()}
					require.NoError(t, db.Create(&row).Error)
				}
				pending := InvoiceRequest{InvoiceNo: "INV-new-unknown", IdempotencyKey: "new-unknown", UserID: user.Id, Status: InvoiceUnknown, Version: 1, UpdatedAt: time.Now().Add(-3 * time.Minute).Unix()}
				require.NoError(t, db.Create(&pending).Error)
				rows, err := ListRecoverableInvoices(context.Background())
				require.NoError(t, err)
				assert.LessOrEqual(t, len(rows), 20)
				found := false
				for _, row := range rows {
					if row.ID == pending.ID {
						found = true
					}
				}
				assert.True(t, found)
			})
		})
	}
}
