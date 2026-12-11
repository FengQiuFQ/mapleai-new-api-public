package controller

import (
	"context"
	"errors"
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
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

func epayBrowserPostFormForTest(t *testing.T, response *httptest.ResponseRecorder) (*url.URL, url.Values) {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code)
	assert.Empty(t, response.Header().Get("Location"))
	assert.Contains(t, response.Header().Get("Content-Type"), "text/html")
	doc, err := html.Parse(strings.NewReader(response.Body.String()))
	require.NoError(t, err)
	var target *url.URL
	fields := url.Values{}
	var nonce string
	scripts := 0
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		attrs := map[string]string{}
		for _, attr := range node.Attr {
			attrs[attr.Key] = attr.Val
		}
		switch node.Data {
		case "form":
			require.Nil(t, target)
			assert.Equal(t, "post", attrs["method"])
			target, err = url.Parse(attrs["action"])
			require.NoError(t, err)
		case "input":
			assert.Equal(t, "hidden", attrs["type"])
			fields.Add(attrs["name"], attrs["value"])
		case "script":
			scripts++
			assert.Empty(t, attrs["src"])
			nonce = attrs["nonce"]
		}
	}
	require.NotNil(t, target)
	assert.Equal(t, 1, scripts)
	assert.Empty(t, target.RawQuery)
	require.NotEmpty(t, nonce)
	assert.Contains(t, response.Header().Get("Content-Security-Policy"), "script-src 'nonce-"+nonce+"'")
	assert.NotContains(t, response.Header().Get("Content-Security-Policy"), "unsafe-inline")
	return target, fields
}

func TestEpayQRBrowserSubmitSignsWithoutCallingGateway(t *testing.T) {
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	_, platformPublic := newEpayRSAKeyPairForTest(t)
	callback, err := url.Parse("https://app.example/notify")
	require.NoError(t, err)
	for _, signType := range []string{epay.SignTypeMD5, epay.SignTypeRSA} {
		for _, method := range []string{"alipay", "wxpay"} {
			t.Run(signType+"/"+method, func(t *testing.T) {
				client, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", Key: "fixture-secret", SignType: signType, MerchantPrivateKey: merchantPrivate, PlatformPublicKey: platformPublic}, "https://fixture.example/base/api/pay/create")
				require.NoError(t, err)
				original := client.BaseUrl.String()
				old := epayQRTransport
				epayQRTransport = emailHTTPTransport(func(*http.Request) (*http.Response, error) {
					t.Error("browser preparation must not call the gateway")
					return nil, errors.New("unexpected request")
				})
				t.Cleanup(func() { epayQRTransport = old })
				instruction, err := requestEpayPayment(context.Background(), client, &epay.PurchaseArgs{Type: method, ServiceTradeNo: "fixture-order", Name: "Top up", Money: "100.00", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}, "192.0.2.1")
				require.NoError(t, err)
				assert.True(t, instruction.browserSubmit)
				assert.Empty(t, instruction.qrCode)
				assert.Nil(t, instruction.usdt)
				assert.Equal(t, original, client.BaseUrl.String())
				target, err := url.Parse(instruction.redirectURL)
				require.NoError(t, err)
				path := "/base/submit.php"
				assert.Equal(t, "https", target.Scheme)
				assert.Equal(t, "fixture.example", target.Host)
				assert.Equal(t, path, target.Path)
				assert.Equal(t, "100.00", target.Query().Get("money"))
				assert.Equal(t, method, target.Query().Get("type"))
				assert.Empty(t, target.Query().Get("clientip"))
				assert.NotContains(t, target.String(), "fixture-secret")
				verify := &epay.Client{Config: &epay.Config{SignType: signType, Key: "fixture-secret", PlatformPublicKey: merchantPublic}}
				fields := map[string]string{}
				for key, values := range target.Query() {
					require.Len(t, values, 1)
					fields[key] = values[0]
				}
				result, err := verify.Verify(fields)
				require.NoError(t, err)
				assert.True(t, result.VerifyStatus)
			})
		}
	}
}

