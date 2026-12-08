package service

import (
	"context"
	"errors"
	"github.com/QuantumNous/new-api/common"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay/urlvalidator"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/checkout/session"
	"github.com/stripe/stripe-go/v81/refund"
)

const paymentRefundFinishTimeout = 15 * time.Second

type definitivePaymentRefundFailure struct{}

func (*definitivePaymentRefundFailure) Error() string {
	return "Provider confirmed refund request failed"
}

type stripePaymentRefundProvider struct {
	key     string
	backend stripe.Backend
}

func (p *stripePaymentRefundProvider) Binding() string { return PaymentRefundStripeBinding(p.key) }

func makePaymentRefundProvider(provider string) (paymentRefundProvider, error) {
	if provider == model.PaymentProviderStripe {
		key := setting.StripeApiSecret
		if !strings.HasPrefix(key, "sk_") && !strings.HasPrefix(key, "rk_") {
			return nil, model.ErrPaymentRefundUnavailable
		}
		client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		backend := stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{HTTPClient: client, MaxNetworkRetries: stripe.Int64(0)})
		return &stripePaymentRefundProvider{key: key, backend: backend}, nil
	}
	if provider == model.PaymentProviderEpay {
		address, id, key, sign := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey, operation_setting.GetPaymentSetting().EpaySignType
		if PaymentRefundEpayBinding(address, id, key, sign) == "" {
			return nil, model.ErrPaymentRefundUnavailable
		}
		return &epayPaymentRefundProvider{address: address, id: id, key: key, client: urlvalidator.NewSafeHTTPClient(urlvalidator.OutboundPolicy{AllowPrivate: false, AllowInsecureHTTP: false}, urlvalidator.HTTPClientOptions{Timeout: 20 * time.Second})}, nil
	}
	return nil, model.ErrPaymentRefundUnavailable
}

func (p *stripePaymentRefundProvider) paymentIntent(ctx context.Context, row model.PaymentRefund) (string, error) {
	params := &stripe.CheckoutSessionParams{}
	params.Context = ctx
	params.AddExpand("payment_intent")
	params.AddExpand("invoice.payment_intent")
	checkout, err := (session.Client{B: p.backend, Key: p.key}).Get(row.PaymentID, params)
	if err != nil {
		return "", err
	}
	if checkout.ID != row.PaymentID || checkout.ClientReferenceID != row.TradeNo || string(checkout.Currency) != strings.ToLower(row.Currency) || strconv.FormatInt(checkout.AmountTotal, 10) != paymentRefundPaidAmount(row) || checkout.PaymentStatus != stripe.CheckoutSessionPaymentStatusPaid {
		return "", model.ErrPaymentRefundConflict
	}
	if checkout.PaymentIntent != nil && checkout.PaymentIntent.ID != "" {
		return checkout.PaymentIntent.ID, nil
	}
	// Checkout's initial invoice is immutable. A subscription's latest invoice
	// can refer to another renewal and is deliberately not used as a fallback.
	if checkout.Invoice != nil && checkout.Invoice.PaymentIntent != nil && checkout.Invoice.PaymentIntent.ID != "" {
		return checkout.Invoice.PaymentIntent.ID, nil
	}
	return "", model.ErrPaymentRefundUnavailable
}

func paymentRefundPaidAmount(row model.PaymentRefund) string {
	var snapshot model.PaymentRefundSource
	if common.Unmarshal([]byte(row.SourceReceipt), &snapshot) != nil {
		return ""
	}
	return snapshot.PaidAmount
}

func (p *stripePaymentRefundProvider) Create(ctx context.Context, row model.PaymentRefund) (model.PaymentRefundProviderReceipt, error) {
	result := refundReceipt(row, model.PaymentRefundUnknown)
	intent, err := p.paymentIntent(ctx, row)
	if err != nil {
		return result, err
	}
	amount, err := strconv.ParseInt(row.Amount, 10, 64)
	if err != nil || amount <= 0 {
		return result, model.ErrPaymentRefundInput
	}
	params := &stripe.RefundParams{PaymentIntent: stripe.String(intent), Amount: stripe.Int64(amount), Reason: stripe.String(string(stripe.RefundReasonRequestedByCustomer))}
	params.Context = ctx
	params.SetIdempotencyKey(row.AttemptKey)
	params.AddMetadata("maple_refund_attempt", row.AttemptKey)
	value, err := (refund.Client{B: p.backend, Key: p.key}).New(params)
	if err != nil {
		var stripeErr *stripe.Error
		if errors.As(err, &stripeErr) && stripeErr.HTTPStatusCode >= 400 && stripeErr.HTTPStatusCode < 500 && stripeErr.HTTPStatusCode != 408 && stripeErr.HTTPStatusCode != 409 && stripeErr.HTTPStatusCode != 429 {
			return result, &definitivePaymentRefundFailure{}
		}
		return result, err
	}
	return verifyStripeRefundReceipt(row, intent, value)
}

