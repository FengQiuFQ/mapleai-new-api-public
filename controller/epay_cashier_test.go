package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEpayQRCashierChoosesObservedMethodAndFollowsOnlyOrderResources(t *testing.T) {
	for _, method := range []string{"alipay", "wxpay"} {
		t.Run(method, func(t *testing.T) {
			var calls atomic.Int32
			var server *httptest.Server
			server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Empty(t, r.Header.Get("Authorization"))
				switch r.URL.Path {
				case "/mapi.php":
					body, _ := common.Marshal(map[string]any{"code": 1, "trade_no": "gateway-order", "payurl": server.URL + "/submit.php?trade_no=gateway-order"})
					_, _ = w.Write(body)
				case "/submit.php":
					_, _ = w.Write([]byte(`<input name="trade_no" value="gateway-order"><ul class="types"><li value="17"><img src="/assets/icon/alipay.ico"></li><li value="23"><img src="/assets/icon/wxpay.ico"></li></ul><script>window.location.href="./submit2.php?typeid="+typeid+"&trade_no="+trade_no;</script><script src="https://untrusted.example/exfiltrate.js"></script>`))
				case "/submit2.php":
					assert.Equal(t, "gateway-order", r.URL.Query().Get("trade_no"))
					want := "17"
					if method == "wxpay" {
						want = "23"
					}
					assert.Equal(t, want, r.URL.Query().Get("typeid"))
					_, _ = w.Write([]byte(`<script>window.location.replace("./cashier/gateway-order");</script>`))
				case "/cashier/gateway-order":
					qr := "https://qr.alipay.com/native-order"
					if method == "wxpay" {
						qr = "https://wxaurl.cn/native-order"
					}
					_, _ = fmt.Fprintf(w, `<script>var code_url = '%s'; $('#qrcode').qrcode({text:code_url});</script>`, qr)
				default:
					t.Errorf("unexpected cashier resource")
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			configureEpayQRTest(t, server.URL, server.Client().Transport)
			previous := epayCashierTransport
			epayCashierTransport = server.Client().Transport
			t.Cleanup(func() { epayCashierTransport = previous })
			callback, _ := url.Parse("https://app.example/app/payment-done")
			qr, err := requestEpayQR(context.Background(), GetEpayClient(), &epay.PurchaseArgs{Type: method, ServiceTradeNo: "merchant-order", Money: "0.01", Name: "fixture", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}, "127.0.0.1")
			require.NoError(t, err)
			assert.True(t, nativeEpayQR(method, qr.qrCode))
			assert.NotContains(t, qr.qrCode, server.URL)
			assert.EqualValues(t, 4, calls.Load())
		})
	}
}

func TestEpayQRCashierRejectsWrongOrderAndUnconfiguredOrigins(t *testing.T) {
	current, _ := url.Parse("https://gateway.example/submit.php?trade_no=current-order")
	qr, next := epayCashierPage([]byte(`<input name="trade_no" value="different-order"><script>var code_url='https://qr.alipay.com/other-order';</script>`), current, "current-order", "alipay")
	assert.Empty(t, qr)
	assert.Empty(t, next)
	_, allowed := epayCashierAllowedURL(current, "https://untrusted.example/current-order")
	assert.False(t, allowed)
	t.Setenv("EPAY_CASHIER_ALLOWED_ORIGINS", "https://cashier.example")
	_, allowed = epayCashierAllowedURL(current, "https://cashier.example/current-order")
	assert.True(t, allowed)
	_, allowed = epayCashierAllowedURL(current, "https://cashier.example.untrusted.example/current-order")
	assert.False(t, allowed)
	_, allowed = epayCashierAllowedURL(current, "https://user:secret@cashier.example/current-order")
	assert.False(t, allowed)
	assert.False(t, epayCashierOrderURL(current, "https://gateway.example/submit.php?trade_no=other", "current-order"))
	request, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1/private", nil)
	_, err := newEpayCashierTransport().RoundTrip(request)
	require.Error(t, err)
}

func TestEpayQRPaymentViewIsReadOnlyOrderTenantBoundAndExpiring(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "view-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	order := model.TopUp{UserId: user.Id, TradeNo: "view-order", PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "wxpay", Money: 2.5, Status: common.TopUpStatusPending}
	require.NoError(t, db.Create(&order).Error)
	claims := epayViewClaims{OrderID: order.TradeNo, Kind: "topup", QRCode: "https://wxaurl.cn/native-order", RegisteredClaims: jwt.RegisteredClaims{Issuer: "new-api", Audience: jwt.ClaimStrings{"epay-order-view"}, Subject: fmt.Sprint(user.Id), IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute))}}
	ticket, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(epayViewSigningKey())
	require.NoError(t, err)
	read := func(raw string, tenant int) *httptest.ResponseRecorder {
		body, _ := common.Marshal(map[string]string{"ticket": raw})
		return epayQRRequest(t, 0, tenant, 0, http.MethodPost, "/api/payment/view", string(body), GetEpayPaymentView)
	}
	response := read(ticket, 0)
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), `"status":"pending"`)
	assert.Contains(t, response.Body.String(), `"qr_code":"https://wxaurl.cn/native-order"`)
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	assert.Equal(t, http.StatusNotFound, read(ticket+"tampered", 0).Code)
	assert.Equal(t, http.StatusNotFound, read(ticket, 7).Code)
	claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	expired, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(epayViewSigningKey())
	assert.Equal(t, http.StatusNotFound, read(expired, 0).Code)
	var unchanged model.TopUp
	require.NoError(t, db.First(&unchanged, order.Id).Error)
	assert.Equal(t, common.TopUpStatusPending, unchanged.Status)
	assert.Equal(t, "/app/payment-done?trade_no=view-order", paymentDonePath(order.TradeNo))
	// A supplied return status is never an input to settlement or this view.
	request := httptest.NewRequest(http.MethodPost, "/app/payment?status=success", strings.NewReader(url.Values{"ticket": {ticket}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	writer := httptest.NewRecorder()
	engine := gin.New()
	engine.POST("/app/payment", EpayPaymentPageHeaders, BeginEpayPaymentView)
	engine.ServeHTTP(writer, request)
	assert.Equal(t, http.StatusSeeOther, writer.Code)
	assert.Equal(t, "same-origin", writer.Header().Get("Referrer-Policy"))
	assert.Contains(t, writer.Header().Get("Content-Security-Policy"), "connect-src 'self'")
	assert.True(t, strings.HasPrefix(writer.Header().Get("Location"), "/app/payment#ticket="))
	assert.NotContains(t, writer.Header().Get("Location"), "status=success")
}

func TestEpayQRSubscriptionUsesSameLocalProjectionAndPreservesPlanSnapshot(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "subscription-qr-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	plan := model.SubscriptionPlan{Title: "native-qr-plan", PriceAmount: 1.25, Enabled: true, DurationUnit: "month", DurationValue: 1}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.NoError(t, r.ParseForm())
		var persisted model.SubscriptionOrder
		require.NoError(t, db.Where("trade_no = ?", r.Form.Get("out_trade_no")).Take(&persisted).Error)
		assert.Contains(t, persisted.PlanSnapshot, "native-qr-plan")
		assert.Equal(t, "1.25", r.Form.Get("money"))
		returnURL, err := url.Parse(r.Form.Get("return_url"))
		require.NoError(t, err)
		assert.Equal(t, "/app/payment-done", returnURL.Path)
		assert.Equal(t, persisted.TradeNo, returnURL.Query().Get("trade_no"))
		_, _ = w.Write([]byte(`{"code":1,"qrcode":"https://wxaurl.cn/native-order"}`))
	}))
	defer server.Close()
	configureEpayQRTest(t, "https://fixture.example", server.Client().Transport)
	response := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/api/subscription/epay/pay", fmt.Sprintf(`{"plan_id":%d,"payment_method":"wxpay"}`, plan.Id), SubscriptionRequestEpay)
	var result struct {
		Success bool
		URL     string
		Data    epayQROrder
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success)
	assert.Equal(t, "https://app.example/app/payment", result.URL)
	assert.Equal(t, "subscription", result.Data.Kind)
	assert.Equal(t, "1.25", result.Data.Amount)
	assert.NotEmpty(t, result.Data.Ticket)
	assert.Zero(t, calls.Load())
	assert.Equal(t, "browser_submit", result.Data.Action)
	var persisted model.SubscriptionOrder
	require.NoError(t, db.Where("trade_no = ?", result.Data.OrderID).Take(&persisted).Error)
	assert.Contains(t, persisted.PlanSnapshot, "native-qr-plan")
	assert.Equal(t, common.TopUpStatusPending, persisted.Status)
	claims := &epayViewClaims{}
	_, _, err := new(jwt.Parser).ParseUnverified(result.Data.Ticket, claims)
	require.NoError(t, err)
	entry, found, err := getEpayRedirectCache().Get(claims.ContinueID)
	require.NoError(t, err)
	require.True(t, found)
	target, err := url.Parse(entry.URL)
	require.NoError(t, err)
	assert.Equal(t, "/submit.php", target.Path)
	assert.Equal(t, "1.25", target.Query().Get("money"))
	returnURL, err := url.Parse(target.Query().Get("return_url"))
	require.NoError(t, err)
	assert.Equal(t, "/app/payment-done", returnURL.Path)
	assert.Equal(t, persisted.TradeNo, returnURL.Query().Get("trade_no"))
	for _, handler := range []gin.HandlerFunc{GetStatus, GetTopUpInfo} {
		public := epayQRRequest(t, user.Id, 0, 0, http.MethodGet, "/public", "", handler)
		for _, secret := range []string{"fixture.example", server.URL, "fixture-merchant", "fixture-key", "epay_platform_public_key", "epay_merchant_private_key"} {
			assert.NotContains(t, public.Body.String(), secret)
		}
	}
	assert.NotContains(t, response.Body.String(), server.URL)
	assert.Contains(t, result.Data.CheckoutURL, "https://fixture.example/submit.php?")
	assert.NotContains(t, response.Body.String(), "fixture-key")
}

