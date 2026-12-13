package controller

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEpayRoutingSelection(t *testing.T) {
	r := operation_setting.DefaultEpayRouting()
	r.Mode = "split"
	for _, tc := range []struct {
		mode, method string
		amount       int64
		custom       bool
		weight       int
		gateway      string
		ok           bool
	}{
		{"split", "alipay", 11, true, 0, "secondary", true},
		{"split", "wxpay", 11, true, 0, "secondary", true},
		{"split", "usdt", 11, true, 50, "secondary", false},
		{"split", "usdt", 30, false, 100, "primary", true},
		{"split", "alipay", 10, true, 0, "primary", true},
		{"split", "alipay", 10, true, 100, "secondary", true},
		{"split", "alipay", 30, false, 0, "primary", true},
		{"primary", "alipay", 99, true, 100, "primary", true},
		{"secondary", "wxpay", 1, false, 0, "secondary", true},
		{"secondary", "usdt", 1, false, 0, "secondary", false},
	} {
		r.Mode, r.SecondaryWeight = tc.mode, tc.weight
		gateway, ok := r.Gateway("server-generated-order", tc.method, tc.amount, tc.custom, strconv.FormatInt(tc.amount, 10))
		assert.Equal(t, tc.gateway, gateway)
		assert.Equal(t, tc.ok, ok)
	}
	r.Mode, r.SecondaryWeight = "split", 50
	for _, id := range []string{"order-1", "order-2"} {
		a, ok := r.Gateway(id, "alipay", 30, false, "30.00")
		require.True(t, ok)
		b, _ := r.Gateway(id, "alipay", 30, false, "30.00")
		assert.Equal(t, a, b, "stable assignment across replicas")
	}
	r.MethodRoutes = map[string]operation_setting.EpayMethodRoute{"usdt": {Mode: "primary"}}
	for _, method := range []string{"alipay", "wxpay", "usdt"} {
		gateway, ok := r.Gateway("large-custom-order", method, 11, true, "11.00")
		require.True(t, ok)
		if method == "usdt" {
			assert.Equal(t, "primary", gateway)
		} else {
			assert.Equal(t, "secondary", gateway, "the existing large-payment route stays unchanged")
		}
	}
}

func TestEpayRoutingMethodAndPaidAmountOverrides(t *testing.T) {
	r := operation_setting.DefaultEpayRouting()
	r.Mode, r.SecondaryWeight = "split", 100
	r.MethodRoutes = map[string]operation_setting.EpayMethodRoute{
		"alipay": {LargeAmountThreshold: 10, LargeAmountGateway: "primary"},
		"wxpay":  {Mode: "secondary"},
		"usdt":   {Mode: "primary"},
	}
	for _, tc := range []struct {
		name, method, money, gateway string
		amount                       int64
		custom                       bool
	}{
		{"preset above threshold", "alipay", "30.00", "primary", 30, false},
		{"custom above threshold", "alipay", "10.01", "primary", 11, true},
		{"exact boundary", "alipay", "10.00", "secondary", 10, false},
		{"discounted payment", "alipay", "9.99", "secondary", 30, false},
		{"token display units", "alipay", "10.01", "primary", 1000000, false},
		{"independent method", "wxpay", "30.00", "secondary", 30, false},
		{"USDT primary", "usdt", "10000.00", "primary", 10000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway, ok := r.Gateway("server-order", tc.method, tc.amount, tc.custom, tc.money)
			require.True(t, ok)
			assert.Equal(t, tc.gateway, gateway)
		})
	}
	_, ok := r.Gateway("server-order", "alipay", 30, false, "invalid")
	assert.False(t, ok)
	r.MethodRoutes["usdt"] = operation_setting.EpayMethodRoute{Mode: "secondary"}
	_, ok = r.Gateway("server-order", "usdt", 30, false, "30.00")
	assert.False(t, ok, "unsupported secondary method must not silently use another gateway")
}