func TestEpayQRBrowserSubmitSignsNativeFormLineEndings(t *testing.T) {
	merchantPrivate, merchantPublic := newEpayRSAKeyPairForTest(t)
	_, platformPublic := newEpayRSAKeyPairForTest(t)
	callback, err := url.Parse("https://app.example/notify")
	require.NoError(t, err)
	for _, signType := range []string{epay.SignTypeMD5, epay.SignTypeRSA} {
		t.Run(signType, func(t *testing.T) {
			client, err := epay.NewClient(&epay.Config{PartnerID: "fixture-merchant", Key: "fixture-secret", SignType: signType, MerchantPrivateKey: merchantPrivate, PlatformPublicKey: platformPublic}, "https://fixture.example")
			require.NoError(t, err)
			args := &epay.PurchaseArgs{Type: "alipay", ServiceTradeNo: "fixture-newlines", Name: "Pro\nAnnual\rMonthly\r\nPlan", Money: "100.00", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}
			instruction, err := requestEpayPayment(context.Background(), client, args, "192.0.2.1")
			require.NoError(t, err)
			assert.Equal(t, "Pro\nAnnual\rMonthly\r\nPlan", args.Name, "do not mutate the stored subscription title")
			target, err := url.Parse(instruction.redirectURL)
			require.NoError(t, err)
			fields := target.Query()
			assert.Equal(t, "Pro\r\nAnnual\r\nMonthly\r\nPlan", fields.Get("name"))
			// A native URL-encoded form serializes every line break as CRLF.
			// Verify the signature against those submitted bytes, not the DOM.
			serialized := url.Values{}
			for key, values := range fields {
				for _, value := range values {
					lines := strings.ReplaceAll(strings.ReplaceAll(value, "\r\n", "\n"), "\r", "\n")
					serialized.Add(key, strings.Join(strings.Split(lines, "\n"), "\r\n"))
				}
			}
			posted, err := url.ParseQuery(serialized.Encode())
			require.NoError(t, err)
			params := map[string]string{}
			for key := range posted {
				params[key] = posted.Get(key)
			}
			verify := &epay.Client{Config: &epay.Config{SignType: signType, Key: "fixture-secret", PlatformPublicKey: merchantPublic}}
			result, err := verify.Verify(params)
			require.NoError(t, err)
			assert.True(t, result.VerifyStatus)
		})
	}
}

func TestEpayQRBrowserSubmitPublishesSignedCheckoutWithoutLocalPage(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "browser-submit-owner", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	configureEpayQRTest(t, "https://fixture.example", nil)
	callback, err := url.Parse("https://app.example/notify")
	require.NoError(t, err)
	for _, method := range []string{"alipay", "wxpay"} {
		t.Run(method, func(t *testing.T) {
			tradeNo := "browser-" + method
			require.NoError(t, db.Create(&model.TopUp{UserId: user.Id, TradeNo: tradeNo, PaymentMethod: method, PaymentProvider: model.PaymentProviderEpay, Money: 100, Status: common.TopUpStatusPending}).Error)
			instruction, err := requestEpayPayment(context.Background(), GetEpayClient(), &epay.PurchaseArgs{Type: method, ServiceTradeNo: tradeNo, Name: `Top up "+/<></script><script>alert(1)</script>`, Money: "100.00", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}, "192.0.2.1")
			require.NoError(t, err)
			published := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(published)
			c.Request = httptest.NewRequest(http.MethodPost, "/create", nil)
			c.Set("id", user.Id)
			publishEpayPayment(c, epayQROrder{OrderID: tradeNo, Kind: "topup", Amount: "100.00", Currency: "CNY", PaymentMethod: method, Status: common.TopUpStatusPending, redirectURL: instruction.redirectURL, browserSubmit: instruction.browserSubmit}, nil)
			var result struct {
				Success bool
				Data    epayQROrder
			}
			require.NoError(t, common.Unmarshal(published.Body.Bytes(), &result))
			require.True(t, result.Success)
			assert.Equal(t, "browser_submit", result.Data.Action)
			var checkout struct {
				Data struct {
					CheckoutURL string `json:"checkout_url"`
				}
			}
			require.NoError(t, common.Unmarshal(published.Body.Bytes(), &checkout))
			assert.Equal(t, instruction.redirectURL, checkout.Data.CheckoutURL)
			assert.InDelta(t, time.Now().Add(epayRedirectTTL).Unix(), result.Data.ActionExpiresAt, 2)
			for _, private := range []string{"fixture-key", "merchant_private_key", "platform_public_key"} {
				assert.NotContains(t, published.Body.String(), private)
			}
			claims := &epayViewClaims{}
			_, _, err = new(jwt.Parser).ParseUnverified(result.Data.Ticket, claims)
			require.NoError(t, err)
			body, err := common.Marshal(claims)
			require.NoError(t, err)
			assert.NotContains(t, string(body), "fixture.example")
			viewBody, err := common.Marshal(map[string]string{"ticket": result.Data.Ticket})
			require.NoError(t, err)
			view := epayQRRequest(t, 0, 0, 0, http.MethodPost, "/api/payment/view", string(viewBody), GetEpayPaymentView)
			assert.Contains(t, view.Body.String(), `"action":"browser_submit"`)
			var resumed struct{ Data epayQROrder }
			require.NoError(t, common.Unmarshal(view.Body.Bytes(), &resumed))
			assert.Equal(t, instruction.redirectURL, resumed.Data.CheckoutURL)
			post := func(ticket string, tenant int, origin string) *httptest.ResponseRecorder {
				writer := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(writer)
				ctx.Request = httptest.NewRequest(http.MethodPost, "/app/payment/continue", strings.NewReader(url.Values{"ticket": {ticket}}.Encode()))
				ctx.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				ctx.Request.Header.Set("Origin", origin)
				if tenant != 0 {
					ctx.Request = ctx.Request.WithContext(service.WithSubsiteTenant(ctx.Request.Context(), &service.SubsiteTenant{ID: tenant}))
				}
				ContinueEpayPayment(ctx)
				ctx.Writer.WriteHeaderNow()
				return writer
			}
			navigation := post(result.Data.Ticket, 0, "https://app.example")
			target, fields := epayBrowserPostFormForTest(t, navigation)
			expected, err := url.Parse(instruction.redirectURL)
			require.NoError(t, err)
			assert.Equal(t, expected.Query(), fields)
			expected.RawQuery = ""
			assert.Equal(t, expected.String(), target.String())
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket+"tampered", 0, "https://app.example").Code)
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket, 7, "https://app.example").Code)
			assert.Equal(t, http.StatusNotFound, post(result.Data.Ticket, 0, "https://attacker.example").Code)
			entry, ok, err := getEpayRedirectCache().Get(claims.ContinueID)
			require.NoError(t, err)
			require.True(t, ok)
			entry.ExpiresAt = time.Now().Add(-time.Second).Unix()
			require.NoError(t, getEpayRedirectCache().SetWithTTL(claims.ContinueID, entry, time.Minute))
			assert.Equal(t, http.StatusGone, post(result.Data.Ticket, 0, "https://app.example").Code)
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Zero(t, user.Quota)
		})
	}
}

