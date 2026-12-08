package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestEpayQRRedirectRequiresVerifiedWeChatResponse(t *testing.T) {
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://fixture.example")
	require.NoError(t, err)
	for _, row := range []struct {
		name, method, payType, entry, outTradeNo string
		corrupt, md5, valid                      bool
	}{
		{name: "signed opaque entry", method: "wxpay", payType: "qrcode", entry: "https://cashier.example/pay/opaque", valid: true},
		{name: "wrong signature", method: "wxpay", payType: "qrcode", entry: "https://cashier.example/pay/opaque", corrupt: true},
		{name: "unsigned response", method: "wxpay", payType: "qrcode", entry: "https://cashier.example/pay/opaque", md5: true},
		{name: "signed Alipay authorization entry", method: "alipay", payType: "qrcode", entry: "https://cashier.example/pay/opaque", valid: true},
		{name: "other response type", method: "wxpay", payType: "jump", entry: "https://cashier.example/pay/opaque"},
		{name: "wrong merchant order", method: "wxpay", payType: "qrcode", entry: "https://cashier.example/pay/opaque", outTradeNo: "other-order"},
		{name: "unknown origin", method: "wxpay", payType: "qrcode", entry: "https://cashier.example.attacker.example/pay/opaque"},
		{name: "private address", method: "wxpay", payType: "qrcode", entry: "https://127.0.0.1/pay/opaque"},
		{name: "localhost", method: "wxpay", payType: "qrcode", entry: "https://localhost/pay/opaque"},
		{name: "credentials", method: "wxpay", payType: "qrcode", entry: "https://user:secret@cashier.example/pay/opaque"},
		{name: "fragment", method: "wxpay", payType: "qrcode", entry: "https://cashier.example/pay/opaque#fragment"},
		{name: "non TLS", method: "wxpay", payType: "qrcode", entry: "http://cashier.example/pay/opaque"},
		{name: "nonstandard port", method: "wxpay", payType: "qrcode", entry: "https://cashier.example:8443/pay/opaque"},
	} {
		t.Run(row.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				fields := map[string]string{"code": "0", "trade_no": "gateway-order", "pay_type": row.payType, "pay_info": row.entry}
				if row.outTradeNo != "" {
					fields["out_trade_no"] = row.outTradeNo
				}
				if row.md5 {
					fields["code"] = "1"
				} else {
					signed, signErr := platform.SignParams(fields)
					require.NoError(t, signErr)
					fields = signed
				}
				if row.corrupt {
					fields["pay_info"] += "-changed"
				}
				body, marshalErr := common.Marshal(fields)
				require.NoError(t, marshalErr)
				_, _ = w.Write(body)
			}))
			defer server.Close()
			configureEpayQRTest(t, server.URL, server.Client().Transport)
			t.Setenv("EPAY_CASHIER_ALLOWED_ORIGINS", "https://cashier.example,https://127.0.0.1,https://localhost,https://cashier.example:8443")
			if !row.md5 {
				payment := operation_setting.GetPaymentSetting()
				payment.EpaySignType, payment.EpayMerchantPrivateKey, payment.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
			}
			callback, parseErr := url.Parse("https://app.example/notify")
			require.NoError(t, parseErr)
			instruction, requestErr := requestEpayQR(context.Background(), GetEpayClient(), &epay.PurchaseArgs{Type: row.method, ServiceTradeNo: "merchant-order", Name: "fixture", Money: "2.00", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}, "127.0.0.1")
			if row.valid {
				require.NoError(t, requestErr)
				assert.Equal(t, row.entry, instruction.redirectURL)
				assert.Empty(t, instruction.qrCode)
			} else {
				require.Error(t, requestErr)
				assert.Empty(t, instruction.redirectURL)
				assert.NotContains(t, requestErr.Error(), row.entry)
			}
			assert.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestEpayQRRedirectIsLocalUntilExplicitPendingOrderPost(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "redirect-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://fixture.example")
	require.NoError(t, err)
	entry := "https://cashier.example/pay/opaque?token=private-fixture"
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		require.NoError(t, r.ParseForm())
		signed, signErr := platform.SignParams(map[string]string{"code": "0", "trade_no": "gateway-order", "out_trade_no": r.PostForm.Get("out_trade_no"), "pay_type": "qrcode", "pay_info": entry})
		require.NoError(t, signErr)
		body, marshalErr := common.Marshal(signed)
		require.NoError(t, marshalErr)
		_, _ = w.Write(body)
	}))
	defer server.Close()
	configureEpayQRTest(t, "https://fixture.example", server.Client().Transport)
	payment := operation_setting.GetPaymentSetting()
	payment.EpaySignType, payment.EpayMerchantPrivateKey, payment.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
	t.Setenv("EPAY_CASHIER_ALLOWED_ORIGINS", "https://cashier.example")
	plan := model.SubscriptionPlan{Title: "redirect-plan", PriceAmount: 2, Enabled: true, DurationUnit: "month", DurationValue: 1}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	for _, testCase := range []struct{ method, kind, name string }{
		{"wxpay", "topup", "topup"}, {"wxpay", "subscription", "subscription"},
		{"alipay", "topup", "alipay/topup"}, {"alipay", "subscription", "alipay/subscription"},
	} {
		kind, method := testCase.kind, testCase.method
		t.Run(testCase.name, func(t *testing.T) {
			handler, body := gin.HandlerFunc(RequestEpay), fmt.Sprintf(`{"amount":2,"payment_method":%q}`, method)
			if kind == "subscription" {
				handler, body = SubscriptionRequestEpay, fmt.Sprintf(`{"plan_id":%d,"payment_method":%q}`, plan.Id, method)
			}
			before := calls.Load()
			published := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", body, handler)
			var result struct {
				Success bool
				Data    epayQROrder
			}
			require.NoError(t, common.Unmarshal(published.Body.Bytes(), &result))
			require.True(t, result.Success)
			tradeNo := result.Data.OrderID
			assert.Equal(t, kind, result.Data.Kind)
			assert.Equal(t, "2.00", result.Data.Amount)
			assert.Equal(t, before, calls.Load())
			assert.Equal(t, "browser_submit", result.Data.Action)
			assert.Empty(t, result.Data.QRCode)
			assert.InDelta(t, time.Now().Add(5*time.Minute).Unix(), result.Data.ActionExpiresAt, 2)
			assert.NotContains(t, published.Body.String(), "cashier.example")
			assert.NotContains(t, published.Body.String(), "private-fixture")
			claims := &epayViewClaims{}
			parsed, _, parseErr := new(jwt.Parser).ParseUnverified(result.Data.Ticket, claims)
			require.NoError(t, parseErr)
			claimsJSON, marshalErr := common.Marshal(parsed.Claims)
			require.NoError(t, marshalErr)
			assert.NotContains(t, string(claimsJSON), "cashier.example")
			assert.NotContains(t, string(claimsJSON), "private-fixture")
			viewBody, marshalErr := common.Marshal(map[string]string{"ticket": result.Data.Ticket})
			require.NoError(t, marshalErr)
			view := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/payment/view", string(viewBody), GetEpayPaymentView)
			assert.Contains(t, view.Body.String(), `"action":"browser_submit"`)
			assert.NotContains(t, view.Body.String(), "cashier.example")
			post := func(ticket string, tenant int, origin string) *httptest.ResponseRecorder {
				writer := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(writer)
				c.Request = httptest.NewRequest(http.MethodPost, "/app/payment/continue?url=https://attacker.example", strings.NewReader(url.Values{"ticket": {ticket}}.Encode()))
				c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				c.Request.Header.Set("Origin", origin)
				if tenant > 0 {
					c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: tenant}))
				}
				ContinueEpayPayment(c)
				c.Writer.WriteHeaderNow()
				return writer
			}
			continued := post(result.Data.Ticket, 0, "https://app.example")
			assert.Equal(t, http.StatusSeeOther, continued.Code)
			target, targetErr := url.Parse(continued.Header().Get("Location"))
			require.NoError(t, targetErr)
			assert.Equal(t, "https", target.Scheme)
			assert.Equal(t, "fixture.example", target.Host)
			assert.Equal(t, "/api/pay/submit", target.Path)
			assert.Equal(t, "2.00", target.Query().Get("money"))
			assert.Equal(t, method, target.Query().Get("type"))
			assert.Equal(t, tradeNo, target.Query().Get("out_trade_no"))
			values := map[string]string{}
			for key := range target.Query() {
				values[key] = target.Query().Get(key)
			}
			verified, verifyErr := platform.Verify(values)
			require.NoError(t, verifyErr)
			assert.True(t, verified.VerifyStatus)
			assert.Empty(t, continued.Body.String())
			assert.Equal(t, "no-store", continued.Header().Get("Cache-Control"))
			assert.Equal(t, "no-referrer", continued.Header().Get("Referrer-Policy"))
			previousPartner := operation_setting.EpayId
			t.Cleanup(func() { operation_setting.EpayId = previousPartner })
			operation_setting.EpayId = "changed-fixture-merchant"
			merchantChanged := post(result.Data.Ticket, 0, "https://app.example")
			assert.Equal(t, http.StatusGone, merchantChanged.Code)
			assert.Empty(t, merchantChanged.Header().Get("Location"))
			view = epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/payment/view", string(viewBody), GetEpayPaymentView)
			assert.Contains(t, view.Body.String(), `"status":"pending"`)
			assert.NotContains(t, view.Body.String(), `"action":"browser_submit"`)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Zero(t, user.Quota)
			operation_setting.EpayId = previousPartner
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket+"tampered", 0, "https://app.example").Code)
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket, 7, "https://app.example").Code)
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket, 0, "https://attacker.example").Code)
			nullOrigin := post(result.Data.Ticket, 0, "null")
			assert.Equal(t, http.StatusNotFound, nullOrigin.Code)
			assert.Empty(t, nullOrigin.Header().Get("Location"))
			require.NoError(t, db.Model(&user).Update("status", common.UserStatusDisabled).Error)
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket, 0, "https://app.example").Code)
			require.NoError(t, db.Model(&user).Update("status", common.UserStatusEnabled).Error)
			previousAddress := operation_setting.PayAddress
			operation_setting.PayAddress = "https://changed-fixture.example"
			assert.Equal(t, http.StatusGone, post(result.Data.Ticket, 0, "https://app.example").Code)
			operation_setting.PayAddress = previousAddress
			originalOrder := claims.OrderID
			claims.OrderID = "another-order"
			wrongOrder, signErr := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(epayViewSigningKey())
			require.NoError(t, signErr)
			assert.Equal(t, http.StatusNotFound, post(wrongOrder, 0, "https://app.example").Code)
			claims.OrderID = originalOrder
			cached, found, cacheErr := getEpayRedirectCache().Get(claims.ContinueID)
			require.NoError(t, cacheErr)
			require.True(t, found)
			cached.ExpiresAt = time.Now().Add(-time.Second).Unix()
			require.NoError(t, getEpayRedirectCache().SetWithTTL(claims.ContinueID, cached, time.Minute))
			assert.Equal(t, http.StatusGone, post(result.Data.Ticket, 0, "https://app.example").Code)
			view = epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/payment/view", string(viewBody), GetEpayPaymentView)
			assert.NotContains(t, view.Body.String(), `"action":"browser_submit"`)
			cached.ExpiresAt = time.Now().Add(time.Minute).Unix()
			require.NoError(t, getEpayRedirectCache().SetWithTTL(claims.ContinueID, cached, time.Minute))
			table := &model.TopUp{}
			if kind == "subscription" {
				require.NoError(t, db.Model(&model.SubscriptionOrder{}).Where("trade_no = ?", tradeNo).Update("status", common.TopUpStatusSuccess).Error)
			} else {
				require.NoError(t, db.Model(table).Where("trade_no = ?", tradeNo).Update("status", common.TopUpStatusSuccess).Error)
			}
			assert.Equal(t, http.StatusGone, post(result.Data.Ticket, 0, "https://app.example").Code)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Zero(t, user.Quota)
		})
	}

}