func TestEpayRoutingCustomLimitsAndOptionValidation(t *testing.T) {
	old := *operation_setting.GetPaymentSetting()
	t.Cleanup(func() { *operation_setting.GetPaymentSetting() = old })
	settings := operation_setting.GetPaymentSetting()
	settings.AmountOptions = []int{30, 60}
	settings.EpayRouting = operation_setting.DefaultEpayRouting()
	settings.EpayRouting.CustomAmountMax = 120
	settings.EpayRouting.CustomAmountMin = 2
	for _, tc := range []struct {
		amount           int64
		custom, rejected bool
	}{
		{1, true, true}, {2, true, false}, {11, true, false}, {120, true, false}, {121, true, true}, {60, false, false},
	} {
		response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/", "", func(c *gin.Context) {
			assert.Equal(t, tc.rejected, rejectCustomTopUpAmount(c, tc.amount, tc.custom))
		})
		if tc.rejected {
			assert.Contains(t, response.Body.String(), `"success":false`)
		}
	}
	settings.EpayRouting.CustomAmountEnabled = false
	response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/", "", func(c *gin.Context) {
		assert.False(t, rejectCustomTopUpAmount(c, 60))
		assert.True(t, rejectCustomTopUpAmount(c, 60, true))
	})
	assert.Contains(t, response.Body.String(), "Custom top-up amounts are disabled")
	assert.True(t, operation_setting.IsCustomTopUp(61, false), "false must not bypass preset checks")
	for _, value := range []string{`{"mode":"bogus"}`, `{"secondary_weight":101}`, `{"custom_amount_min":0}`, `{"custom_amount_max":0}`, `{"secondary_methods":["invalid"]}`,
		`{"method_routes":{"invalid":{"mode":"primary"}}}`, `{"method_routes":{"alipay":{"mode":"invalid"}}}`,
		`{"method_routes":{"alipay":{"large_amount_threshold":-1}}}`, `{"method_routes":{"alipay":{"large_amount_gateway":"invalid"}}}`,
		`{"method_routes":{"usdt":{"mode":"secondary"}}}`} {
		require.Error(t, operation_setting.ValidateEpayRoutingOption(operation_setting.EpayRoutingOptionKey, value))
	}
	settings.EpayRouting.MethodRoutes = map[string]operation_setting.EpayMethodRoute{"usdt": {Mode: "primary"}}
	require.Error(t, operation_setting.ValidateEpayRoutingOption(operation_setting.EpayRoutingOptionKey, `{"method_routes":{"usdt":{"mode":"invalid"}}}`))
	assert.Equal(t, "primary", settings.EpayRouting.MethodRoutes["usdt"].Mode, "rejected settings must not modify live routing")
	snapshot := operation_setting.GetEpayRouting()
	snapshot.MethodRoutes["usdt"] = operation_setting.EpayMethodRoute{Mode: "secondary"}
	assert.Equal(t, "primary", settings.EpayRouting.MethodRoutes["usdt"].Mode)
	require.NoError(t, common.UnmarshalJsonStr(`{"method_routes":{}}`, &snapshot))
	assert.Empty(t, snapshot.MethodRoutes, "clearing saved overrides must restore normal routing")
}