func TestEpayQRSubscriptionSQLiteMigrationSurvivesSecondStartup(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	// Reproduce an existing SQLite installation whose hand-written plan
	// schema predates the quota-window columns, then run real startup twice.
	for _, column := range []string{"group_name", "daily_limit", "weekly_limit", "monthly_limit", "daily_reset_mode", "window_timezone"} {
		require.NoError(t, db.Exec("ALTER TABLE subscription_plans DROP COLUMN "+column).Error)
	}
	restart := func() {
		require.NoError(t, model.InitDB())
		db = model.DB
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	}
	restart()
	plan := model.SubscriptionPlan{Title: "migrated-plan", PriceAmount: 1.25, GroupName: "paid", DailyLimit: 10, WeeklyLimit: 20, MonthlyLimit: 30, DailyResetMode: "calendar", WindowTimezone: "UTC"}
	require.NoError(t, db.Create(&plan).Error)
	restart()
	var persisted model.SubscriptionPlan
	require.NoError(t, db.First(&persisted, plan.Id).Error)
	assert.Equal(t, plan.GroupName, persisted.GroupName)
	assert.Equal(t, plan.DailyLimit, persisted.DailyLimit)
	assert.Equal(t, plan.WeeklyLimit, persisted.WeeklyLimit)
	assert.Equal(t, plan.MonthlyLimit, persisted.MonthlyLimit)
	assert.Equal(t, plan.DailyResetMode, persisted.DailyResetMode)
	assert.Equal(t, plan.WindowTimezone, persisted.WindowTimezone)
}

