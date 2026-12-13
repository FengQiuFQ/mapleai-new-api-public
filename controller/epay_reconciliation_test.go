package controller

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEpayReconciliationLegacyCallbackUsesSignedQuery(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://fixture.example", nil)
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	settings := operation_setting.GetPaymentSetting()
	settings.EpaySignType, settings.EpayMerchantPrivateKey, settings.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
	settings.EpayRouting = operation_setting.DefaultEpayRouting()
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://fixture.example")
	require.NoError(t, err)
	user := model.User{Username: "query-paid", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	created := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", `{"amount":2,"payment_method":"wxpay"}`, RequestEpay)
	var result struct {
		Success bool
		Data    epayQROrder
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &result))
	require.True(t, result.Success, created.Body.String())
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	client := service.GetHttpClient()
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	var calls atomic.Int32
	client.Transport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		assert.Equal(t, http.MethodPost, request.Method)
		assert.Equal(t, "https://fixture.example/api/pay/query", request.URL.String())
		require.NoError(t, request.ParseForm())
		assert.Equal(t, result.Data.OrderID, request.PostForm.Get("out_trade_no"))
		params := map[string]string{}
		for key, values := range request.PostForm {
			require.Len(t, values, 1)
			params[key] = values[0]
		}
		verified, verifyErr := platform.Verify(params)
		require.NoError(t, verifyErr)
		require.True(t, verified.VerifyStatus)
		fields, signErr := platform.SignParams(map[string]string{"code": "0", "status": "1", "pid": "fixture-merchant", "out_trade_no": result.Data.OrderID, "trade_no": "query-payment", "money": "2.00", "type": "wxpay"})
		require.NoError(t, signErr)
		body, marshalErr := common.Marshal(fields)
		require.NoError(t, marshalErr)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body))), Header: http.Header{}}, nil
	})
	// The compatible cashier sends MD5 even when creation and query use RSA.
	// None of this unverified notification's receipt fields may grant money.
	params := url.Values{"pid": {"fixture-merchant"}, "out_trade_no": {result.Data.OrderID}, "trade_no": {"untrusted-payment"}, "trade_status": {epay.StatusTradeSuccess}, "type": {"wxpay"}, "money": {"999"}, "sign_type": {"MD5"}, "sign": {strings.Repeat("0", 32)}}
	for range 2 {
		response := epayQRRequest(t, 0, 0, 0, http.MethodGet, "/notify?"+params.Encode(), "", EpayNotify)
		assert.Equal(t, "success", response.Body.String())
	}
	assert.EqualValues(t, 1, calls.Load())
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2*int(common.QuotaPerUnit), user.Quota)
	var order model.TopUp
	require.NoError(t, db.Where("trade_no = ?", result.Data.OrderID).Take(&order).Error)
	assert.Equal(t, common.TopUpStatusSuccess, order.Status)
	assert.NotContains(t, order.VerifiedEventReceipt, "untrusted-payment")
	assert.NotContains(t, order.VerifiedEventReceipt, params.Get("sign"))
	checkout, err := url.Parse(result.Data.CheckoutURL)
	require.NoError(t, err)
	returned, err := url.Parse(checkout.Query().Get("return_url"))
	require.NoError(t, err)
	assert.Equal(t, "/app/payment-done", returned.Path)
	assert.NotContains(t, returned.RawQuery, "ticket")
	fragment, err := url.ParseQuery(returned.Fragment)
	require.NoError(t, err)
	require.NotEmpty(t, fragment.Get("ticket"))
	body, err := common.Marshal(map[string]string{"ticket": fragment.Get("ticket")})
	require.NoError(t, err)
	view := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/view", string(body), GetEpayPaymentView)
	assert.Contains(t, view.Body.String(), `"status":"success"`)
	assert.NotContains(t, view.Body.String(), "fixture.example")
	assert.NotContains(t, view.Body.String(), "epay_reconcile")
	assert.EqualValues(t, 1, calls.Load(), "return-ticket reads do not query a completed payment again")
}