func TestEpayRoutingBoundOrderSurvivesModeChange(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://primary.example", nil)
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	settings := operation_setting.GetPaymentSetting()
	settings.EpaySecondaryAddress, settings.EpaySecondaryID = "https://secondary.example", "secondary-merchant"
	settings.EpaySecondaryPrivateKey, settings.EpaySecondaryPublicKey = merchantPrivate, platformPublic
	settings.EpayRouting = operation_setting.DefaultEpayRouting()
	settings.EpayRouting.Mode, settings.EpayRouting.CustomAmountMax = "split", 120
	info := epayQRRequest(t, 0, 0, 0, http.MethodGet, "/info", "", GetTopUpInfo)
	assert.Contains(t, info.Body.String(), `"custom_amount_max":120`)
	assert.NotContains(t, info.Body.String(), "secondary")
	assert.NotContains(t, info.Body.String(), "merchant")
	user := model.User{Username: "routing-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	created := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", `{"amount":20,"custom_amount":true,"payment_method":"alipay","gateway":"primary"}`, RequestEpay)
	var result struct {
		Success bool
		Data    epayQROrder
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &result))
	require.True(t, result.Success, created.Body.String())
	assert.NotContains(t, created.Body.String(), "epay_gateway")
	assert.NotContains(t, created.Body.String(), "merchant_private_key")
	assert.Contains(t, result.Data.CheckoutURL, "https://secondary.example/submit.php?")
	var order model.TopUp
	require.NoError(t, db.Where("trade_no = ?", result.Data.OrderID).Take(&order).Error)
	assert.Equal(t, "secondary", order.EpayGateway)
	serialized, err := common.Marshal(order)
	require.NoError(t, err)
	assert.NotContains(t, string(serialized), "secondary")
	settings.EpayRouting.Mode = "primary"
	continued := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/continue", "", func(c *gin.Context) {
		c.Request = httptest.NewRequest(http.MethodPost, "/continue", strings.NewReader(url.Values{"ticket": {result.Data.Ticket}}.Encode()))
		c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		ContinueEpayPayment(c)
	})
	target, fields := epayBrowserPostFormForTest(t, continued)
	assert.Equal(t, "secondary.example", target.Host)
	assert.Equal(t, "secondary-merchant", fields.Get("pid"))
	assert.Equal(t, "20.00", fields.Get("money"))
	platform, err := epay.NewClient(&epay.Config{PartnerID: "secondary-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://secondary.example")
	require.NoError(t, err)
	callback := map[string]string{"out_trade_no": order.TradeNo, "trade_no": "provider-order", "trade_status": epay.StatusTradeSuccess, "type": "alipay", "money": "20.00"}
	for _, client := range []*epay.Client{GetEpayClient(), platform, platform} {
		params, err := client.SignParams(callback)
		require.NoError(t, err)
		query := url.Values{}
		for key, value := range params {
			query.Set(key, value)
		}
		response := epayQRRequest(t, 0, 0, 0, http.MethodGet, "/notify?"+query.Encode(), "", EpayNotify)
		if client == platform {
			assert.Equal(t, "success", response.Body.String())
		} else {
			assert.Equal(t, "fail", response.Body.String())
		}
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 20*int(common.QuotaPerUnit), user.Quota)
	bound := epayClientForOrder(context.Background(), order.TradeNo)
	require.NotNil(t, bound)
	assert.Equal(t, "secondary-merchant", bound.Config.PartnerID)
}

func TestEpayRoutingMigrationPreservesLegacyOrders(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	legacy := model.TopUp{UserId: 1, Amount: 30, Money: 30, TradeNo: "legacy-routing", PaymentProvider: model.PaymentProviderEpay, Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&legacy).Error)
	legacySubscription := model.SubscriptionOrder{UserId: 1, PlanId: 1, Money: 60, TradeNo: "legacy-sub-routing", PaymentProvider: model.PaymentProviderEpay, Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&legacySubscription).Error)
	for _, record := range []any{&model.TopUp{}, &model.SubscriptionOrder{}} {
		require.NoError(t, db.Migrator().DropColumn(record, "EpayGateway"))
	}
	for range 2 {
		require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.SubscriptionOrder{}))
	}
	var got model.TopUp
	require.NoError(t, db.Where("trade_no = ?", legacy.TradeNo).Take(&got).Error)
	assert.Empty(t, got.EpayGateway)
	assert.Equal(t, legacy.Amount, got.Amount)
	assert.Equal(t, legacy.Status, got.Status)
	legacy.Id = 0
	assert.Error(t, db.Create(&legacy).Error, "order number uniqueness survives migration")
	var gotSubscription model.SubscriptionOrder
	require.NoError(t, db.Where("trade_no = ?", legacySubscription.TradeNo).Take(&gotSubscription).Error)
	assert.Empty(t, gotSubscription.EpayGateway)
	assert.Equal(t, legacySubscription.Money, gotSubscription.Money)
	assert.Equal(t, legacySubscription.Status, gotSubscription.Status)
	legacySubscription.Id = 0
	assert.Error(t, db.Create(&legacySubscription).Error, "subscription order number uniqueness survives migration")
}