func configureEpayQRTest(t *testing.T, address string, transport http.RoundTripper) {
	t.Helper()
	oldAddress, oldID, oldKey := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey
	oldSign := *operation_setting.GetPaymentSetting()
	oldMethods, oldPrice := operation_setting.PayMethods, operation_setting.Price
	oldCallback, oldServer, oldTransport := operation_setting.CustomCallbackAddress, system_setting.ServerAddress, epayQRTransport
	t.Cleanup(func() {
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = oldAddress, oldID, oldKey
		*operation_setting.GetPaymentSetting() = oldSign
		operation_setting.PayMethods, operation_setting.Price = oldMethods, oldPrice
		operation_setting.CustomCallbackAddress, system_setting.ServerAddress, epayQRTransport = oldCallback, oldServer, oldTransport
	})
	operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = address, "fixture-merchant", "fixture-key"
	operation_setting.GetPaymentSetting().EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.GetPaymentSetting().AmountOptions = []int{2, 20}
	operation_setting.PayMethods = []map[string]string{{"type": "alipay", "name": "Alipay"}, {"type": "wxpay", "name": "WeChat"}, {"type": "usdt", "name": "USDT"}, {"type": "custom1", "name": "Hosted method"}}
	operation_setting.Price = 1
	operation_setting.CustomCallbackAddress, system_setting.ServerAddress = "", "https://app.example"
	epayQRTransport = transport
}