func TestEpayReconciliationRejectsUntrustedQuery(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://fixture.example", nil)
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	settings := operation_setting.GetPaymentSetting()
	settings.EpaySignType, settings.EpayMerchantPrivateKey, settings.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://fixture.example")
	require.NoError(t, err)
	private, err := epay.ParseRSAPrivateKey(platformPrivate)
	require.NoError(t, err)
	user := model.User{Username: "query-reject", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	client := service.GetHttpClient()
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	for index, tc := range []struct{ name, key, value string }{
		{"different order", "out_trade_no", "other-order"},
		{"different merchant", "pid", "other-merchant"},
		{"different method", "type", "alipay"},
		{"different amount", "money", "3.00"},
		{"fractional cent", "money", "2.001"},
		{"excessive exponent", "money", "2e99999999"},
		{"not paid", "status", "0"},
		{"contradictory status", "trade_status", "TRADE_CLOSED"},
		{"missing payment identity", "trade_no", ""},
		{"stale signature", "timestamp", "1"},
		{"invalid signature", "sign", "bad"},
		{"unsigned response", "unsigned", "true"},
		{"redirect", "redirect", "true"},
		{"oversized response", "oversized", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			order := model.TopUp{UserId: user.Id, Amount: 2, Money: 2, TradeNo: fmt.Sprintf("reject-%d", index), PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "wxpay", EpayGateway: "primary", Status: common.TopUpStatusPending, CreateTime: time.Now().Unix(), ExpectedPaymentAmount: "2", ExpectedPaymentCurrency: "CNY", EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: true}}
			require.NoError(t, db.Create(&order).Error)
			var calls atomic.Int32
			client.Transport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
				calls.Add(1)
				fields := map[string]string{"code": "0", "status": "1", "pid": "fixture-merchant", "out_trade_no": order.TradeNo, "trade_no": "provider-" + order.TradeNo, "money": "2.00", "type": "wxpay"}
				if tc.key != "sign" {
					fields[tc.key] = tc.value
				}
				fields, err = platform.SignParams(fields)
				require.NoError(t, err)
				if tc.key == "pid" || tc.key == "timestamp" {
					// SignParams overwrites these request fields. Produce a truly
					// signed wrong-merchant/stale provider response instead.
					fields[tc.key] = tc.value
					keys, values := epay.ParamsSort(epay.ParamsFilter(fields))
					content, contentErr := epay.CreateUrlStringWithError(keys, values)
					require.NoError(t, contentErr)
					digest := sha256.Sum256([]byte(content))
					signature, signErr := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, digest[:])
					require.NoError(t, signErr)
					fields["sign"] = base64.StdEncoding.EncodeToString(signature)
				}
				if tc.key == "sign" || tc.key == "unsigned" {
					fields["sign"] = tc.value
				}
				body, marshalErr := common.Marshal(fields)
				require.NoError(t, marshalErr)
				response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(body)))}
				if tc.key == "redirect" {
					response.StatusCode = http.StatusTemporaryRedirect
					response.Header.Set("Location", "https://other.example/capture")
				}
				if tc.key == "oversized" {
					response.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", (1<<20)+1)))
				}
				return response, nil
			})
			for range 2 {
				paid, _ := service.ReconcileEpayOrder(context.Background(), "topup", order.TradeNo)
				assert.False(t, paid)
			}
			assert.EqualValues(t, 1, calls.Load(), "failed and pending queries share the durable cooldown")
			require.NoError(t, db.First(&order, order.Id).Error)
			assert.Equal(t, common.TopUpStatusPending, order.Status)
			assert.Empty(t, order.VerifiedEventReceipt)
		})
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota)
}

