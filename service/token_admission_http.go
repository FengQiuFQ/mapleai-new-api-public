package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cryptopay/urlvalidator"
)

// NewTokenDatacenterHTTPClassifier accepts an HTTPS batch endpoint using the
// reference ip-api response schema. Authentication stays in an HTTP header and
// is never written to an audit event or included in the returned classifier data.
// The caller explicitly opts in by supplying configuration; no provider is called
// by default and an unavailable provider produces no automatic blacklist entry.
func NewTokenDatacenterHTTPClassifier(endpoint, bearer string) (model.TokenDatacenterClassifier, error) {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" || strings.ContainsAny(bearer, "\r\n") {
		return nil, errors.New("invalid datacenter classifier configuration")
	}
	client := urlvalidator.NewSafeHTTPClient(urlvalidator.OutboundPolicy{}, urlvalidator.HTTPClientOptions{Timeout: 8 * time.Second, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxIdleConns: 2, MaxIdleConnsPerHost: 2})
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return tokenDatacenterHTTPClassifier(parsed.String(), bearer, client), nil
}

func tokenDatacenterHTTPClassifier(endpoint, bearer string, client *http.Client) model.TokenDatacenterClassifier {
	return func(ctx context.Context, ips []string) map[string]bool {
		output := map[string]bool{}
		for start := 0; start < len(ips); start += 100 {
			end := min(start+100, len(ips))
			chunk := ips[start:end]
			allowed := map[string]bool{}
			for _, raw := range chunk {
				if ip, err := netip.ParseAddr(raw); err == nil && ip.Zone() == "" {
					allowed[ip.Unmap().String()] = true
				}
			}
			body, err := common.Marshal(chunk)
			if err != nil {
				return output
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
			if err != nil {
				return output
			}
			req.Header.Set("Content-Type", "application/json")
			if bearer != "" {
				req.Header.Set("Authorization", "Bearer "+bearer)
			}
			response, err := client.Do(req)
			if err != nil {
				return output
			}
			data, readErr := io.ReadAll(io.LimitReader(response.Body, 65537))
			_ = response.Body.Close()
			if readErr != nil || len(data) > 65536 || response.StatusCode != http.StatusOK {
				return output
			}
			var results []struct {
				Status  string `json:"status"`
				Query   string `json:"query"`
				Hosting bool   `json:"hosting"`
				Proxy   bool   `json:"proxy"`
			}
			if common.Unmarshal(data, &results) != nil || len(results) > 100 {
				return output
			}
			for _, row := range results {
				ip, err := netip.ParseAddr(row.Query)
				if err != nil || ip.Zone() != "" {
					continue
				}
				canonical := ip.Unmap().String()
				if row.Status == "success" && allowed[canonical] {
					output[canonical] = row.Hosting || row.Proxy
				}
			}
		}
		return output
	}
}