func setupEpayQRDatabaseTest(t *testing.T) *gorm.DB {
	t.Helper()
	confirmPaymentComplianceForTest(t)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousMaster, previousSQLite := common.IsMasterNode, common.SQLitePath
	previousRedis, previousMemory, previousBatch := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled
	common.IsMasterNode = true
	common.SQLitePath = t.TempDir() + "/payment.db"
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = false, false, false
	dsn := "local"
	fixtureDatabase := fmt.Sprintf("epay_%x", time.Now().UnixNano())
	var adminDialector gorm.Dialector
	var quotedDatabase string
	switch os.Getenv("TEST_SECURITY_DIALECT") {
	case "mysql":
		configured := os.Getenv("TEST_MYSQL_DSN")
		require.NotEmpty(t, configured, "MySQL regression requires TEST_MYSQL_DSN")
		adminDialector = mysql.Open(configured)
		config, err := mysqlDriver.ParseDSN(configured)
		require.NoError(t, err)
		config.DBName = fixtureDatabase
		dsn = config.FormatDSN()
		quotedDatabase = "`" + fixtureDatabase + "`"
	case "postgres":
		configured := os.Getenv("TEST_POSTGRES_DSN")
		require.NotEmpty(t, configured, "PostgreSQL regression requires TEST_POSTGRES_DSN")
		adminDialector = postgres.Open(configured)
		config, err := url.Parse(configured)
		require.NoError(t, err)
		config.Path, config.RawPath = "/"+fixtureDatabase, ""
		dsn = config.String()
		quotedDatabase = `"` + fixtureDatabase + `"`
	}
	if adminDialector != nil {
		admin, err := gorm.Open(adminDialector, &gorm.Config{})
		require.NoError(t, err)
		sqlAdmin, err := admin.DB()
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, sqlAdmin.Close()) })
		// Only this generated fixture-owned database is created or dropped.
		// Using its DSN also isolates real InitDB restarts and raw table queries.
		require.NoError(t, admin.Exec("CREATE DATABASE "+quotedDatabase).Error)
		t.Cleanup(func() { assert.NoError(t, admin.Exec("DROP DATABASE "+quotedDatabase).Error) })
	}
	t.Setenv("SQL_DSN", dsn)
	t.Setenv("LOG_SQL_DSN", "")
	// A new installation follows the real master initialization path. This
	// initializes SQL identifier quoting and its durable auth-data key.
	require.NoError(t, model.InitDB())
	db := model.DB
	model.LOG_DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.IsMasterNode, common.SQLitePath = previousMaster, previousSQLite
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled = previousRedis, previousMemory, previousBatch
		common.SetDatabaseTypes(previousMain, previousLog)
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	return db
}