func TestEpayQRBrowserSubmitPreservesUSDTServerCreation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/mapi.php", r.URL.Path)
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "usdt", r.PostForm.Get("type"))
		assert.Equal(t, "100.00", r.PostForm.Get("money"))
		_, _ = w.Write([]byte(`{"code":-1,"msg":"fixture rejected"}`))
	}))
	defer server.Close()
	configureEpayQRTest(t, server.URL, server.Client().Transport)
	callback, err := url.Parse("https://app.example/notify")
	require.NoError(t, err)
	instruction, err := requestEpayPayment(context.Background(), GetEpayClient(), &epay.PurchaseArgs{Type: "usdt", ServiceTradeNo: "fixture-usdt", Name: "Top up", Money: "100.00", Device: epay.PC, NotifyUrl: callback, ReturnUrl: callback}, "192.0.2.1")
	require.EqualError(t, err, "provider_rejected")
	assert.False(t, instruction.browserSubmit)
	assert.Empty(t, instruction.redirectURL)
	assert.EqualValues(t, 1, calls.Load())
}

func TestEpayQRBrowserSubmitSubscriptionPersistsPendingWithoutNetwork(t *testing.T) {
	db := setupEpayQRDatabaseTest(t)
	user := model.User{Username: "browser-subscription", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	configureEpayQRTest(t, "https://fixture.example", emailHTTPTransport(func(*http.Request) (*http.Response, error) {
		t.Error("subscription browser checkout must not create remotely")
		return nil, errors.New("unexpected request")
	}))
	plan := model.SubscriptionPlan{Title: "browser-plan", PriceAmount: 100, Enabled: true, DurationUnit: "month", DurationValue: 1}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
	body, err := common.Marshal(map[string]any{"plan_id": plan.Id, "payment_method": "alipay"})
	require.NoError(t, err)
	response := epayQRRequest(t, user.Id, 0, 0, http.MethodPost, "/create", string(body), SubscriptionRequestEpay)
	var result struct {
		Success bool
		Data    epayQROrder
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success)
	assert.Equal(t, "browser_submit", result.Data.Action)
	assert.Equal(t, "100.00", result.Data.Amount)
	assert.Equal(t, "pending", result.Data.Status)
	assert.Contains(t, result.Data.CheckoutURL, "https://fixture.example/submit.php?")
	assert.NotContains(t, response.Body.String(), "fixture-key")
	var orders []model.SubscriptionOrder
	require.NoError(t, db.Find(&orders).Error)
	require.Len(t, orders, 1)
	assert.Equal(t, common.TopUpStatusPending, orders[0].Status)
	assert.Equal(t, result.Data.OrderID, orders[0].TradeNo)
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Zero(t, user.Quota)
}
