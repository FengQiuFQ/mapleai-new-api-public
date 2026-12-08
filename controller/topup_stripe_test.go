package controller

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupStripeSettlementTest(t *testing.T) *gorm.DB {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	previousAPI, previousSecret, previousPrice := setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis, previousBatch := common.RedisEnabled, common.BatchUpdateEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = "sk_test_fixture", "whsec_fixture", "price_fixture"
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled, common.BatchUpdateEnabled = previousRedis, previousBatch
		setting.StripeApiSecret, setting.StripeWebhookSecret, setting.StripePriceId = previousAPI, previousSecret, previousPrice
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.SubscriptionOrder{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.Log{}))
	require.NoError(t, model.MigratePaymentEventInbox(db))
	return db
}

func postSignedStripeFixture(t *testing.T, eventType, tradeNo, sessionID, customerID, status string, amount int64) int {
	t.Helper()
	payload, err := json.Marshal(gin.H{
		"id": "evt_fixture_" + tradeNo + "_" + eventType, "object": "event", "type": eventType,
		"data": gin.H{"object": gin.H{"id": sessionID, "object": "checkout.session", "client_reference_id": tradeNo,
			"customer": customerID, "status": status, "payment_status": "paid", "amount_total": amount, "currency": "usd"}},
	})
	require.NoError(t, err)
	timestamp := time.Now().Unix()
	mac := hmac.New(sha256.New, []byte(setting.StripeWebhookSecret))
	_, err = fmt.Fprintf(mac, "%d.%s", timestamp, payload)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", bytes.NewReader(payload))
	request.Header.Set("Stripe-Signature", fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil))))
	writer := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(writer)
	context.Request = request
	StripeWebhook(context)
	context.Writer.WriteHeaderNow()
	return writer.Code
}

func TestStripeWebhookRetriesFailedSettlementAndRejectsConflictingReceipt(t *testing.T) {
	db := setupStripeSettlementTest(t)
	user := model.User{Username: "stripe-retry", Password: "unused", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	const trade, session, customer = "stripe-retry", "cs_fixture", "cus_fixture"
	assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", trade, session, customer, "complete", 100))
	order := model.TopUp{UserId: user.Id, TradeNo: trade, Amount: 1, Money: 1, PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending, StripeSessionID: session}
	require.NoError(t, db.Create(&order).Error)
	injected := errors.New("injected wallet write failure")
	callbackName := "stripe_fixture:wallet_failure"
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(model.User{}) {
			tx.AddError(injected)
		}
	}))
	assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", trade, session, customer, "complete", 100))
	require.NoError(t, db.First(&order, order.Id).Error)
	assert.Equal(t, common.TopUpStatusPending, order.Status)
	assert.Empty(t, order.PaymentReceipt)
	require.NoError(t, db.Callback().Update().Remove(callbackName))
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.completed", trade, session, customer, "complete", 100))
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.async_payment_succeeded", trade, session, customer, "complete", 100))
	for _, conflict := range []struct {
		session, customer string
		amount            int64
	}{
		{"cs_other", customer, 100}, {session, "cus_other", 100}, {session, customer, 101},
	} {
		assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", trade, conflict.session, conflict.customer, "complete", conflict.amount))
	}
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.async_payment_failed", trade, session, customer, "complete", 100))
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.expired", trade, session, customer, "expired", 100))
	require.NoError(t, db.First(&order, order.Id).Error)
	assert.Equal(t, common.TopUpStatusSuccess, order.Status)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, int(common.QuotaPerUnit), user.Quota)
}

func TestStripeWebhookLegacySuccessRequiresMatchingCustomer(t *testing.T) {
	db := setupStripeSettlementTest(t)
	user := model.User{Username: "stripe-legacy", Password: "unused", Status: common.UserStatusEnabled, StripeCustomer: "cus_legacy", Quota: 500}
	require.NoError(t, db.Create(&user).Error)
	order := model.TopUp{UserId: user.Id, TradeNo: "legacy", Money: 1, PaymentProvider: model.PaymentProviderStripe, Status: common.TopUpStatusSuccess}
	require.NoError(t, db.Create(&order).Error)
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.completed", "legacy", "cs_legacy", "cus_legacy", "complete", 100))
	assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", "legacy", "cs_legacy", "cus_other", "complete", 100))
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 500, user.Quota)
	encoded, err := json.Marshal(order)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "payment_receipt")
	assert.NotContains(t, string(encoded), "stripe_session")
}

func TestStripeWebhookSubscriptionRetriesWithoutDuplicateAssignment(t *testing.T) {
	db := setupStripeSettlementTest(t)
	user := model.User{Username: "stripe-subscription", Password: "unused", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	plan := model.SubscriptionPlan{Id: 79061, Title: "Fixture plan", PriceAmount: 1, Currency: "USD", DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, TotalAmount: 1000, QuotaResetPeriod: model.SubscriptionResetNever, Enabled: true}
	require.NoError(t, db.Create(&plan).Error)
	order := model.SubscriptionOrder{UserId: user.Id, PlanId: plan.Id, TradeNo: "subscription-retry", Money: 1, PaymentProvider: model.PaymentProviderStripe, PaymentMethod: model.PaymentMethodStripe, Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&order).Error)
	callbackName := "stripe_fixture:subscription_failure"
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.ModelType == reflect.TypeOf(model.UserSubscription{}) {
			tx.AddError(errors.New("injected subscription write failure"))
		}
	}))
	assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", order.TradeNo, "cs_subscription", "cus_subscription", "complete", 100))
	require.NoError(t, db.Callback().Create().Remove(callbackName))
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.completed", order.TradeNo, "cs_subscription", "cus_subscription", "complete", 100))
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.async_payment_succeeded", order.TradeNo, "cs_subscription", "cus_subscription", "complete", 100))
	assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", order.TradeNo, "cs_other", "cus_subscription", "complete", 100))
	assert.Equal(t, http.StatusServiceUnavailable, postSignedStripeFixture(t, "checkout.session.completed", order.TradeNo, "cs_subscription", "cus_subscription", "complete", 101))
	assert.Equal(t, http.StatusOK, postSignedStripeFixture(t, "checkout.session.async_payment_failed", order.TradeNo, "cs_subscription", "cus_subscription", "complete", 100))
	var count int64
	require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ?", user.Id).Count(&count).Error)
	assert.EqualValues(t, 1, count)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota, "subscription purchase must not credit the personal wallet")
}
