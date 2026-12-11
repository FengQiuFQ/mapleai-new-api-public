package controller

// Server-side API creation and local QR/status presentation follow the fixed
// kiss-kedaya/sub2api 77003c18 payment flow. Gateway pages stay server-side.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

var epayQRTransport http.RoundTripper = http.DefaultTransport

var errEpayAmountLimit = errors.New("payment_amount_limit")

type epayQROrder struct {
	OrderID         string            `json:"order_id"`
	Kind            string            `json:"kind"`
	Amount          string            `json:"amount"`
	Currency        string            `json:"currency"`
	PaymentMethod   string            `json:"payment_method"`
	Status          string            `json:"status"`
	QRCode          string            `json:"qr_code,omitempty"`
	USDT            *epayUSDTTransfer `json:"usdt,omitempty"`
	Ticket          string            `json:"ticket,omitempty"`
	CheckoutURL     string            `json:"checkout_url,omitempty"`
	Action          string            `json:"action,omitempty"`
	ActionExpiresAt int64             `json:"action_expires_at,omitempty"`
	gateway         string
	redirectURL     string
	browserSubmit   bool
	reconcile       bool
}

type epayPaymentInstruction struct {
	usdt          *epayUSDTTransfer
	qrCode        string
	redirectURL   string
	browserSubmit bool
}

func epayQRMethod(method string) bool {
	return method == "alipay" || method == "wxpay" || method == "usdt"
}

// nativeEpayQR accepts only order-scoped native payment payloads. In particular,
// an image URL, checkout page or deep link containing a redirect is not a QR.
func nativeEpayQR(method, value string) bool {
	if value == "" || len(value) > 2048 || strings.TrimSpace(value) != value {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	if method == "alipay" {
		return u.Scheme == "https" && u.Host == "qr.alipay.com" && u.RawQuery == "" &&
			epayNativeToken(strings.Trim(u.Path, "/"), true)
	}
	if method != "wxpay" || u.Scheme != "weixin" || u.Host != "wxpay" || u.Path != "/bizpayurl" {
		if method != "wxpay" {
			return false
		}
		// Wallet-owned short links are real WeChat scan content. Merchant
		// checkout and image URLs never pass this exact host/path allowlist.
		if u.Scheme == "https" && (u.Host == "wxaurl.cn" || u.Host == "wxmpurl.cn") {
			return u.RawQuery == "" && epayNativeToken(strings.Trim(u.Path, "/"), true)
		}
		if u.Scheme == "https" && u.Host == "weixin.qq.com" && strings.HasPrefix(u.Path, "/q/") {
			return u.RawQuery == "" && epayNativeToken(strings.TrimPrefix(u.Path, "/q/"), false)
		}
		if u.Scheme == "https" && u.Host == "wxp.tenpay.com" && u.Path == "/f2f" {
			query, err := url.ParseQuery(u.RawQuery)
			return err == nil && len(query) == 1 && len(query["t"]) == 1 && epayNativeToken(query.Get("t"), false)
		}
		if u.Scheme != "weixin" || u.Host != "dl" || u.Path != "/business/" {
			return false
		}
		query, err := url.ParseQuery(u.RawQuery)
		return err == nil && len(query) == 1 && len(query["t"]) == 1 && epayNativeToken(query.Get("t"), false)
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query) != 1 || len(query["pr"]) != 1 || query.Get("pr") == "" {
		return false
	}
	for _, char := range query.Get("pr") {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-') {
			return false
		}
	}
	return true
}

func epayNativeToken(value string, slash bool) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' || slash && char == '/') {
			return false
		}
	}
	return true
}

