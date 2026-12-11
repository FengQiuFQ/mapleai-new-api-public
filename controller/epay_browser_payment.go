package controller

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/Calcium-Ion/go-epay/epay"
)

// Browser checkout matches the reference provider's redirect mode: only sign
// the submit request here. The payer's browser calls the gateway after scanning
// or explicitly continuing; preparing an entry is not a completed payment.
func requestEpayPayment(ctx context.Context, client *epay.Client, args *epay.PurchaseArgs, clientIP string) (epayPaymentInstruction, error) {
	if args == nil || client == nil || client.Config == nil || client.BaseUrl == nil {
		return epayPaymentInstruction{}, errors.New("invalid_request")
	}
	if args.Type == "usdt" {
		return requestEpayQR(ctx, client, args, clientIP)
	}
	if args.Type != "alipay" && args.Type != "wxpay" || args.NotifyUrl == nil || args.ReturnUrl == nil {
		return epayPaymentInstruction{}, errors.New("invalid_request")
	}
	endpoint := *client.BaseUrl
	if endpoint.RawQuery != "" || endpoint.Fragment != "" || !validEpayRedirectURL(&endpoint, endpoint.String()) {
		return epayPaymentInstruction{}, errors.New("invalid_transport")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/")
	for _, suffix := range []string{"/api/pay/submit", "/api/pay/create", "/submit.php", "/mapi.php", "/api.php"} {
		if base, ok := strings.CutSuffix(endpoint.Path, suffix); ok {
			endpoint.Path = base
			break
		}
	}
	endpoint.RawPath = ""
	browserClient := *client
	browserClient.BaseUrl = &endpoint
	browserArgs := *args
	// Native form serialization canonicalizes line breaks to CRLF. Sign the
	// same bytes without changing the administrator's subscription title.
	browserArgs.Name = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(args.Name, "\r\n", "\n"), "\r", "\n"), "\n", "\r\n")
	target, fields, err := browserClient.Purchase(&browserArgs)
	if err != nil {
		return epayPaymentInstruction{}, errors.New("request_signing_failed")
	}
	u, err := url.Parse(target)
	if err != nil {
		return epayPaymentInstruction{}, errors.New("invalid_transport")
	}
	// The compatible cashier entry accepts signed GET navigation. The V3
	// /api/pay/submit entry reads POST fields and rejects the same scan URL.
	u.Path = strings.TrimRight(endpoint.Path, "/") + "/submit.php"
	u.RawPath = ""
	query := url.Values{}
	for key, value := range fields {
		query.Set(key, value)
	}
	u.RawQuery = query.Encode()
	if !validEpayRedirectURL(client.BaseUrl, u.String()) {
		return epayPaymentInstruction{}, errors.New("invalid_transport")
	}
	return epayPaymentInstruction{redirectURL: u.String(), browserSubmit: true}, nil
}
