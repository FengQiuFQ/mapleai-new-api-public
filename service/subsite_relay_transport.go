package service

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var ErrSubsiteRelayTarget = errors.New("Subsite upstream must use a public HTTPS endpoint without a proxy")

type subsiteRelayIPResolver interface {
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

type subsiteRelayDialer interface {
	DialContext(context.Context, string, string) (net.Conn, error)
}

// ValidateSubsiteRelayURL is enforced again at submission, after the adaptor
// and request signer have selected the actual endpoint. Configuration-time
// validation alone does not protect a later DNS change or an absolute route.
func ValidateSubsiteRelayURL(target *url.URL, websocket bool) error {
	wantScheme := "https"
	if websocket {
		wantScheme = "wss"
	}
	if target == nil || target.Scheme != wantScheme || target.User != nil || target.Opaque != "" || target.Fragment != "" || target.Hostname() == "" || (target.Port() != "" && target.Port() != "443") {
		return ErrSubsiteRelayTarget
	}
	if ip := net.ParseIP(target.Hostname()); ip != nil {
		if !subsitePublicIP(ip) {
			return ErrSubsiteRelayTarget
		}
		return nil
	}
	if _, err := NormalizeSubsiteDomain(target.Hostname()); err != nil {
		return ErrSubsiteRelayTarget
	}
	return nil
}

func subsiteRelayDialContext(resolver subsiteRelayIPResolver, dialer subsiteRelayDialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" || (network != "tcp" && network != "tcp4" && network != "tcp6") {
			return nil, ErrSubsiteRelayTarget
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addresses, err := resolver.LookupIPAddr(lookupCtx, host)
		if err != nil || len(addresses) == 0 {
			return nil, ErrSubsiteRelayTarget
		}
		// Reject mixed public/private DNS answers. Pin the subsequent dial to
		// these exact numeric addresses so no second DNS lookup can rebind it.
		for _, address := range addresses {
			if address.Zone != "" || !subsitePublicIP(address.IP) {
				return nil, ErrSubsiteRelayTarget
			}
		}
		var lastErr error
		for _, address := range addresses {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

type subsiteRelayTransport struct{ transport *http.Transport }

func (transport subsiteRelayTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if err := ValidateSubsiteRelayURL(request.URL, false); err != nil {
		return nil, err
	}
	if request.Host != "" && !strings.EqualFold(request.Host, request.URL.Host) {
		return nil, ErrSubsiteRelayTarget
	}
	return transport.transport.RoundTrip(request)
}

var subsiteRelayHTTPClient = sync.OnceValue(func() *http.Client {
	transport := newRelayHTTPTransport()
	transport.Proxy = nil
	transport.DialContext = subsiteRelayDialContext(net.DefaultResolver, &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second})
	transport.DialTLSContext = nil
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{Transport: subsiteRelayTransport{transport}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
})

// SubsiteRelayHTTPClient never inherits environment/channel proxies, insecure
// TLS settings or redirects. Main-site channels keep their existing client.
func SubsiteRelayHTTPClient() *http.Client { return subsiteRelayHTTPClient() }

func SubsiteRelayWebSocketDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return subsiteRelayDialContext(net.DefaultResolver, &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second})(ctx, network, address)
}