func TestEpayReconciliationBackgroundIsBoundedAndSkipsHistoricalOrders(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://fixture.example", nil)
	user := model.User{Username: "query-background", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	client := service.GetHttpClient()
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	var calls atomic.Int32
	client.Transport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		calls.Add(1)
		assert.Equal(t, http.MethodGet, request.Method, "legacy query requires GET")
		assert.Equal(t, "order", request.URL.Query().Get("act"))
		assert.Equal(t, "fixture-key", request.URL.Query().Get("key"))
		trade := request.URL.Query().Get("out_trade_no")
		assert.Contains(t, []string{"new-background", "subscription-background"}, trade)
		body, err := common.Marshal(map[string]any{"code": 1, "status": "1", "pid": "fixture-merchant", "out_trade_no": trade, "trade_no": "paid-" + trade, "money": 2, "type": "alipay"})
		require.NoError(t, err)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body))), Header: http.Header{}}, nil
	})
	for _, tc := range []struct {
		trade   string
		enabled bool
		created int64
	}{
		{"new-background", true, time.Now().Unix()},
		{"manually-settled-history", false, time.Now().Unix()},
		{"outside-query-window", true, time.Now().Add(-25 * time.Hour).Unix()},
	} {
		order := model.TopUp{UserId: user.Id, Amount: 2, Money: 2, TradeNo: tc.trade, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", EpayGateway: "primary", Status: common.TopUpStatusPending, CreateTime: tc.created, ExpectedPaymentAmount: "2", ExpectedPaymentCurrency: "CNY", EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: tc.enabled}}
		require.NoError(t, db.Create(&order).Error)
	}
	plan := model.SubscriptionPlan{Title: "Fixture plan", PriceAmount: 2, Currency: "CNY", DurationUnit: model.SubscriptionDurationDay, DurationValue: 1, TotalAmount: 1000, QuotaResetPeriod: model.SubscriptionResetNever, Enabled: true}
	require.NoError(t, db.Create(&plan).Error)
	subscription := model.SubscriptionOrder{UserId: user.Id, PlanId: plan.Id, Money: 2, TradeNo: "subscription-background", PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", EpayGateway: "primary", Status: common.TopUpStatusPending, ExpectedPaymentAmount: "2", ExpectedPaymentCurrency: "CNY", EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: true}}
	require.NoError(t, subscription.Insert(&plan))
	forbidden := epayQRRequest(t, user.Id+1, 0, 0, http.MethodGet, "/orders/new-background?kind=topup", "", GetEpayQROrder)
	assert.Equal(t, http.StatusNotFound, forbidden.Code)
	assert.Zero(t, calls.Load(), "ownership is checked before contacting a payment gateway")
	for range 2 {
		require.NoError(t, service.RunEpayReconciliationPass(context.Background()))
	}
	assert.EqualValues(t, 2, calls.Load())
	require.NoError(t, db.First(&subscription, subscription.Id).Error)
	assert.Equal(t, common.TopUpStatusSuccess, subscription.Status)
	var subscriptions int64
	require.NoError(t, db.Model(&model.UserSubscription{}).Where("user_id = ?", user.Id).Count(&subscriptions).Error)
	assert.EqualValues(t, 1, subscriptions)
	for _, trade := range []string{"manually-settled-history", "outside-query-window"} {
		paid, err := service.ReconcileEpayOrder(context.Background(), "topup", trade)
		require.NoError(t, err)
		assert.False(t, paid)
		var order model.TopUp
		require.NoError(t, db.Where("trade_no = ?", trade).Take(&order).Error)
		assert.Equal(t, common.TopUpStatusPending, order.Status)
		assert.Zero(t, order.EpayNextCheckAt)
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 2*int(common.QuotaPerUnit), user.Quota)
	for range 2 {
		require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.SubscriptionOrder{}))
	}
	var historical model.TopUp
	require.NoError(t, db.Where("trade_no = ?", "manually-settled-history").Take(&historical).Error)
	assert.False(t, historical.EpayReconcileEnabled)
	assert.Empty(t, historical.VerifiedEventReceipt)

	t.Run("one durable claim wins and stale release preserves the next lease", func(t *testing.T) {
		order := model.TopUp{UserId: user.Id, TradeNo: "lease-fixture", PaymentProvider: model.PaymentProviderEpay, Status: common.TopUpStatusPending, CreateTime: time.Now().Unix(), EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: true}}
		require.NoError(t, db.Create(&order).Error)
		candidate, err := model.GetEpayReconciliationOrder(context.Background(), "topup", order.TradeNo)
		require.NoError(t, err)
		now := time.Now().Unix()
		var group sync.WaitGroup
		var winners atomic.Int32
		for range 8 {
			group.Go(func() {
				claimed, claimErr := model.ClaimEpayReconciliation(context.Background(), candidate, now)
				assert.NoError(t, claimErr)
				if claimed {
					winners.Add(1)
				}
			})
		}
		group.Wait()
		assert.EqualValues(t, 1, winners.Load())
		claimed, err := model.ClaimEpayReconciliation(context.Background(), candidate, now+31)
		require.NoError(t, err)
		require.True(t, claimed, "a process crash cannot permanently stop reconciliation")
		require.NoError(t, model.ReleaseEpayReconciliation(context.Background(), candidate, now))
		require.NoError(t, db.First(&order, order.Id).Error)
		assert.Equal(t, now+61, order.EpayCheckLeaseUntil)
	})
}