func epayQRRequest(t *testing.T, userID, tenantID, identityTenantID int, method, target, body string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if tenantID > 0 {
		request = request.WithContext(service.WithSubsiteTenant(request.Context(), &service.SubsiteTenant{ID: tenantID}))
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = request
	c.Set("id", userID)
	c.Set("user_subsite_id", identityTenantID)
	if strings.HasPrefix(target, "/orders/") {
		c.Params = gin.Params{{Key: "trade_no", Value: strings.Split(strings.TrimPrefix(target, "/orders/"), "?")[0]}}
	}
	handler(c)
	return recorder
}

func TestEpayNativeQRRejectsGatewayPagesAndRedirectPayloads(t *testing.T) {
	for _, row := range []struct {
		method, value string
		valid         bool
	}{
		{"alipay", "https://qr.alipay.com/native-order", true},
		{"wxpay", "weixin://wxpay/bizpayurl?pr=Native_123", true},
		{"wxpay", "https://wxaurl.cn/native-order", true},
		{"wxpay", "https://wxmpurl.cn/pay/native-order", true},
		{"wxpay", "weixin://dl/business/?t=Native_123", true},
		{"wxpay", "https://weixin.qq.com/q/Native_123", true},
		{"wxpay", "https://wxp.tenpay.com/f2f?t=Native_123", true},
		{"wxpay", "https://wxaurl.cn/order?redirect=https://private-gateway.example", false},
		{"wxpay", "weixin://dl/business/?t=https%3A%2F%2Fprivate-gateway.example", false},
		{"alipay", "https://private-gateway.example/pay/order", false},
		{"alipay", "https://qr.alipay.com.private-gateway.example/order", false},
		{"alipay", "https://qr.alipay.com/order?return_url=https://private-gateway.example", false},
		{"alipay", "https://qr.alipay.com/order#private-gateway.example", false},
		{"alipay", "https://private-gateway.example/qr.png", false},
		{"wxpay", "weixin://wxpay/bizpayurl?pr=token&redirect=https://private-gateway.example", false},
		{"wxpay", "weixin://wxpay/bizpayurl?pr=https%3A%2F%2Fprivate-gateway.example", false},
		{"custom1", "https://qr.alipay.com/order", false},
	} {
		assert.Equal(t, row.valid, nativeEpayQR(row.method, row.value), row.value)
	}
}

func TestEpayQRPaymentErrorsExposeStableCodeAndUserMessage(t *testing.T) {
	confirmPaymentComplianceForTest(t)
	for _, handler := range []gin.HandlerFunc{RequestEpay, SubscriptionRequestEpay} {
		response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/create", `{`, handler)
		assert.Contains(t, response.Body.String(), `"code":"payment_request_failed"`)
		assert.Contains(t, response.Body.String(), `"message":"Invalid parameters"`)
		assert.Contains(t, response.Body.String(), `"success":false`)
	}
	response := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/create", `{}`, func(c *gin.Context) {
		paymentError(c, fmt.Errorf("private_gateway_failure: https://private-gateway.example?secret=fixture"))
	})
	assert.Contains(t, response.Body.String(), `"message":"Payment request failed"`)
	assert.NotContains(t, response.Body.String(), "private_gateway_failure")
	assert.NotContains(t, response.Body.String(), "secret")
}