func TestEpayQRUSDTCashierProjectsOnlyBoundTransferData(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "usdt-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://fixture.example")
	require.NoError(t, err)
	address := "T" + strings.Repeat("1", 33)
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/pay/create":
			require.NoError(t, r.ParseForm())
			assert.Equal(t, "usdt", r.PostForm.Get("type"))
			assert.Equal(t, "20.00", r.PostForm.Get("money"))
			signed, err := platform.SignParams(map[string]string{"code": "0", "trade_no": "gateway-order", "pay_type": "jump", "pay_info": server.URL + "/pay/start/gateway-order"})
			require.NoError(t, err)
			body, err := common.Marshal(signed)
			require.NoError(t, err)
			_, _ = w.Write(body)
		case "/pay/start/gateway-order":
			_, _ = w.Write([]byte(`<script>window.location.replace('/pay/checkout-counter/checkout-id');</script>`))
		case "/pay/checkout-counter/checkout-id":
			_, _ = fmt.Fprintf(w, `<div class="payment-container" data-token="USDT" data-network="TRC20"><span id="payAmount">3.05 USDT</span><div id="walletAddress">%s</div></div><script>Payment.init({expire:"1109",address:"%s",amount:"3.05",trade_id:"checkout-id",return_url:"%s/pay/return/gateway-order/"});</script>`, address, address, server.URL)
		default:
			t.Errorf("unexpected resource %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	configureEpayQRTest(t, server.URL, server.Client().Transport)
	payment := operation_setting.GetPaymentSetting()
	payment.EpaySignType, payment.EpayMerchantPrivateKey, payment.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
	previous := epayCashierTransport
	epayCashierTransport = server.Client().Transport
	t.Cleanup(func() { epayCashierTransport = previous })
	created := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", `{"amount":20,"payment_method":"usdt"}`, RequestEpay)
	var published struct {
		Success bool
		Data    epayQROrder
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &published))
	require.True(t, published.Success, created.Body.String())
	require.NotNil(t, published.Data.USDT)
	transfer := published.Data.USDT
	assert.Equal(t, "20.00", published.Data.Amount)
	assert.Equal(t, "CNY", published.Data.Currency)
	assert.Equal(t, "3.05", transfer.Amount)
	assert.Equal(t, "TRC20", transfer.Network)
	assert.Equal(t, address, transfer.Address)
	assert.InDelta(t, time.Now().Add(epayPaymentViewTTL).Unix(), transfer.ExpiresAt, 2)
	assert.Empty(t, published.Data.QRCode)
	assert.NotContains(t, created.Body.String(), server.URL)
	viewBody, err := common.Marshal(map[string]string{"ticket": published.Data.Ticket})
	require.NoError(t, err)
	for range 2 {
		viewed := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/payment/view", string(viewBody), GetEpayPaymentView)
		var result struct{ Data epayQROrder }
		require.NoError(t, common.Unmarshal(viewed.Body.Bytes(), &result))
		require.NotNil(t, result.Data.USDT)
		assert.Equal(t, transfer.ExpiresAt, result.Data.USDT.ExpiresAt)
		assert.NotContains(t, viewed.Body.String(), server.URL)
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota)
	params, err := platform.SignParams(map[string]string{"out_trade_no": published.Data.OrderID, "trade_no": "gateway-order", "trade_status": epay.StatusTradeSuccess, "type": "usdt", "money": "20.00"})
	require.NoError(t, err)
	for _, signature := range []string{"invalid", params["sign"], params["sign"]} {
		values := url.Values{}
		for key, value := range params {
			values.Set(key, value)
		}
		values.Set("sign", signature)
		writer := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/notify", values.Encode(), func(c *gin.Context) {
			c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			EpayNotify(c)
		})
		if signature == "invalid" {
			assert.Equal(t, "fail", writer.Body.String())
		} else {
			assert.Equal(t, "success", writer.Body.String())
		}
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, int(20*common.QuotaPerUnit), user.Quota)
	paid := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/payment/view", string(viewBody), GetEpayPaymentView)
	assert.Contains(t, paid.Body.String(), `"status":"success"`)
	assert.NotContains(t, paid.Body.String(), `"usdt":`)

	current, _ := url.Parse("https://cashier.example/pay/checkout-counter/checkout-id")
	gateway, _ := url.Parse("https://gateway.example")
	t.Setenv("EPAY_CASHIER_ALLOWED_ORIGINS", "https://cashier.example")
	fixture := fmt.Sprintf(`<div class="payment-container" data-token="USDT" data-network="TRC20"><span id="payAmount">3.05 USDT</span><div id="walletAddress">%s</div></div><script>Payment.init({expire:"1109",address:"%s",amount:"3.05",trade_id:"checkout-id",return_url:"https://gateway.example/pay/return/gateway-order/"});</script>`, address, address)
	for _, row := range []struct{ name, old, value string }{
		{"wrong gateway order", "/return/gateway-order/", "/return/other-order/"},
		{"unknown origin", "https://gateway.example/pay/return/", "https://untrusted.example/pay/return/"},
		{"wrong checkout", "trade_id:\"checkout-id\"", "trade_id:\"other-checkout\""},
		{"address disagreement", "address:\"" + address + "\"", "address:\"T" + strings.Repeat("2", 33) + "\""},
		{"amount disagreement", "amount:\"3.05\"", "amount:\"3.06\""},
		{"expired", "expire:\"1109\"", "expire:\"0\""},
		{"excessive lifetime", "expire:\"1109\"", "expire:\"86401\""},
		{"unexpected network", "data-network=\"TRC20\"", "data-network=\"OTHER\""},
		{"duplicate config", "Payment.init({", "Payment.init({amount:\"3.05\","},
		{"oversized config", "Payment.init({", "Payment.init({extra:\"" + strings.Repeat("x", 4096) + "\","},
	} {
		t.Run(row.name, func(t *testing.T) {
			transfer, err := epayCashierUSDTPage([]byte(strings.Replace(fixture, row.old, row.value, 1)), current, gateway, "gateway-order")
			require.Error(t, err)
			assert.Nil(t, transfer)
		})
	}
}