func TestEpayReconciliationLimitsConcurrentQueriesAndReleasesCancelledLeases(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://fixture.example", nil)
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	client := service.GetHttpClient()
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	entered := make(chan struct{}, 4)
	client.Transport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-request.Context().Done()
		return nil, request.Context().Err()
	})
	for index := range 5 {
		order := model.TopUp{TradeNo: fmt.Sprintf("concurrent-%d", index), PaymentProvider: model.PaymentProviderEpay,
			EpayGateway: "primary", Status: common.TopUpStatusPending, CreateTime: time.Now().Unix(),
			EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: true}}
		require.NoError(t, db.Create(&order).Error)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	finished := make(chan error, 4)
	for index := range 4 {
		go func() {
			_, err := service.ReconcileEpayOrder(ctx, "topup", fmt.Sprintf("concurrent-%d", index))
			finished <- err
		}()
	}
	for range 4 {
		select {
		case <-entered:
		case err := <-finished:
			t.Fatalf("query finished before entering transport: %v", err)
		case <-ctx.Done():
			t.Fatal("queries did not enter transport before deadline")
		}
	}
	waiting, stopWaiting := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stopWaiting()
	paid, err := service.ReconcileEpayOrder(waiting, "topup", "concurrent-4")
	assert.ErrorIs(t, err, context.DeadlineExceeded, "capacity waits are cancellable instead of silently skipping an order")
	assert.False(t, paid)
	var unclaimed model.TopUp
	require.NoError(t, db.Where("trade_no = ?", "concurrent-4").Take(&unclaimed).Error)
	assert.Zero(t, unclaimed.EpayNextCheckAt, "capacity rejection leaves the order available for a later pass")
	cancel()
	for range 4 {
		select {
		case err := <-finished:
			assert.Error(t, err)
			assert.NotContains(t, err.Error(), "fixture-key")
		case <-time.After(2 * time.Second):
			t.Fatal("cancelled query did not stop")
		}
	}
	var orders []model.TopUp
	require.NoError(t, db.Where("trade_no LIKE ?", "concurrent-%").Find(&orders).Error)
	for _, order := range orders {
		assert.Zero(t, order.EpayCheckLeaseUntil, "cancellation releases its own durable lease")
		assert.Equal(t, common.TopUpStatusPending, order.Status)
	}
}

func TestEpayReconciliationBatchQueuesEverySelectedOrder(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	configureEpayQRTest(t, "https://fixture.example", nil)
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	client := service.GetHttpClient()
	previousTransport := client.Transport
	t.Cleanup(func() { client.Transport = previousTransport })
	var active, peak, calls atomic.Int32
	client.Transport = emailHTTPTransport(func(request *http.Request) (*http.Response, error) {
		now := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); now > old && !peak.CompareAndSwap(old, now); old = peak.Load() {
		}
		calls.Add(1)
		select {
		case <-time.After(30 * time.Millisecond):
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
		fields := map[string]string{"code": "1", "status": "0", "pid": "fixture-merchant", "out_trade_no": request.URL.Query().Get("out_trade_no"), "type": "alipay"}
		body, err := common.Marshal(fields)
		require.NoError(t, err)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body))), Header: http.Header{}}, nil
	})
	for index := range 20 {
		order := model.TopUp{TradeNo: fmt.Sprintf("queued-%02d", index), PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", EpayGateway: "primary", Status: common.TopUpStatusPending, CreateTime: time.Now().Unix(), ExpectedPaymentAmount: "2.00", ExpectedPaymentCurrency: "CNY", EpayReconciliationState: model.EpayReconciliationState{EpayReconcileEnabled: true}}
		require.NoError(t, db.Create(&order).Error)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, service.RunEpayReconciliationPass(ctx))
	assert.EqualValues(t, 20, calls.Load(), "every selected order must be queried in this pass")
	assert.LessOrEqual(t, peak.Load(), int32(4), "provider concurrency stays bounded")
	var orders []model.TopUp
	require.NoError(t, db.Where("trade_no LIKE ?", "queued-%").Find(&orders).Error)
	require.Len(t, orders, 20)
	for _, order := range orders {
		assert.Positive(t, order.EpayNextCheckAt, order.TradeNo)
		assert.Zero(t, order.EpayCheckLeaseUntil, order.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, order.Status)
	}
}
