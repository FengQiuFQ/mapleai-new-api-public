package controller

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

// Tests replace only the network boundary, keeping the real page parser.
var epayCashierTransport http.RoundTripper = newEpayCashierTransport()

func newEpayCashierTransport() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	protection := &common.SSRFProtection{}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" {
			return nil, errors.New("cashier_target_rejected")
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return nil, errors.New("cashier_target_rejected")
		}
		// Resolve once, reject every private/reserved answer, then dial the
		// checked IP directly. TLS still verifies the original hostname.
		for _, ip := range ips {
			if protection.ValidateResolvedIP(host, ip.IP) != nil {
				return nil, errors.New("cashier_target_rejected")
			}
		}
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
	}
	return transport
}

func epayCashierOrderURL(base *url.URL, raw, tradeNo string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != base.Host || u.User != nil || u.Fragment != "" || tradeNo == "" {
		return false
	}
	if values, err := url.ParseQuery(u.RawQuery); err == nil && len(values["trade_no"]) == 1 && values.Get("trade_no") == tradeNo {
		return true
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == tradeNo {
			return true
		}
	}
	return false
}

func epayCashierAllowedURL(base *url.URL, raw string) (*url.URL, bool) {
	u, err := base.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || len(raw) > 4096 {
		return nil, false
	}
	origin := u.Scheme + "://" + u.Host
	if origin == base.Scheme+"://"+base.Host {
		return u, true
	}
	// Extra merchant cashier origins are deployment-owned. Page scripts,
	// callback data and request parameters cannot extend this allowlist.
	for _, configured := range strings.Split(os.Getenv("EPAY_CASHIER_ALLOWED_ORIGINS"), ",") {
		allowed, err := url.Parse(strings.TrimSpace(configured))
		if err == nil && allowed.Scheme == "https" && allowed.User == nil && (allowed.Path == "" || allowed.Path == "/") && allowed.RawQuery == "" && allowed.Fragment == "" && origin == allowed.Scheme+"://"+allowed.Host {
			return u, true
		}
	}
	return nil, false
}

var (
	epayCashierCode     = regexp.MustCompile(`(?:var\s+code_url\s*=|(?:url_scheme)\s*:)\s*["']([^"'\\\r\n]+)["']`)
	epayCashierLocation = regexp.MustCompile(`(?:window\.)?location(?:\.href\s*=\s*|\.replace\(\s*)["']([^"'\\\r\n]+)["']`)
	epayCashierChooser  = regexp.MustCompile(`location\.href\s*=\s*["']([^"'\\\r\n]+[?&]typeid=)["']\s*\+`)
	epayCashierMethodID = regexp.MustCompile(`^[0-9]{1,4}$`)
)

func cashierAttr(node *html.Node, name string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val
		}
	}
	return ""
}

// Parse only DOM data and the observed static checkout literals. No page,
// external script, AJAX callback, arbitrary link or dynamic expression executes.
func epayCashierPage(body []byte, current *url.URL, tradeNo, method string) (string, string) {
	document, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return "", ""
	}
	var scripts, values []string
	var methodID, hiddenOrder string
	var walk func(*html.Node, bool, string)
	walk = func(node *html.Node, chooser bool, choice string) {
		if node.Type == html.ElementNode {
			if node.Data == "ul" && strings.Contains(" "+cashierAttr(node, "class")+" ", " types ") {
				chooser = true
			}
			if chooser && node.Data == "li" {
				choice = cashierAttr(node, "value")
			}
			if chooser && node.Data == "img" && strings.TrimSuffix(path.Base(cashierAttr(node, "src")), path.Ext(cashierAttr(node, "src"))) == method && epayCashierMethodID.MatchString(choice) {
				if methodID != "" && methodID != choice {
					methodID = "ambiguous"
				} else {
					methodID = choice
				}
			}
			if node.Data == "input" && cashierAttr(node, "name") == "trade_no" {
				if hiddenOrder != "" && hiddenOrder != cashierAttr(node, "value") {
					hiddenOrder = "ambiguous"
				} else {
					hiddenOrder = cashierAttr(node, "value")
				}
			}
			for _, key := range []string{"data-qrcode", "data-qr-code"} {
				values = append(values, cashierAttr(node, key))
			}
			if node.Data == "script" && cashierAttr(node, "src") == "" && node.FirstChild != nil {
				scripts = append(scripts, node.FirstChild.Data)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, chooser, choice)
		}
	}
	walk(document, false, "")
	if hiddenOrder != "" && hiddenOrder != tradeNo {
		return "", ""
	}
	for _, script := range scripts {
		for _, match := range epayCashierCode.FindAllStringSubmatch(script, -1) {
			values = append(values, match[1])
		}
	}
	for _, value := range values {
		if nativeEpayQR(method, value) {
			return value, ""
		}
	}
	if hiddenOrder == tradeNo && epayCashierMethodID.MatchString(methodID) {
		for _, script := range scripts {
			match := epayCashierChooser.FindStringSubmatch(script)
			if len(match) == 2 && (strings.Contains(script, `"&trade_no="`) || strings.Contains(script, `'&trade_no='`)) {
				target, err := current.Parse(match[1])
				if err == nil {
					query := target.Query()
					query.Set("typeid", methodID)
					query.Set("trade_no", tradeNo)
					target.RawQuery = query.Encode()
					return "", target.String()
				}
			}
		}
	}
	for _, script := range scripts {
		if match := epayCashierLocation.FindStringSubmatch(script); len(match) == 2 {
			return "", match[1]
		}
	}
	// code_url is the value actually passed to the checkout's QR renderer.
	// Follow its page only through the operator's explicit origin allowlist.
	for _, value := range values {
		if value != "" {
			return "", value
		}
	}
	return "", ""
}

func resolveEpayCashier(ctx context.Context, gateway *url.URL, raw, tradeNo, method string) (epayPaymentInstruction, error) {
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	client := &http.Client{Transport: epayCashierTransport, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	current := gateway
	seen := map[string]bool{}
	origins := map[string]bool{}
	for step := 0; step < 6; step++ {
		if nativeEpayQR(method, raw) {
			return epayPaymentInstruction{qrCode: raw}, nil
		}
		target, allowed := epayCashierAllowedURL(current, raw)
		// Same-origin is always relative to the configured gateway, never to
		// the last page (which would let a page expand its own trust boundary).
		if allowed && target.Host != gateway.Host {
			_, allowed = epayCashierAllowedURL(gateway, target.String())
		}
		if !allowed || seen[target.String()] {
			break
		}
		origins[target.Host] = true
		if len(origins) > 3 {
			break
		}
		seen[target.String()] = true
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			break
		}
		// No merchant signatures, credentials, Authorization or Referer are
		// forwarded to cashier resources. Cookies stay scoped by cookiejar.
		response, err := client.Do(request)
		if err != nil {
			return epayPaymentInstruction{}, errors.New("cashier_transport_failed")
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		_ = response.Body.Close()
		if readErr != nil || len(body) > 1<<20 {
			break
		}
		current = target
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			raw = response.Header.Get("Location")
			continue
		}
		if response.StatusCode != http.StatusOK {
			break
		}
		if method == "usdt" {
			if transfer, err := epayCashierUSDTPage(body, current, gateway, tradeNo); err == nil {
				return epayPaymentInstruction{usdt: transfer}, nil
			}
		}
		qr, next := epayCashierPage(body, current, tradeNo, method)
		if qr != "" {
			return epayPaymentInstruction{qrCode: qr}, nil
		}
		if next == "" {
			break
		}
		raw = next
	}
	return epayPaymentInstruction{}, errors.New("native_qr_unavailable")
}
