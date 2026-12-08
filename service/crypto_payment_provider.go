package service

// EPUSDT protocol adapted from Wei-Shaw/sub2api's payment/provider/epusdt.go.
// Native chain deposits use their own scanner ledger and never this webhook.
import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/payment_setting"
	"github.com/shopspring/decimal"
)

const cryptoPaymentBodyLimit = 1 << 20

var ErrCryptoPaymentProvider = errors.New("Crypto payment provider did not return a valid response")
var ErrCryptoPaymentNotification = errors.New("Invalid crypto payment notification")

type EPUSDTPaymentProvider struct {
	config payment_setting.CryptoPaymentConfig
	secret string
	client *http.Client
}

type CryptoPaymentCheckout struct {
	TradeID    string            `json:"trade_id"`
	OrderID    string            `json:"order_id"`
	Amount     common.RawMessage `json:"amount"`
	PaymentURL string            `json:"payment_url"`
}

type CryptoPaymentNotification struct {
	OrderID  string
	TradeID  string
	Amount   decimal.Decimal
	Paid     bool
	Token    string
	Currency string
	Network  string
}

func NewEPUSDTPaymentProvider(cfg payment_setting.CryptoPaymentConfig, secret string) (*EPUSDTPaymentProvider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if !cfg.Enabled || secret == "" {
		return nil, errors.New("Crypto payments are not configured")
	}
	return &EPUSDTPaymentProvider{config: cfg, secret: secret, client: &http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (provider *EPUSDTPaymentProvider) Create(ctx context.Context, orderID, amount string) (*CryptoPaymentCheckout, error) {
	number, err := strconv.ParseFloat(amount, 64)
	if err != nil || number <= 0 || math.IsNaN(number) || math.IsInf(number, 0) || len(orderID) != 32 {
		return nil, ErrCryptoPaymentProvider
	}
	returnURL, err := url.Parse(provider.config.ReturnURL)
	if err != nil {
		return nil, ErrCryptoPaymentProvider
	}
	query := returnURL.Query()
	query.Set("crypto_order", orderID)
	returnURL.RawQuery = query.Encode()
	payload := map[string]any{
		"pid": provider.config.MerchantID, "order_id": orderID, "currency": provider.config.Currency,
		"token": provider.config.Token, "network": provider.config.Network, "amount": number,
		"notify_url":   strings.TrimRight(provider.config.NotifyURL, "/") + "/" + orderID,
		"redirect_url": returnURL.String(), "name": "Wallet top up",
	}
	payload["signature"] = signEPUSDTPayload(payload, provider.secret)
	var checkout CryptoPaymentCheckout
	if err := provider.request(ctx, http.MethodPost, "/payments/gmpay/v1/order/create-transaction", payload, &checkout); err != nil {
		return nil, err
	}
	if checkout.OrderID != "" && checkout.OrderID != orderID || strings.TrimSpace(checkout.TradeID) == "" || len(checkout.TradeID) > 128 {
		return nil, ErrCryptoPaymentProvider
	}
	quoted, err := decimal.NewFromString(common.JsonRawMessageToString(checkout.Amount))
	expected, expectedErr := decimal.NewFromString(amount)
	if err != nil || expectedErr != nil || !quoted.Equal(expected) {
		return nil, ErrCryptoPaymentProvider
	}
	base, _ := url.Parse(provider.config.APIBase)
	payURL, err := url.Parse(strings.TrimSpace(checkout.PaymentURL))
	if err != nil || payURL.Scheme == "" && payURL.Host != "" {
		return nil, ErrCryptoPaymentProvider
	}
	if !payURL.IsAbs() {
		payURL = base.ResolveReference(payURL)
	}
	if payURL.Scheme != "https" || !strings.EqualFold(payURL.Host, base.Host) || payURL.User != nil || payURL.Fragment != "" {
		return nil, ErrCryptoPaymentProvider
	}
	checkout.PaymentURL = payURL.String()
	return &checkout, nil
}

// Status does not establish the amount paid. A paid query must still wait for
// the signed notification before crediting the wallet.
func (provider *EPUSDTPaymentProvider) Status(ctx context.Context, tradeID string) (int, error) {
	if tradeID == "" || len(tradeID) > 128 {
		return 0, ErrCryptoPaymentProvider
	}
	var data struct {
		TradeID string `json:"trade_id"`
		Status  int    `json:"status"`
	}
	if err := provider.request(ctx, http.MethodGet, "/pay/check-status/"+url.PathEscape(tradeID), nil, &data); err != nil {
		return 0, err
	}
	if data.TradeID != "" && data.TradeID != tradeID || data.Status < 1 || data.Status > 4 {
		return 0, ErrCryptoPaymentProvider
	}
	return data.Status, nil
}

func (provider *EPUSDTPaymentProvider) Verify(raw []byte) (*CryptoPaymentNotification, error) {
	if len(raw) == 0 || len(raw) > cryptoPaymentBodyLimit {
		return nil, ErrCryptoPaymentNotification
	}
	var values map[string]any
	if err := common.DecodeJsonBody(bytes.NewReader(raw), &values); err != nil || values == nil {
		return nil, ErrCryptoPaymentNotification
	}
	signature, ok := values["signature"].(string)
	if !ok || len(signature) != 64 {
		return nil, ErrCryptoPaymentNotification
	}
	actual, err := hex.DecodeString(signature)
	if err != nil {
		return nil, ErrCryptoPaymentNotification
	}
	expected, _ := hex.DecodeString(signEPUSDTPayload(values, provider.secret))
	if !hmac.Equal(actual, expected) {
		return nil, ErrCryptoPaymentNotification
	}
	getString := func(key string) string { text, _ := epusdtScalar(values[key]); return strings.TrimSpace(text) }
	if getString("pid") != provider.config.MerchantID {
		return nil, ErrCryptoPaymentNotification
	}
	amountString := getString("amount")
	if len(amountString) > 40 {
		return nil, ErrCryptoPaymentNotification
	}
	amount, err := decimal.NewFromString(amountString)
	if err != nil || !amount.IsPositive() {
		return nil, ErrCryptoPaymentNotification
	}
	orderID, tradeID := getString("order_id"), getString("trade_id")
	if len(orderID) != 32 || tradeID == "" || len(tradeID) > 128 {
		return nil, ErrCryptoPaymentNotification
	}
	status, err := strconv.Atoi(getString("status"))
	if err != nil || status < 1 || status > 4 {
		return nil, ErrCryptoPaymentNotification
	}
	return &CryptoPaymentNotification{OrderID: orderID, TradeID: tradeID, Amount: amount, Paid: status == 2,
		Token: strings.ToUpper(getString("token")), Currency: strings.ToUpper(getString("currency")), Network: strings.ToLower(getString("network"))}, nil
}

func (provider *EPUSDTPaymentProvider) request(ctx context.Context, method, path string, payload, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var body io.Reader
	if payload != nil {
		encoded, err := common.Marshal(payload)
		if err != nil {
			return ErrCryptoPaymentProvider
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(provider.config.APIBase, "/")+path, body)
	if err != nil {
		return ErrCryptoPaymentProvider
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := provider.client.Do(req)
	if err != nil {
		return ErrCryptoPaymentProvider
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, cryptoPaymentBodyLimit+1))
	if err != nil || len(data) > cryptoPaymentBodyLimit || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ErrCryptoPaymentProvider
	}
	var envelope struct {
		StatusCode int               `json:"status_code"`
		Data       common.RawMessage `json:"data"`
	}
	if common.DecodeJsonBody(bytes.NewReader(data), &envelope) != nil || envelope.StatusCode != 200 || len(envelope.Data) == 0 {
		return ErrCryptoPaymentProvider
	}
	if common.DecodeJsonBody(bytes.NewReader(envelope.Data), out) != nil {
		return ErrCryptoPaymentProvider
	}
	return nil
}

func signEPUSDTPayload(values map[string]any, secret string) string {
	keys := make([]string, 0, len(values))
	for key, value := range values {
		if formatted, ok := epusdtScalar(value); key != "signature" && ok && formatted != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		formatted, _ := epusdtScalar(values[key])
		parts = append(parts, key+"="+formatted)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strings.Join(parts, "&")))
	return hex.EncodeToString(mac.Sum(nil))
}

func epusdtScalar(value any) (string, bool) {
	switch scalar := value.(type) {
	case string:
		return scalar, true
	case float64:
		if math.IsNaN(scalar) || math.IsInf(scalar, 0) {
			return "", false
		}
		return strconv.FormatFloat(scalar, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(scalar), true
	default:
		return "", false
	}
}