func (p *stripePaymentRefundProvider) Query(ctx context.Context, row model.PaymentRefund) (model.PaymentRefundProviderReceipt, error) {
	result := refundReceipt(row, model.PaymentRefundUnknown)
	intent, err := p.paymentIntent(ctx, row)
	if err != nil {
		return result, err
	}
	client := refund.Client{B: p.backend, Key: p.key}
	if row.ProviderRefundID != "" {
		params := &stripe.RefundParams{}
		params.Context = ctx
		value, err := client.Get(row.ProviderRefundID, params)
		if err != nil {
			return result, err
		}
		return verifyStripeRefundReceipt(row, intent, value)
	}
	params := &stripe.RefundListParams{PaymentIntent: stripe.String(intent)}
	params.Context = ctx
	params.Limit = stripe.Int64(100)
	iterator := client.List(params)
	count := 0
	for iterator.Next() {
		count++
		if count > 1000 {
			return result, model.ErrPaymentRefundUnavailable
		}
		value := iterator.Refund()
		if value.Metadata["maple_refund_attempt"] == row.AttemptKey {
			return verifyStripeRefundReceipt(row, intent, value)
		}
	}
	if err := iterator.Err(); err != nil {
		return result, err
	}
	return result, model.ErrPaymentRefundUnavailable
}

func verifyStripeRefundReceipt(row model.PaymentRefund, intent string, value *stripe.Refund) (model.PaymentRefundProviderReceipt, error) {
	result := refundReceipt(row, model.PaymentRefundUnknown)
	if value == nil || value.ID == "" || value.PaymentIntent == nil || value.PaymentIntent.ID != intent || value.Metadata["maple_refund_attempt"] != row.AttemptKey || strconv.FormatInt(value.Amount, 10) != row.Amount || strings.ToUpper(string(value.Currency)) != row.Currency {
		return result, model.ErrPaymentRefundConflict
	}
	result.RefundID = value.ID
	switch value.Status {
	case stripe.RefundStatusSucceeded:
		result.Status = model.PaymentRefundCompleted
	case stripe.RefundStatusFailed, stripe.RefundStatusCanceled:
		result.Status = model.PaymentRefundFailed
	default:
		result.Status = model.PaymentRefundPending
	}
	return result, nil
}

type epayPaymentRefundProvider struct {
	address, id, key string
	client           *http.Client
}

func (p *epayPaymentRefundProvider) Binding() string {
	return PaymentRefundEpayBinding(p.address, p.id, p.key, operation_setting.EpaySignTypeMD5)
}

func (p *epayPaymentRefundProvider) Create(ctx context.Context, row model.PaymentRefund) (model.PaymentRefundProviderReceipt, error) {
	result := refundReceipt(row, model.PaymentRefundUnknown)
	if row.Currency != "CNY" || row.PaymentID == "" || row.TradeNo == "" {
		return result, model.ErrPaymentRefundInput
	}
	endpoint, err := url.Parse(p.address)
	if err != nil || endpoint.Scheme != "https" || endpoint.User != nil || endpoint.Host == "" {
		return result, model.ErrPaymentRefundUnavailable
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/api.php"
	endpoint.RawQuery = "act=refund"
	endpoint.Fragment = ""
	// A single exact provider payment is used. Network errors never trigger an
	// identifier fallback, retry or a second create command.
	form := url.Values{"pid": {p.id}, "key": {p.key}, "trade_no": {row.PaymentID}, "money": {row.Amount}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return result, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := p.client.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		return result, model.ErrPaymentRefundUnavailable
	}
	if response.StatusCode != http.StatusOK {
		return result, model.ErrPaymentRefundUnavailable
	}
	var decoded struct {
		Code    common.RawMessage `json:"code"`
		Message string            `json:"msg"`
	}
	if common.Unmarshal(body, &decoded) != nil {
		return result, model.ErrPaymentRefundUnavailable
	}
	code := strings.TrimSpace(string(decoded.Code))
	if len(code) > 2 && code[0] == '"' {
		var raw string
		if common.Unmarshal(decoded.Code, &raw) != nil {
			return result, model.ErrPaymentRefundUnavailable
		}
		code = raw
	}
	if code == "1" {
		result.RefundID = row.AttemptKey
		result.Status = model.PaymentRefundCompleted
		return result, nil
	}
	if _, err := strconv.Atoi(code); err != nil {
		return result, model.ErrPaymentRefundUnavailable
	}
	return result, &definitivePaymentRefundFailure{}
}

func (*epayPaymentRefundProvider) Query(_ context.Context, row model.PaymentRefund) (model.PaymentRefundProviderReceipt, error) {
	// The legacy EasyPay API has no authenticated per-attempt refund query.
	// Preserve UNKNOWN and its hold instead of issuing another refund command.
	return refundReceipt(row, model.PaymentRefundUnknown), model.ErrPaymentRefundUnavailable
}
