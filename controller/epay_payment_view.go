package controller

import (
	"bytes"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/samber/hot"
)

type epayViewClaims struct {
	OrderID    string            `json:"order_id"`
	Kind       string            `json:"kind"`
	TenantID   int               `json:"tenant_id"`
	QRCode     string            `json:"qr_code,omitempty"`
	USDT       *epayUSDTTransfer `json:"usdt,omitempty"`
	ContinueID string            `json:"continue_id,omitempty"`
	jwt.RegisteredClaims
}

const epayRedirectTTL = 5 * time.Minute
const epayPaymentViewTTL = 15 * time.Minute

var epayBrowserSubmitPage = template.Must(template.New("epay-browser-submit").Parse(`<!doctype html><html><head><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title></title></head><body><form id="payment-submit" method="post" action="{{.Target}}">{{range $name, $values := .Fields}}{{range $values}}<input type="hidden" name="{{$name}}" value="{{.}}">{{end}}{{end}}</form><script nonce="{{.Nonce}}">HTMLFormElement.prototype.submit.call(document.getElementById('payment-submit'));</script></body></html>`))

type epayRedirectEntry struct {
	OrderID, Kind, URL, SiteOrigin, GatewayOrigin, PartnerID, PaymentMethod string
	TenantID, UserID                                                        int
	ExpiresAt                                                               int64
	BrowserSubmit                                                           bool
	Gateway                                                                 string
}

var (
	epayRedirectCacheOnce sync.Once
	epayRedirectCache     *cachex.HybridCache[epayRedirectEntry]
)

func getEpayRedirectCache() *cachex.HybridCache[epayRedirectEntry] {
	epayRedirectCacheOnce.Do(func() {
		epayRedirectCache = cachex.NewHybridCache[epayRedirectEntry](cachex.HybridCacheConfig[epayRedirectEntry]{
			Namespace: cachex.Namespace("new-api:epay_redirect:v1"),
			Redis:     common.RDB, RedisCodec: cachex.JSONCodec[epayRedirectEntry]{},
			RedisEnabled: func() bool { return common.RedisEnabled && common.RDB != nil },
			Memory: func() *hot.HotCache[string, epayRedirectEntry] {
				return hot.NewHotCache[string, epayRedirectEntry](hot.LRU, 1024).WithTTL(epayRedirectTTL).Build()
			},
		})
	})
	return epayRedirectCache
}

func validEpayRedirectURL(base *url.URL, raw string) bool {
	if base == nil || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "\\\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Opaque != "" || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || net.ParseIP(host) != nil {
		return false
	}
	_, allowed := epayCashierAllowedURL(base, raw)
	return allowed
}

// The view contains only a random lookup ID. The external payment instruction
// stays in the short-lived server cache, bound to this exact site and owner.
func epayRedirectForView(c *gin.Context, claims *epayViewClaims) (epayRedirectEntry, error) {
	entry, found, err := getEpayRedirectCache().Get(claims.ContinueID)
	userID, _ := strconv.Atoi(claims.Subject)
	if err != nil || !found || entry.OrderID != claims.OrderID || entry.Kind != claims.Kind || entry.UserID != userID || entry.TenantID != claims.TenantID || entry.SiteOrigin != paymentSiteOrigin(c) {
		return epayRedirectEntry{}, errors.New("invalid_payment_action")
	}
	client := operation_setting.NewEpayGatewayClient(entry.Gateway)
	if entry.ExpiresAt <= time.Now().Unix() || client == nil || client.Config == nil || client.BaseUrl == nil || entry.PartnerID != client.Config.PartnerID || entry.GatewayOrigin != client.BaseUrl.Scheme+"://"+client.BaseUrl.Host || !validEpayRedirectURL(client.BaseUrl, entry.URL) {
		return epayRedirectEntry{}, errors.New("expired_payment_action")
	}
	return entry, nil
}

func epayViewSigningKey() []byte {
	return []byte(common.GenerateHMACWithKey([]byte(common.SessionSecret), "new-api/epay-order-view/v1"))
}

func paymentSiteOrigin(c *gin.Context) string {
	if tenant, ok := service.SubsiteTenantFromContext(c.Request.Context()); ok {
		return "https://" + tenant.Domain
	}
	u, err := url.Parse(system_setting.ServerAddress)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func paymentDonePath(tradeNo string) string {
	return "/app/payment-done?" + url.Values{"trade_no": {tradeNo}}.Encode()
}

func epayOrderViewClaims(c *gin.Context, kind, orderID string) epayViewClaims {
	return epayViewClaims{OrderID: orderID, Kind: kind, TenantID: service.SubsiteTenantID(c.Request.Context()),
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "new-api", Audience: jwt.ClaimStrings{"epay-order-view"}, Subject: strconv.Itoa(c.GetInt("id")), IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(epayPaymentViewTTL))}}
}