func TestEpayQRCreatePersistsBeforeGatewayAndCreditsOnlyVerifiedCallback(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "qr-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/mapi.php", r.URL.Path)
		assert.NoError(t, r.ParseForm())
		var order model.TopUp
		assert.NoError(t, db.Where("trade_no = ?", r.PostForm.Get("out_trade_no")).First(&order).Error)
		assert.Equal(t, common.TopUpStatusPending, order.Status)
		assert.Equal(t, "2.00", r.PostForm.Get("money"))
		assert.Equal(t, "fixture-merchant", r.PostForm.Get("pid"))
		_, _ = w.Write([]byte(`{"code":1,"qrcode":"https://qr.alipay.com/native-order","payurl":"https://private-gateway.example/unused","msg":"private diagnostics"}`))
	}))
	defer server.Close()
	configureEpayQRTest(t, "https://fixture.example", server.Client().Transport)
	response := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", `{"amount":2,"payment_method":"alipay"}`, RequestEpay)
	var result struct {
		Message string
		Data    epayQROrder
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.Equal(t, "success", result.Message)
	assert.Equal(t, "pending", result.Data.Status)
	assert.Empty(t, result.Data.QRCode)
	assert.Equal(t, "browser_submit", result.Data.Action)
	assert.Zero(t, calls.Load())
	for _, private := range []string{"fixture.example", server.URL, "fixture-merchant", "fixture-key", "private diagnostics", "payurl", "\"sign\""} {
		assert.NotContains(t, response.Body.String(), private)
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota)
	pending := epayQRRequest(t, user.Id, 0, 0, http.MethodGet, "/orders/"+result.Data.OrderID+"?kind=topup", "", GetEpayQROrder)
	assert.Contains(t, pending.Body.String(), `"status":"pending"`)

	params, err := GetEpayClient().SignParams(map[string]string{"out_trade_no": result.Data.OrderID, "trade_no": "fixture-payment", "trade_status": epay.StatusTradeSuccess, "type": "alipay", "money": "2.00"})
	require.NoError(t, err)
	for _, signature := range []string{"invalid", params["sign"], params["sign"]} {
		values := url.Values{}
		for key, value := range params {
			values.Set(key, value)
		}
		values.Set("sign", signature)
		writer := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(writer)
		c.Request = httptest.NewRequest(http.MethodPost, "/notify", strings.NewReader(values.Encode()))
		c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		EpayNotify(c)
		if signature == "invalid" {
			assert.Equal(t, "fail", writer.Body.String())
		} else {
			assert.Equal(t, "success", writer.Body.String())
		}
	}
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, int(2*common.QuotaPerUnit), user.Quota)
	paid := epayQRRequest(t, user.Id, 0, 0, http.MethodGet, "/orders/"+result.Data.OrderID+"?kind=topup", "", GetEpayQROrder)
	assert.Contains(t, paid.Body.String(), `"status":"success"`)
	assert.NotContains(t, paid.Body.String(), "fixture-payment")
}

