package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEpaySignedPaidReceiptPersistsAndCreditsOnce(t *testing.T) {
	db := setupStripeSettlementTest(t)
	previousAddress, previousID, previousKey := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey
	previousSign := operation_setting.GetPaymentSetting().EpaySignType
	t.Cleanup(func() {
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = previousAddress, previousID, previousKey
		operation_setting.GetPaymentSetting().EpaySignType = previousSign
	})
	operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = "https://pay.example", "fixture-merchant", "fixture-key"
	operation_setting.GetPaymentSetting().EpaySignType = operation_setting.EpaySignTypeMD5
	user := model.User{Username: "epay-paid", Password: "unused", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	order := model.TopUp{UserId: user.Id, Amount: 1, Money: 1.25, TradeNo: "epay-paid", PaymentProvider: model.PaymentProviderEpay, ExpectedPaymentAmount: "1.25", ExpectedPaymentCurrency: "CNY", Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&order).Error)
	params, err := GetEpayClient().SignParams(map[string]string{"out_trade_no": order.TradeNo, "trade_no": "epay-payment", "trade_status": epay.StatusTradeSuccess, "type": "alipay", "money": "1.25"})
	require.NoError(t, err)
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	router := gin.New()
	router.Any("/notify", EpayNotify)
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		request := httptest.NewRequest(method, "/notify?"+values.Encode(), nil)
		if method == http.MethodPost {
			request = httptest.NewRequest(method, "/notify", strings.NewReader(values.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		assert.Equal(t, "success", response.Body.String())
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, int(common.QuotaPerUnit), user.Quota)
	var event model.PaymentEventInbox
	require.NoError(t, db.Where("order_no = ?", order.TradeNo).First(&event).Error)
	assert.Equal(t, "completed", event.State)
	assert.NotContains(t, event.Payload, params["sign"])
}

func TestCreemSignedPaidReceiptPersistsAndRejectsUnverifiedMutation(t *testing.T) {
	db := setupStripeSettlementTest(t)
	previousSecret, previousKey, previousProducts := setting.CreemWebhookSecret, setting.CreemApiKey, setting.CreemProducts
	t.Cleanup(func() {
		setting.CreemWebhookSecret, setting.CreemApiKey, setting.CreemProducts = previousSecret, previousKey, previousProducts
	})
	setting.CreemWebhookSecret = "fixture-creem-secret"
	setting.CreemApiKey, setting.CreemProducts = "fixture-creem-api-key", `[{"product_id":"fixture-product","name":"Fixture","price":1.25,"currency":"USD","quota":600}]`
	user := model.User{Username: "creem-paid", Password: "unused", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	order := model.TopUp{UserId: user.Id, Amount: 600, Money: 1.25, TradeNo: "creem-paid", PaymentProvider: model.PaymentProviderCreem, ExpectedPaymentAmount: "125", ExpectedPaymentCurrency: "USD", Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&order).Error)
	payload := []byte(`{"id":"creem-event","eventType":"checkout.completed","object":{"request_id":"creem-paid","order":{"id":"creem-payment","status":"paid","amount_paid":125,"currency":"USD"},"customer":{"email":"discarded@example.test","name":"private fixture"}}}`)
	router := gin.New()
	router.POST("/notify", CreemWebhook)
	for _, signature := range []string{"wrong", generateCreemSignature(string(payload), setting.CreemWebhookSecret), generateCreemSignature(string(payload), setting.CreemWebhookSecret)} {
		request := httptest.NewRequest(http.MethodPost, "/notify", bytes.NewReader(payload))
		request.Header.Set(CreemSignatureHeader, signature)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if signature == "wrong" {
			assert.Equal(t, http.StatusUnauthorized, response.Code)
		} else {
			assert.Equal(t, http.StatusOK, response.Code)
		}
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 600, user.Quota)
	var event model.PaymentEventInbox
	require.NoError(t, db.Where("order_no = ?", order.TradeNo).First(&event).Error)
	assert.Equal(t, "completed", event.State)
	assert.NotContains(t, event.Payload, "discarded@example.test")
	assert.NotContains(t, event.Payload, "private fixture")
}