func TestEpayRoutingMD5CallbackSecretsAreIsolatedAndIdempotent(t *testing.T) {
	for _, gateway := range []string{"primary", "secondary"} {
		for _, kind := range []string{"topup", "subscription"} {
			t.Run(gateway+"/"+kind, func(t *testing.T) {
				db := setupEpayQRDatabaseTest(t)
				configureEpayQRTest(t, "https://primary.example", nil)
				private, public := newEpayRSAKeyPairForTest(t)
				settings := operation_setting.GetPaymentSetting()
				settings.EpaySignType, settings.EpayMerchantPrivateKey, settings.EpayPlatformPublicKey = epay.SignTypeRSA, private, public
				settings.EpaySecondaryAddress, settings.EpaySecondaryID = "https://secondary.example", "secondary-merchant"
				settings.EpaySecondaryPrivateKey, settings.EpaySecondaryPublicKey = private, public
				require.NoError(t, common.UnmarshalJsonStr(`{"epay_callback_md5_secret":"primary-callback-fixture","epay_secondary_callback_md5_secret":"secondary-callback-fixture"}`, settings))
				pid, secret, otherSecret := "fixture-merchant", "primary-callback-fixture", "secondary-callback-fixture"
				if gateway == "secondary" {
					pid, secret, otherSecret = "secondary-merchant", otherSecret, secret
				}
				user := model.User{Username: "md5-callback-owner", Group: "default", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				tradeNo := "md5-" + gateway + "-" + kind
				handler := gin.HandlerFunc(EpayNotify)
				if kind == "topup" {
					require.NoError(t, db.Create(&model.TopUp{UserId: user.Id, Amount: 2, Money: 2, TradeNo: tradeNo, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "wxpay", EpayGateway: gateway, Status: common.TopUpStatusPending, ExpectedPaymentAmount: "2", ExpectedPaymentCurrency: "CNY"}).Error)
				} else {
					plan := model.SubscriptionPlan{Title: "MD5 fixture plan", PriceAmount: 2, Currency: "CNY", DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, TotalAmount: 1000, QuotaResetPeriod: model.SubscriptionResetNever, Enabled: true}
					require.NoError(t, db.Create(&plan).Error)
					order := model.SubscriptionOrder{UserId: user.Id, PlanId: plan.Id, Money: 2, TradeNo: tradeNo, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "wxpay", EpayGateway: gateway, Status: common.TopUpStatusPending, ExpectedPaymentAmount: "2", ExpectedPaymentCurrency: "CNY"}
					require.NoError(t, order.Insert(&plan))
					handler = SubscriptionEpayNotify
				}
				for _, invalid := range []string{"other-secret", "other-merchant", "wrong-amount", "duplicate-query", "duplicate-post", "query-post-conflict"} {
					t.Run(invalid, func(t *testing.T) {
						callbackPID, callbackSecret := pid, secret
						fields := map[string]string{"out_trade_no": tradeNo, "trade_no": "provider-" + invalid, "trade_status": epay.StatusTradeSuccess, "type": "wxpay", "money": "2.00"}
						switch invalid {
						case "other-secret":
							callbackSecret = otherSecret
						case "other-merchant":
							callbackPID = "different-merchant"
						case "wrong-amount":
							fields["money"] = "3.00"
						}
						platform, err := epay.NewClient(&epay.Config{PartnerID: callbackPID, Key: callbackSecret, SignType: epay.SignTypeMD5}, "https://fixture.example")
						require.NoError(t, err)
						fields, err = platform.SignParams(fields)
						require.NoError(t, err)
						values := url.Values{}
						for key, value := range fields {
							values.Set(key, value)
						}
						method, target, body := http.MethodGet, "/notify?"+values.Encode(), ""
						if invalid == "duplicate-query" {
							target += "&money=2.00"
						} else if invalid == "duplicate-post" || invalid == "query-post-conflict" {
							method, target, body = http.MethodPost, "/notify", values.Encode()
							if invalid == "duplicate-post" {
								body += "&money=2.00"
							} else {
								target += "?money=2.00"
							}
						}
						response := epayQRRequest(t, 0, 0, 0, method, target, body, func(c *gin.Context) {
							c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
							handler(c)
						})
						assert.Equal(t, "fail", response.Body.String())
					})
				}
				platform, err := epay.NewClient(&epay.Config{PartnerID: pid, Key: secret, SignType: epay.SignTypeMD5}, "https://fixture.example")
				require.NoError(t, err)
				// The authenticated cashier may switch the chosen payment method.
				// Preserve the existing rule: its signed final type is authoritative.
				fields, err := platform.SignParams(map[string]string{"out_trade_no": tradeNo, "trade_no": "provider-valid", "trade_status": epay.StatusTradeSuccess, "type": "alipay", "money": "2"})
				require.NoError(t, err)
				values := url.Values{}
				for key, value := range fields {
					values.Set(key, value)
				}
				for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodGet} {
					target, body := "/notify?"+values.Encode(), ""
					if method == http.MethodPost {
						target, body = "/notify", values.Encode()
					}
					response := epayQRRequest(t, 0, 0, 0, method, target, body, func(c *gin.Context) {
						c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
						handler(c)
					})
					require.Equal(t, "success", response.Body.String())
				}
				bound := epayClientForOrder(context.Background(), tradeNo)
				require.NotNil(t, bound)
				assert.Equal(t, epay.SignTypeRSA, bound.Config.SignType, "creation and reconciliation retain RSA")
				require.NoError(t, db.First(&user, user.Id).Error)
				if kind == "topup" {
					assert.Equal(t, 2*int(common.QuotaPerUnit), user.Quota)
					var stored model.TopUp
					require.NoError(t, db.Where("trade_no = ?", tradeNo).Take(&stored).Error)
					assert.Equal(t, "alipay", stored.PaymentMethod)
				} else {
					assert.Zero(t, user.Quota)
					var count int64
					require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ?", user.Id).Count(&count).Error)
					assert.EqualValues(t, 1, count)
				}
			})
		}
	}
}