func TestEpayQRUnusableReplyKeepsOnePendingOrderWithoutRedirectOrRetry(t *testing.T) {
	for _, mode := range []string{"private_url", "html", "redirect", "provider_error"} {
		t.Run(mode, func(t *testing.T) {
			db := setupEpayQRDatabaseTest(t)
			user := model.User{Username: "qr-" + mode, Group: "default", Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&user).Error)
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch mode {
				case "private_url":
					_, _ = w.Write([]byte(`{"code":1,"qrcode":"https://private-gateway.example/qr.png","payurl":"https://private-gateway.example/checkout"}`))
				case "html":
					_, _ = w.Write([]byte("<html>private-gateway.example fixture-key</html>"))
				case "redirect":
					http.Redirect(w, r, "https://private-gateway.example/checkout", http.StatusFound)
				default:
					_, _ = w.Write([]byte(`{"code":-1,"msg":"https://private-gateway.example secret=fixture-key"}`))
				}
			}))
			defer server.Close()
			configureEpayQRTest(t, server.URL, server.Client().Transport)
			response := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", `{"amount":2,"payment_method":"usdt"}`, RequestEpay)
			var result struct {
				Message string
				Order   epayQROrder
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.Equal(t, "Failed to start payment", result.Message)
			assert.Contains(t, response.Body.String(), `"code":"payment_creation_unresolved"`)
			require.NotEmpty(t, result.Order.OrderID)
			assert.Equal(t, "pending", result.Order.Status)
			assert.Empty(t, result.Order.QRCode)
			assert.NotContains(t, response.Body.String(), "private-gateway")
			assert.NotContains(t, response.Body.String(), "fixture-key")
			assert.Empty(t, response.Header().Get("Location"))
			assert.EqualValues(t, 1, calls.Load())
			var rows []model.TopUp
			require.NoError(t, db.Find(&rows).Error)
			require.Len(t, rows, 1)
			assert.Equal(t, result.Order.OrderID, rows[0].TradeNo)
			assert.Equal(t, common.TopUpStatusPending, rows[0].Status)
		})
	}
}