func epayPaymentReturnURL(c *gin.Context, kind, orderID string) (*url.URL, error) {
	if paymentSiteOrigin(c) == "" {
		return nil, errors.New("invalid_payment_site")
	}
	// This existing ticket can only read one order. It grants no account or
	// checkout authority and the fragment stays outside callback/access logs.
	ticket, err := jwt.NewWithClaims(jwt.SigningMethodHS256, epayOrderViewClaims(c, kind, orderID)).SignedString(epayViewSigningKey())
	if err != nil {
		return nil, err
	}
	destination, err := url.Parse(paymentSiteOrigin(c) + paymentDonePath(orderID))
	if err == nil {
		destination.Fragment = "ticket=" + url.QueryEscape(ticket)
	}
	return destination, err
}

func publishEpayPayment(c *gin.Context, order epayQROrder, creationErr error) {
	unresolved := creationErr != nil
	claims := epayOrderViewClaims(c, order.Kind, order.OrderID)
	claims.QRCode, claims.USDT = order.QRCode, order.USDT
	if !unresolved && order.redirectURL != "" {
		id, err := common.GenerateRandomKey(32)
		client := operation_setting.NewEpayGatewayClient(order.gateway)
		if err != nil || (order.PaymentMethod != "wxpay" && order.PaymentMethod != "alipay") || order.Status != common.TopUpStatusPending || client == nil || client.Config == nil || !validEpayRedirectURL(client.BaseUrl, order.redirectURL) {
			unresolved = true
		} else {
			entry := epayRedirectEntry{OrderID: order.OrderID, Kind: order.Kind, PaymentMethod: order.PaymentMethod, URL: order.redirectURL, SiteOrigin: paymentSiteOrigin(c), GatewayOrigin: client.BaseUrl.Scheme + "://" + client.BaseUrl.Host, PartnerID: client.Config.PartnerID, TenantID: claims.TenantID, UserID: c.GetInt("id"), ExpiresAt: time.Now().Add(epayRedirectTTL).Unix(), BrowserSubmit: order.browserSubmit, Gateway: order.gateway}
			if getEpayRedirectCache().SetWithTTL(id, entry, epayRedirectTTL) != nil {
				unresolved = true
			} else {
				claims.ContinueID = id
				order.CheckoutURL = entry.URL
				order.Action, order.ActionExpiresAt = "redirect", entry.ExpiresAt
				if entry.BrowserSubmit {
					order.Action = "browser_submit"
				}
			}
		}
	}
	ticket, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(epayViewSigningKey())
	if err != nil || paymentSiteOrigin(c) == "" {
		c.JSON(http.StatusOK, gin.H{"success": false, "code": "payment_view_unavailable", "message": "Failed to start payment", "order": order})
		return
	}
	order.Ticket = ticket
	if unresolved {
		if errors.Is(creationErr, errEpayAmountLimit) {
			message := common.NewMessage("This payment method has an amount limit. Adjust the amount or choose another method.")
			body := message.Fields()
			body["success"], body["code"], body["message"], body["order"] = false, "payment_amount_limit", message.Error(), order
			c.JSON(http.StatusOK, body)
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": false, "code": "payment_creation_unresolved", "message": "Failed to start payment", "order": order})
		return
	}
	// New scans open the signed checkout directly. Keep the ticket-based view
	// and POST destination for clients holding the earlier payment contract.
	if order.CheckoutURL == "" {
		order.CheckoutURL = paymentSiteOrigin(c) + "/app/payment#ticket=" + url.QueryEscape(ticket) + "&launch=1"
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "success", "url": paymentSiteOrigin(c) + "/app/payment", "data": order})
}

func parseEpayView(c *gin.Context, raw string) (*epayViewClaims, error) {
	if raw == "" || len(raw) > 8192 {
		return nil, errors.New("invalid_payment_view")
	}
	claims := &epayViewClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return epayViewSigningKey(), nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("new-api"), jwt.WithAudience("epay-order-view"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	userID, idErr := strconv.Atoi(claims.Subject)
	if err != nil || idErr != nil || userID <= 0 || claims.OrderID == "" || len(claims.OrderID) > 255 || (claims.Kind != "topup" && claims.Kind != "subscription") || service.ValidateSubsiteIdentity(c.Request.Context(), claims.TenantID) != nil {
		return nil, errors.New("invalid_payment_view")
	}
	// The live owner must still belong to this site. A view ticket is not
	// an account token and cannot address a different user or order.
	var user model.User
	if model.DB.WithContext(c.Request.Context()).Select("id", "subsite_id", "status").Where("id = ?", userID).Take(&user).Error != nil || user.SubsiteID != claims.TenantID || user.Status != common.UserStatusEnabled {
		return nil, errors.New("invalid_payment_view")
	}
	return claims, nil
}

func EpayPaymentPageHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	// Preserve the Origin header on our form POST; the continuation response
	// separately suppresses Referer before navigating to the payment provider.
	c.Header("Referrer-Policy", "same-origin")
	// HTTPS redirects after our same-origin form POST must be allowed in
	// browsers that apply form-action to the entire navigation chain. The
	// actual form is local; its 303 target is checked exclusively server-side.
	c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; connect-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; object-src 'none'; frame-src 'none'; frame-ancestors 'none'; form-action 'self' https:; base-uri 'none'")
	c.Next()
}

