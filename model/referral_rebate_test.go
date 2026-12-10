package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type referralLegacyUser struct {
	User            `gorm:"embedded"`
	AffQuota        int `gorm:"type:int;default:0"`
	AffHistoryQuota int `gorm:"type:int;default:0;column:aff_history"`
}

func TestReferralRebateDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, upgrade := range []bool{false, true} {
				t.Run(fmt.Sprintf("upgrade_%t", upgrade), func(t *testing.T) {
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
					prefix := fmt.Sprintf("referral_%t_", upgrade)
					db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: prefix}})
					require.NoError(t, err)
					connection, err := db.DB()
					require.NoError(t, err)
					connection.SetMaxOpenConns(1)
					oldDB, oldLog, oldMain, oldLogType := DB, LOG_DB, common.MainDatabaseType(), common.LogDatabaseType()
					oldRedis, oldBatch, oldQuota := common.RedisEnabled, common.BatchUpdateEnabled, common.QuotaPerUnit
					oldRate := strconv.FormatFloat(common.ReferralRebateRatePercent(), 'f', -1, 64)
					oldPayment, oldExchange := *operation_setting.GetPaymentSetting(), operation_setting.USDExchangeRate
					DB, LOG_DB = db, db
					common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
					common.RedisEnabled, common.BatchUpdateEnabled, common.QuotaPerUnit = false, false, 10000
					operation_setting.USDExchangeRate = 2
					operation_setting.GetPaymentSetting().ComplianceConfirmed = true
					operation_setting.GetPaymentSetting().ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
					require.NoError(t, common.SetReferralRebateRate("3"))
					tables := append([]any{&User{}, &TopUp{}, &Log{}, &SubscriptionOrder{}, &SubscriptionPlan{}, &UserSubscription{}, &Subsite{}, &SubsiteAuditLog{}, &InvoiceSource{}, &CryptoPaymentOrder{}, &CryptoPaymentReceipt{}}, PaymentRefundMigrationModels()...)
					t.Cleanup(func() {
						for i := len(tables) - 1; i >= 0; i-- {
							assert.NoError(t, db.Migrator().DropTable(tables[i]))
						}
						DB, LOG_DB = oldDB, oldLog
						common.SetDatabaseTypes(oldMain, oldLogType)
						common.RedisEnabled, common.BatchUpdateEnabled, common.QuotaPerUnit = oldRedis, oldBatch, oldQuota
						*operation_setting.GetPaymentSetting(), operation_setting.USDExchangeRate = oldPayment, oldExchange
						assert.NoError(t, common.SetReferralRebateRate(oldRate))
						assert.NoError(t, connection.Close())
					})
					if upgrade {
						require.NoError(t, db.Table(prefix+"users").AutoMigrate(&referralLegacyUser{}))
						require.NoError(t, db.Table(prefix+"users").Create(&referralLegacyUser{User: User{Username: "old-inviter", AffCode: "legacy", Quota: 9000, Status: common.UserStatusEnabled}, AffQuota: 1200, AffHistoryQuota: 2400}).Error)
					}
					for range 2 {
						require.NoError(t, db.AutoMigrate(tables...))
					}
					if upgrade {
						var saved User
						require.NoError(t, db.Where("username = ?", "old-inviter").First(&saved).Error)
						assert.Equal(t, 9000, saved.Quota)
						assert.Equal(t, 1200, saved.AffQuota)
						assert.Equal(t, 2400, saved.AffHistoryQuota)
					}
					counter := 0
					fixture := func(t *testing.T, provider, amount, currency string, credited int64) (User, User, TopUp) {
						t.Helper()
						counter++
						name := strconv.Itoa(counter)
						inviter := User{Username: "inviter" + name, AffCode: "inviter" + name, Status: common.UserStatusEnabled}
						require.NoError(t, db.Create(&inviter).Error)
						payer := User{Username: "payer" + name, AffCode: "payer" + name, Status: common.UserStatusEnabled, InviterId: inviter.Id}
						require.NoError(t, db.Create(&payer).Error)
						order := TopUp{UserId: payer.Id, TradeNo: "referral-order-" + name, Amount: credited, Money: 100, PaymentProvider: provider, PaymentMethod: provider, Status: common.TopUpStatusPending, RefundedPaymentAmount: "0", RefundProviderBinding: "referral-fixture", ExpectedPaymentAmount: amount, ExpectedPaymentCurrency: currency}
						require.NoError(t, db.Create(&order).Error)
						event := VerifiedPaymentEvent{Provider: provider, EventID: "event-" + name, PaymentID: "payment-" + name, OrderNo: order.TradeNo, Amount: amount, Currency: currency}
						if provider == PaymentProviderWaffoPancake {
							event.CustomerID = fmt.Sprintf("new-api-user-%d", payer.Id)
						}
						kind, done, err := PreparePaymentEventOrder(context.Background(), event)
						require.NoError(t, err)
						assert.Equal(t, "topup", kind)
						assert.False(t, done)
						require.NoError(t, db.First(&order, order.Id).Error)
						return inviter, payer, order
					}
					t.Run("signed_cash_only_all_payment_providers_and_duplicate_notifications", func(t *testing.T) {
						for _, provider := range []string{PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake} {
							t.Run(provider, func(t *testing.T) {
								amount, currency, expected := "80", "USD", 24000
								if provider == PaymentProviderEpay {
									currency, expected = "CNY", 12000
								}
								if provider == PaymentProviderStripe || provider == PaymentProviderCreem {
									amount = "8000"
								}
								inviter, _, order := fixture(t, provider, amount, currency, 100)
								pay := func() error {
									switch provider {
									case PaymentProviderEpay:
										_, err := RechargeEpay(order.TradeNo, "usdt", "")
										return err
									case PaymentProviderStripe:
										return Recharge(order.TradeNo, "", "")
									case PaymentProviderCreem:
										return RechargeCreem(order.TradeNo, "", "", "")
									case PaymentProviderWaffo:
										return RechargeWaffo(order.TradeNo, "")
									default:
										return RechargeWaffoPancake(order.TradeNo)
									}
								}
								require.NoError(t, pay())
								_ = pay() // Legacy Creem rejects a duplicate; neither path pays twice.
								require.NoError(t, db.First(&inviter, inviter.Id).Error)
								assert.Equal(t, expected, inviter.AffQuota)
								assert.Equal(t, expected, inviter.AffHistoryQuota)
								var rebates []ReferralRebate
								require.NoError(t, db.Where("user_id = ?", order.UserId).Find(&rebates).Error)
								require.Len(t, rebates, 1)
								assert.Equal(t, int64(300), rebates[0].RateBasisPoints)
								assert.Equal(t, amount, rebates[0].PaidAmount)
							})
						}
					})
					t.Run("no_cash_proof_gifts_or_cross_tenant_do_not_pay", func(t *testing.T) {
						for _, reason := range []string{"no_receipt", "cross_tenant", "self_invite", "disabled_inviter"} {
							inviter, payer, order := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
							switch reason {
							case "no_receipt":
								require.NoError(t, db.Model(&order).Update("verified_event_receipt", "").Error)
							case "cross_tenant":
								require.NoError(t, db.Model(&inviter).Update("subsite_id", 8).Error)
							case "self_invite":
								require.NoError(t, db.Model(&payer).Update("inviter_id", payer.Id).Error)
							case "disabled_inviter":
								require.NoError(t, db.Model(&inviter).Update("status", common.UserStatusDisabled).Error)
							}
							_, err := RechargeEpay(order.TradeNo, "alipay", "")
							require.NoError(t, err)
							require.NoError(t, db.First(&inviter, inviter.Id).Error)
							assert.Zero(t, inviter.AffQuota)
							var count int64
							require.NoError(t, db.Model(&ReferralRebate{}).Where("user_id = ?", payer.Id).Count(&count).Error)
							assert.Zero(t, count)
						}
					})
					t.Run("zero_cash_promotional_order_does_not_pay_or_block_credit", func(t *testing.T) {
						inviter, payer, order := fixture(t, PaymentProviderStripe, "0", "USD", 100)
						require.NoError(t, Recharge(order.TradeNo, "", ""))
						require.NoError(t, db.First(&inviter, inviter.Id).Error)
						require.NoError(t, db.First(&payer, payer.Id).Error)
						assert.Zero(t, inviter.AffQuota)
						assert.Equal(t, 1000000, payer.Quota)
					})
					t.Run("concurrent_paid_notifications_commit_one_reward", func(t *testing.T) {
						inviter, payer, order := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
						if dialect != "sqlite" {
							connection.SetMaxOpenConns(4)
							defer connection.SetMaxOpenConns(1)
						}
						var group sync.WaitGroup
						start := make(chan struct{})
						results := make(chan error, 4)
						for range 4 {
							group.Go(func() {
								<-start
								_, err := RechargeEpay(order.TradeNo, "alipay", "")
								results <- err
							})
						}
						close(start)
						group.Wait()
						close(results)
						for err := range results {
							require.NoError(t, err)
						}
						require.NoError(t, db.First(&inviter, inviter.Id).Error)
						require.NoError(t, db.First(&payer, payer.Id).Error)
						assert.Equal(t, 12000, inviter.AffQuota)
						assert.Equal(t, 1000000, payer.Quota)
					})
					t.Run("verified_merchant_crypto_uses_cash_and_pays_once", func(t *testing.T) {
						inviter, payer, _ := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
						order := CryptoPaymentOrder{ID: fmt.Sprintf("%032d", counter), UserID: payer.Id, RequestKey: fmt.Sprintf("%064d", counter), Provider: "epusdt", Amount: "80", Currency: "USD", CreditQuota: 500000, CreditUSD: "50", Status: CryptoPaymentPending}
						_, created, err := CreateCryptoPaymentOrder(&order)
						require.NoError(t, err)
						assert.True(t, created)
						require.NoError(t, MarkCryptoPaymentPaid(order.ID, "merchant-payment", fmt.Sprintf("%064d", counter)))
						credited, err := FulfillCryptoPaymentOrder(order.ID)
						require.NoError(t, err)
						assert.True(t, credited)
						credited, err = FulfillCryptoPaymentOrder(order.ID)
						require.NoError(t, err)
						assert.False(t, credited)
						require.NoError(t, db.First(&inviter, inviter.Id).Error)
						assert.Equal(t, 24000, inviter.AffQuota)
					})
					t.Run("failed_payment_rolls_back_reward_and_wallet", func(t *testing.T) {
						inviter, payer, order := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
						require.NoError(t, db.Callback().Create().Before("gorm:create").Register("referral_fixture_fail", func(tx *gorm.DB) {
							if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "ReferralRebate" {
								tx.AddError(errors.New("injected rebate persistence failure"))
							}
						}))
						_, err := RechargeEpay(order.TradeNo, "alipay", "")
						require.Error(t, err)
						require.NoError(t, db.Callback().Create().Remove("referral_fixture_fail"))
						require.NoError(t, db.First(&order, order.Id).Error)
						require.NoError(t, db.First(&inviter, inviter.Id).Error)
						require.NoError(t, db.First(&payer, payer.Id).Error)
						assert.Equal(t, common.TopUpStatusPending, order.Status)
						assert.Zero(t, inviter.AffQuota)
						assert.Zero(t, payer.Quota)
					})
					t.Run("rebate_history_preserves_wallet_precision_beyond_int32", func(t *testing.T) {
						inviter, _, order := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
						previous := common.MaxQuota + 100
						require.NoError(t, db.Model(&inviter).Updates(map[string]any{"aff_quota": previous, "aff_history": previous}).Error)
						_, err := RechargeEpay(order.TradeNo, "alipay", "")
						require.NoError(t, err)
						require.NoError(t, db.First(&inviter, inviter.Id).Error)
						assert.Equal(t, previous+12000, inviter.AffQuota)
						assert.Equal(t, previous+12000, inviter.AffHistoryQuota)
					})
					t.Run("partial_refunds_reverse_transferred_rewards_using_original_snapshot", func(t *testing.T) {
						inviter, _, order := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
						_, err := RechargeEpay(order.TradeNo, "wxpay", "")
						require.NoError(t, err)
						require.NoError(t, inviter.TransferAffQuotaToQuota(12000))
						require.NoError(t, common.SetReferralRebateRate("0"))
						defer func() { require.NoError(t, common.SetReferralRebateRate("3")) }()
						root := User{Username: "refund-root", AffCode: "refund-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
						require.NoError(t, db.Create(&root).Error)
						ctx := context.Background()
						cfg, err := ReadPaymentRefundConfig(ctx)
						require.NoError(t, err)
						cfg.EpayEnabled = true
						require.NoError(t, db.Save(&cfg).Error)
						for i := range 2 {
							input := PaymentRefundCreateInput{ActorID: root.Id, SourceKind: "topup", SourceID: strconv.Itoa(order.Id), Amount: "40", Reason: "Refund fixture", IdempotencyKey: fmt.Sprintf("referral-refund-%016d", i), Deduct: true, ProviderBinding: "referral-fixture"}
							row, _, err := CreatePaymentRefund(ctx, input)
							require.NoError(t, err)
							claim, err := ClaimPaymentRefundExecution(ctx, row.ID, row.Version, root.Id, input.ProviderBinding, false)
							require.NoError(t, err)
							receipt := PaymentRefundProviderReceipt{Status: PaymentRefundCompleted, RefundID: fmt.Sprintf("ref-%d", i), PaymentID: claim.PaymentID, AttemptKey: claim.AttemptKey, Amount: claim.Amount, Currency: claim.Currency}
							_, err = FinishPaymentRefundAttempt(ctx, claim, receipt)
							require.NoError(t, err)
							_, err = FinishPaymentRefundAttempt(ctx, claim, receipt)
							require.ErrorIs(t, err, ErrPaymentRefundConflict)
							require.NoError(t, db.First(&inviter, inviter.Id).Error)
							assert.Equal(t, 6000*(1-i), inviter.Quota)
							assert.Zero(t, inviter.AffQuota)
							assert.Equal(t, 6000*(1-i), inviter.AffHistoryQuota)
						}
					})
					t.Run("cumulative_reversal_rounding_does_not_overpay", func(t *testing.T) {
						inviter, payer, order := fixture(t, PaymentProviderEpay, "80", "CNY", 100)
						require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
							return accrueReferralRebateTx(tx, "topup:"+strconv.Itoa(order.Id), payer.Id, "0.01", "CNY", 0)
						}))
						for _, amount := range []string{"0.003", "0.006", "0.01"} {
							require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
								_, _, err := reverseReferralRebateTx(tx, order.Id, decimal.RequireFromString(amount))
								return err
							}))
						}
						require.NoError(t, db.First(&inviter, inviter.Id).Error)
						assert.Zero(t, inviter.AffQuota)
						assert.Zero(t, inviter.AffHistoryQuota)
					})
				})
			}
		})
	}
}

func TestReferralRebateRateValidation(t *testing.T) {
	for _, value := range []string{"0", "3", "3.25", "100"} {
		_, err := common.ReferralRebateRate(value)
		assert.NoError(t, err, value)
	}
	for _, value := range []string{"", "-1", "100.01", "3.001", "NaN", "Inf", "1e-999999999", "1e999999999", "9999999999999999999999999999"} {
		_, err := common.ReferralRebateRate(value)
		assert.Error(t, err, value)
	}
}