func TestEpayRoutingMD5CallbackDoesNotCreditManuallyCompletedOrder(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://primary.example", nil)
	private, public := newEpayRSAKeyPairForTest(t)
	settings := operation_setting.GetPaymentSetting()
	settings.EpaySignType, settings.EpayMerchantPrivateKey, settings.EpayPlatformPublicKey = epay.SignTypeRSA, private, public
	require.NoError(t, common.UnmarshalJsonStr(`{"epay_callback_md5_secret":"primary-callback-fixture"}`, settings))
	user := model.User{Username: "manual-md5-owner", Status: common.UserStatusEnabled, Quota: 5 * int(common.QuotaPerUnit)}
	require.NoError(t, db.Create(&user).Error)
	order := model.TopUp{UserId: user.Id, Amount: 2, Money: 2, TradeNo: "manual-md5-order", PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "wxpay", Status: common.TopUpStatusPending, ExpectedPaymentAmount: "2", ExpectedPaymentCurrency: "CNY"}
	require.NoError(t, db.Create(&order).Error)
	require.NoError(t, model.ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", Key: "primary-callback-fixture"}, "https://primary.example")
	require.NoError(t, err)
	fields, err := platform.SignParams(map[string]string{"out_trade_no": order.TradeNo, "trade_no": "manual-paid", "trade_status": epay.StatusTradeSuccess, "type": "wxpay", "money": "2.00"})
	require.NoError(t, err)
	values := url.Values{}
	for key, value := range fields {
		values.Set(key, value)
	}
	for range 2 {
		response := epayQRRequest(t, 0, 0, 0, http.MethodGet, "/notify?"+values.Encode(), "", EpayNotify)
		assert.Equal(t, "success", response.Body.String())
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 7*int(common.QuotaPerUnit), user.Quota, "the existing manual credit and gift are preserved")
}

func TestEpayRoutingCallbackSecretSettingsArePrivate(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://primary.example", nil)
	common.OptionMapRWMutex.Lock()
	previousOptions := maps.Clone(common.OptionMap)
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	values := map[string]string{
		operation_setting.EpayCallbackMD5SecretOptionKey:          "primary-callback-fixture",
		operation_setting.EpaySecondaryCallbackMD5SecretOptionKey: "secondary-callback-fixture",
	}
	require.NoError(t, model.UpdateOptionsBulk(values))
	for key, expected := range values {
		var stored model.Option
		require.NoError(t, db.Where(&model.Option{Key: key}).Take(&stored).Error)
		assert.Equal(t, expected, stored.Value)
		assert.NoError(t, operation_setting.ValidateEpaySignOption(key, ""))
		assert.Error(t, operation_setting.ValidateEpaySignOption(key, " leading-space"))
		assert.Error(t, operation_setting.ValidateEpaySignOption(key, strings.Repeat("x", 257)))
	}
	settings := operation_setting.GetPaymentSetting()
	assert.Equal(t, values[operation_setting.EpayCallbackMD5SecretOptionKey], settings.EpayCallbackMD5Secret)
	assert.Equal(t, values[operation_setting.EpaySecondaryCallbackMD5SecretOptionKey], settings.EpaySecondaryCallbackMD5Secret)
	response := epayQRRequest(t, 0, 0, 0, http.MethodGet, "/options", "", GetOptions)
	require.Equal(t, http.StatusOK, response.Code)
	for key, secret := range values {
		assert.NotContains(t, response.Body.String(), key)
		assert.NotContains(t, response.Body.String(), secret)
	}
}