// requestEpayQR creates exactly once; transport/response failures never retry or
// infer a failed payment. The persisted merchant order remains pending.
func requestEpayQR(ctx context.Context, client *epay.Client, args *epay.PurchaseArgs, clientIP string) (epayPaymentInstruction, error) {
	if client == nil || client.BaseUrl == nil || !epayQRMethod(args.Type) {
		return epayPaymentInstruction{}, errors.New("native_qr_unavailable")
	}
	endpoint := *client.BaseUrl
	if endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil {
		return epayPaymentInstruction{}, errors.New("invalid_transport")
	}
	base := strings.TrimRight(endpoint.Path, "/")
	for _, suffix := range []string{"/api/pay/submit", "/api/pay/create", "/submit.php", "/mapi.php", "/api.php"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	rsa := strings.EqualFold(client.Config.SignType, epay.SignTypeRSA)
	endpoint.Path = base + "/mapi.php"
	if rsa {
		endpoint.Path = base + "/api/pay/create"
	}
	endpoint.RawPath, endpoint.RawQuery, endpoint.Fragment = "", "", ""
	params, err := client.SignParams(map[string]string{
		"type": args.Type, "out_trade_no": args.ServiceTradeNo, "name": args.Name,
		"money": args.Money, "device": string(args.Device), "clientip": clientIP,
		"notify_url": args.NotifyUrl.String(), "return_url": args.ReturnUrl.String(),
	})
	if err != nil {
		return epayPaymentInstruction{}, errors.New("request_signing_failed")
	}
	form := url.Values{}
	for key, value := range params {
		form.Set(key, value)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return epayPaymentInstruction{}, errors.New("invalid_request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpClient := &http.Client{
		Transport: epayQRTransport, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return epayPaymentInstruction{}, errors.New("transport_failed")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 || response.StatusCode != http.StatusOK {
		return epayPaymentInstruction{}, errors.New("invalid_response")
	}
	var fields map[string]string
	if rsa {
		// Business failures may be unsigned. They can only reject creation;
		// payment instructions still require the full verified success response.
		var failure struct {
			Code common.RawMessage `json:"code"`
			Msg  string            `json:"msg"`
		}
		if common.Unmarshal(body, &failure) == nil {
			code, codeErr := strconv.Atoi(strings.Trim(string(failure.Code), "\""))
			if codeErr == nil && code != 0 {
				if strings.Contains(failure.Msg, "单笔最大限额为") || strings.Contains(failure.Msg, "单笔最小限额为") {
					return epayPaymentInstruction{}, errEpayAmountLimit
				}
				return epayPaymentInstruction{}, errors.New("provider_rejected")
			}
		}
		fields, err = client.VerifyResponse(body)
		if err != nil {
			return epayPaymentInstruction{}, errors.New("response_verification_failed")
		}
	} else {
		var raw struct {
			Code    common.RawMessage `json:"code"`
			QRCode  string            `json:"qrcode"`
			PayURL  string            `json:"payurl"`
			PayInfo string            `json:"pay_info"`
			TradeNo string            `json:"trade_no"`
		}
		if common.Unmarshal(body, &raw) != nil || strings.Trim(string(raw.Code), "\" ") != "1" {
			return epayPaymentInstruction{}, errors.New("provider_rejected")
		}
		fields = map[string]string{"qrcode": raw.QRCode, "payurl": raw.PayURL, "pay_info": raw.PayInfo, "trade_no": raw.TradeNo}
	}
	if fields["out_trade_no"] != "" && fields["out_trade_no"] != args.ServiceTradeNo {
		return epayPaymentInstruction{}, errors.New("order_mismatch")
	}
	for _, key := range []string{"qrcode", "pay_info", "payurl"} {
		if nativeEpayQR(args.Type, fields[key]) {
			return epayPaymentInstruction{qrCode: fields[key]}, nil
		}
	}
	if fields["trade_no"] != "" {
		for _, key := range []string{"pay_info", "payurl"} {
			if epayCashierOrderURL(&endpoint, fields[key], fields["trade_no"]) || rsa && args.Type == "usdt" && fields["pay_type"] == "jump" && validEpayRedirectURL(client.BaseUrl, fields[key]) {
				instruction, resolveErr := resolveEpayCashier(ctx, &endpoint, fields[key], fields["trade_no"], args.Type)
				if resolveErr == nil {
					return instruction, nil
				}
			}
		}
	}
	// An authorization checkout entry is a navigation instruction, never scan content.
	// Only this verified creation response may provide it; do not reuse an OAuth hop.
	if rsa && (args.Type == "wxpay" || args.Type == "alipay") && fields["pay_type"] == "qrcode" && fields["trade_no"] != "" && len(fields["trade_no"]) <= 255 &&
		(fields["out_trade_no"] == "" || fields["out_trade_no"] == args.ServiceTradeNo) && validEpayRedirectURL(client.BaseUrl, fields["pay_info"]) {
		return epayPaymentInstruction{redirectURL: fields["pay_info"]}, nil
	}
	return epayPaymentInstruction{}, errors.New("native_qr_unavailable")
}

func GetEpayQROrder(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.GetInt("id") <= 0 || service.ValidateSubsiteIdentity(c.Request.Context(), c.GetInt("user_subsite_id")) != nil {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Order not found"))
		return
	}
	tradeNo, kind := c.Param("trade_no"), c.Query("kind")
	if tradeNo == "" || len(tradeNo) > 255 || (kind != "topup" && kind != "subscription") {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	result, err := loadEpayQROrder(c.Request.Context(), c.GetInt("id"), tradeNo, kind)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Order not found"))
		return
	}
	if result.reconcile {
		if paid, err := service.ReconcileEpayOrder(c.Request.Context(), kind, tradeNo); err == nil && paid {
			result.Status = common.TopUpStatusSuccess
		}
	}
	if qr := c.GetString("epay_view_qr"); result.Status == common.TopUpStatusPending && nativeEpayQR(result.PaymentMethod, qr) {
		result.QRCode = qr
	}
	if claims, ok := c.Get("epay_view_claims"); ok && result.Status == common.TopUpStatusPending && (result.PaymentMethod == "wxpay" || result.PaymentMethod == "alipay") {
		if entry, err := epayRedirectForView(c, claims.(*epayViewClaims)); err == nil && entry.PaymentMethod == result.PaymentMethod {
			result.Action, result.ActionExpiresAt = "redirect", entry.ExpiresAt
			result.CheckoutURL = entry.URL
			if entry.BrowserSubmit {
				result.Action = "browser_submit"
			}
		}
	}
	if transfer, ok := c.Get("epay_view_usdt"); ok && result.Status == common.TopUpStatusPending && result.PaymentMethod == "usdt" {
		result.USDT = transfer.(*epayUSDTTransfer)
	}
	common.ApiSuccess(c, result)
}

func loadEpayQROrder(ctx context.Context, userID int, tradeNo, kind string) (epayQROrder, error) {
	var result epayQROrder
	if kind == "topup" {
		var order model.TopUp
		if err := model.DB.WithContext(ctx).Where("trade_no = ? AND user_id = ? AND payment_provider = ?", tradeNo, userID, model.PaymentProviderEpay).Take(&order).Error; err != nil {
			return result, err
		}
		result = epayQROrder{OrderID: order.TradeNo, Kind: kind, Amount: decimal.NewFromFloat(order.Money).Round(2).StringFixed(2), Currency: "CNY", PaymentMethod: order.PaymentMethod, Status: order.Status}
		result.reconcile = order.EpayReconcileEnabled && order.EpayNextCheckAt <= time.Now().Unix() && (order.Status == common.TopUpStatusPending || order.Status == common.TopUpStatusExpired)
	} else {
		var order model.SubscriptionOrder
		if err := model.DB.WithContext(ctx).Where("trade_no = ? AND user_id = ? AND payment_provider = ?", tradeNo, userID, model.PaymentProviderEpay).Take(&order).Error; err != nil {
			return result, err
		}
		result = epayQROrder{OrderID: order.TradeNo, Kind: kind, Amount: decimal.NewFromFloat(order.Money).Round(2).StringFixed(2), Currency: "CNY", PaymentMethod: order.PaymentMethod, Status: order.Status}
		result.reconcile = order.EpayReconcileEnabled && order.EpayNextCheckAt <= time.Now().Unix() && (order.Status == common.TopUpStatusPending || order.Status == common.TopUpStatusExpired)
	}
	return result, nil
}