func TestEpayQRRSABusinessRejectionDoesNotPublishPaymentMaterials(t *testing.T) {
	merchantPrivate, _ := newEpayRSAKeyPairForTest(t)
	_, platformPublic := newEpayRSAKeyPairForTest(t)
	for _, row := range []struct {
		name, body, code string
	}{
		{"amount limit", `{"code":-2,"msg":"当前支付方式单笔最大限额为20元，请选择其他支付方式！（code=-1）","pay_info":"https://private-gateway.example/secret"}`, "payment_amount_limit"},
		{"string amount limit", `{"code":"-2","msg":"当前支付方式单笔最小限额为1元","qrcode":"https://qr.alipay.com/untrusted"}`, "payment_amount_limit"},
		{"other rejection", `{"code":-2,"msg":"private-gateway.example fixture-secret"}`, "payment_creation_unresolved"},
		{"unsigned success with limit text", `{"code":0,"msg":"单笔最大限额为20元","qrcode":"https://qr.alipay.com/untrusted"}`, "payment_creation_unresolved"},
	} {
		t.Run(row.name, func(t *testing.T) {
			db := setupEpayQRDatabaseTest(t)
			user := model.User{Username: "business-rejection", Group: "default", Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(&user).Error)
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = w.Write([]byte(row.body))
			}))
			defer server.Close()
			configureEpayQRTest(t, server.URL, server.Client().Transport)
			payment := operation_setting.GetPaymentSetting()
			payment.EpaySignType, payment.EpayMerchantPrivateKey, payment.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
			response := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", `{"amount":2,"payment_method":"usdt"}`, RequestEpay)
			var result struct {
				Success bool
				Code    string
				Order   epayQROrder
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success)
			assert.Equal(t, row.code, result.Code)
			assert.Empty(t, result.Order.QRCode)
			assert.Empty(t, result.Order.Action)
			assert.NotContains(t, response.Body.String(), "private-gateway.example")
			assert.NotContains(t, response.Body.String(), "fixture-secret")
			assert.NotContains(t, response.Body.String(), "untrusted")
			assert.EqualValues(t, 1, calls.Load())
			var orders []model.TopUp
			require.NoError(t, db.Find(&orders).Error)
			require.Len(t, orders, 1)
			assert.Equal(t, common.TopUpStatusPending, orders[0].Status)
		})
	}
}