func BeginEpayPaymentView(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.Request.ParseForm() != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	ticket := c.Request.PostForm.Get("ticket")
	if _, err := parseEpayView(c, ticket); err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	// Fragments stay out of access logs and Referer. The local page clears
	// the fragment after capturing it and never loads external resources.
	c.Redirect(http.StatusSeeOther, "/app/payment#ticket="+url.QueryEscape(ticket))
}

func GetEpayPaymentView(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var input struct {
		Ticket string `json:"ticket"`
	}
	if c.ShouldBindJSON(&input) != nil {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Order not found"))
		return
	}
	claims, err := parseEpayView(c, input.Ticket)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Order not found"))
		return
	}
	userID, _ := strconv.Atoi(claims.Subject)
	c.Set("id", userID)
	c.Set("user_subsite_id", claims.TenantID)
	c.Params = gin.Params{{Key: "trade_no", Value: claims.OrderID}}
	query := c.Request.URL.Query()
	query.Set("kind", claims.Kind)
	c.Request.URL.RawQuery = query.Encode()
	// Reuse the normal ownership and minimal status projection. The native
	// scan value is ticket-scoped and is never read from a provider payload.
	if claims.QRCode != "" && !nativeEpayQR("alipay", claims.QRCode) && !nativeEpayQR("wxpay", claims.QRCode) {
		common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Order not found"))
		return
	}
	if claims.USDT != nil {
		if !validEpayUSDTTransfer(claims.USDT) {
			common.ApiErrorStatus(c, http.StatusNotFound, common.NewMessage("Order not found"))
			return
		}
		c.Set("epay_view_usdt", claims.USDT)
	}
	c.Set("epay_view_qr", claims.QRCode)
	if claims.ContinueID != "" {
		c.Set("epay_view_claims", claims)
	}
	GetEpayQROrder(c)
}

func ContinueEpayPayment(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.Request.Method != http.MethodPost || c.Request.ParseForm() != nil || len(c.Request.PostForm["ticket"]) != 1 || c.GetHeader("Origin") != "" && c.GetHeader("Origin") != paymentSiteOrigin(c) {
		c.Status(http.StatusNotFound)
		return
	}
	claims, err := parseEpayView(c, c.Request.PostForm.Get("ticket"))
	if err != nil || claims.ContinueID == "" {
		c.Status(http.StatusNotFound)
		return
	}
	userID, _ := strconv.Atoi(claims.Subject)
	order, err := loadEpayQROrder(c.Request.Context(), userID, claims.OrderID, claims.Kind)
	if err != nil || (order.PaymentMethod != "wxpay" && order.PaymentMethod != "alipay") {
		c.Status(http.StatusNotFound)
		return
	}
	entry, err := epayRedirectForView(c, claims)
	if err != nil || entry.PaymentMethod != order.PaymentMethod || order.Status != common.TopUpStatusPending {
		c.Status(http.StatusGone)
		return
	}
	if entry.BrowserSubmit {
		target, err := url.Parse(entry.URL)
		if err != nil {
			c.Status(http.StatusGone)
			return
		}
		fields := target.Query()
		target.RawQuery = ""
		nonce, err := common.GenerateRandomKey(32)
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		var page bytes.Buffer
		if epayBrowserSubmitPage.Execute(&page, struct {
			Target string
			Fields url.Values
			Nonce  string
		}{target.String(), fields, nonce}) != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		// Only the payer's explicit navigation receives the signed form. Use
		// POST, matching the original cashier; a 303 would change it to GET.
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; form-action https:; base-uri 'none'; frame-ancestors 'none'")
		c.Data(http.StatusOK, "text/html; charset=utf-8", page.Bytes())
		return
	}
	// No response body (including HTML redirect fallback) carries the target.
	// Only this explicit navigation emits it, as a 303 GET Location.
	c.Header("Location", entry.URL)
	c.Status(http.StatusSeeOther)
}