func TestEpayQRRSAResponseMustVerifyBeforePublishing(t *testing.T) {
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	platformPrivate, platformPublic := newEpayRSAKeyPairForTest(t)
	platform, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", SignType: epay.SignTypeRSA, MerchantPrivateKey: platformPrivate, PlatformPublicKey: merchantPublic}, "https://fixture.example")
	require.NoError(t, err)
	corrupt := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/pay/create", r.URL.Path)
		assert.NoError(t, r.ParseForm())
		values := map[string]string{}
		for key := range r.PostForm {
			values[key] = r.PostForm.Get(key)
		}
		verified, verifyErr := platform.Verify(values)
		assert.NoError(t, verifyErr)
		assert.True(t, verified.VerifyStatus)
		signed, signErr := platform.SignParams(map[string]string{"code": "0", "pay_type": "scan", "pay_info": "weixin://wxpay/bizpayurl?pr=Native_123"})
		assert.NoError(t, signErr)
		if corrupt {
			signed["pay_info"] = "weixin://wxpay/bizpayurl?pr=Changed"
		}
		body, marshalErr := common.Marshal(signed)
		assert.NoError(t, marshalErr)
		_, _ = w.Write(body)
	}))
	defer server.Close()
	configureEpayQRTest(t, server.URL, server.Client().Transport)
	payment := operation_setting.GetPaymentSetting()
	payment.EpaySignType, payment.EpayMerchantPrivateKey, payment.EpayPlatformPublicKey = epay.SignTypeRSA, merchantPrivate, platformPublic
	callback, err := url.Parse("https://app.example/notify")
	require.NoError(t, err)
	args := &epay.PurchaseArgs{Type: "wxpay", ServiceTradeNo: "fixture-order", Name: "Top up", Money: "2.00", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}
	qr, err := requestEpayQR(context.Background(), GetEpayClient(), args, "127.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, "weixin://wxpay/bizpayurl?pr=Native_123", qr.qrCode)
	corrupt = true
	qr, err = requestEpayQR(context.Background(), GetEpayClient(), args, "127.0.0.1")
	require.Error(t, err)
	assert.Empty(t, qr.qrCode)
	assert.NotContains(t, err.Error(), server.URL)
}

func TestEpayQROrderOwnershipDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		if selected := os.Getenv("TEST_SECURITY_DIALECT"); selected != "" && selected != dialect {
			continue
		}
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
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
			default:
				driver = sqlite.Open(":memory:")
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: fmt.Sprintf("qr_%x_", uint32(time.Now().UnixNano()))}})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			previous := model.DB
			model.DB = db
			t.Cleanup(func() {
				model.DB = previous
				assert.NoError(t, db.Migrator().DropTable(&model.TopUp{}, &model.SubscriptionOrder{}))
				assert.NoError(t, sqlDB.Close())
			})
			require.NoError(t, db.AutoMigrate(&model.TopUp{}, &model.SubscriptionOrder{}))
			topUp := model.TopUp{UserId: 41, TradeNo: "owner-order", Money: 1.25, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "alipay", Status: common.TopUpStatusPending}
			subscription := model.SubscriptionOrder{UserId: 41, TradeNo: "subscription-order", Money: 2.50, PaymentProvider: model.PaymentProviderEpay, PaymentMethod: "wxpay", Status: common.TopUpStatusSuccess}
			require.NoError(t, db.Create(&topUp).Error)
			require.NoError(t, db.Create(&subscription).Error)
			for _, row := range []struct {
				user, tenant, identity int
				path                   string
				want                   int
			}{
				{41, 0, 0, "/orders/owner-order?kind=topup", http.StatusOK},
				{42, 0, 0, "/orders/owner-order?kind=topup", http.StatusNotFound},
				{41, 7, 0, "/orders/owner-order?kind=topup", http.StatusNotFound},
				{41, 0, 7, "/orders/owner-order?kind=topup", http.StatusNotFound},
				{41, 7, 7, "/orders/subscription-order?kind=subscription", http.StatusOK},
				{41, 7, 7, "/orders/owner-order?kind=subscription", http.StatusNotFound},
			} {
				response := epayQRRequest(t, row.user, row.tenant, row.identity, http.MethodGet, row.path, "", GetEpayQROrder)
				assert.Equal(t, row.want, response.Code)
				assert.NotContains(t, response.Body.String(), "refund_provider_binding")
				assert.NotContains(t, response.Body.String(), "verified_event_receipt")
			}
		})
	}
}
