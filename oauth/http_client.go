package oauth

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const maxOAuthResponseBytes = 1 << 20

// OAuth endpoints carry account credentials. They use verified TLS, bounded
// responses and no redirects, independently of the relay transport's settings.
var providerHTTPClient = newProviderHTTPClient(net.DefaultResolver.LookupIPAddr, (&net.Dialer{Timeout: 10 * time.Second}).DialContext, http.ProxyFromEnvironment)

type providerTransport struct {
	lookup     func(context.Context, string) ([]net.IPAddr, error)
	dial       func(context.Context, string, string) (net.Conn, error)
	proxy      func(*http.Request) (*url.URL, error)
	tlsConfig  *tls.Config
	publicOnly bool
}

func newProviderHTTPClient(lookup func(context.Context, string) ([]net.IPAddr, error), dial func(context.Context, string, string) (net.Conn, error), proxy func(*http.Request) (*url.URL, error)) *http.Client {
	return &http.Client{
		Timeout:       20 * time.Second,
		Transport:     &providerTransport{lookup: lookup, dial: dial, proxy: proxy},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (t *providerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request == nil || request.URL == nil || request.URL.User != nil || request.URL.Fragment != "" || request.URL.Opaque != "" ||
		(request.URL.Scheme != "http" && request.URL.Scheme != "https") || request.URL.Hostname() == "" {
		return nil, errors.New("invalid OAuth endpoint")
	}
	host := request.URL.Hostname()
	port := request.URL.Port()
	if port == "" {
		port = "443"
		if request.URL.Scheme == "http" {
			port = "80"
		}
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return nil, errors.New("invalid OAuth endpoint port")
	}
	settings := system_setting.GetFetchSetting()
	protection, err := common.NewSSRFProtectionFromFetchSetting(settings.AllowPrivateIp, settings.DomainFilterMode, settings.IpFilterMode,
		settings.DomainList, settings.IpList, settings.AllowedPorts, true)
	if t.publicOnly {
		if request.URL.Scheme != "https" {
			return nil, errors.New("tenant OAuth requires HTTPS")
		}
		protection, err = common.NewSSRFProtectionFromFetchSetting(false, false, false, nil, nil, []string{"443"}, true)
	}
	if err != nil {
		return nil, err
	}
	if err := protection.ValidateNetworkTarget(host, portNumber); err != nil {
		return nil, err
	}
	addresses := []net.IPAddr{}
	if literal := net.ParseIP(host); literal != nil {
		addresses = append(addresses, net.IPAddr{IP: literal})
	} else {
		addresses, err = t.lookup(request.Context(), host)
		if err != nil {
			return nil, errors.New("OAuth endpoint DNS lookup failed")
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("OAuth endpoint has no usable addresses")
	}
	for _, address := range addresses {
		if address.IP == nil || address.Zone != "" {
			return nil, errors.New("invalid OAuth endpoint address")
		}
		if err := protection.ValidateResolvedIP(host, address.IP); err != nil {
			return nil, err
		}
	}
	proxyURL, err := t.proxy(request)
	if err != nil {
		return nil, errors.New("OAuth proxy configuration is invalid")
	}
	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host},
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
		DisableKeepAlives: true,
	}
	if t.tlsConfig != nil {
		transport.TLSClientConfig = t.tlsConfig.Clone()
		transport.TLSClientConfig.MinVersion = max(transport.TLSClientConfig.MinVersion, tls.VersionTLS12)
		transport.TLSClientConfig.ServerName = host
	}
	// Pin the validated destination through both direct and trusted proxy paths.
	// Preserve the original Host and TLS server name for provider routing and
	// certificate validation; the proxy never performs a second target DNS lookup.
	pinned := request.Clone(request.Context())
	pinnedURL := *request.URL
	pinned.URL = &pinnedURL
	pinned.Host = request.Host
	if pinned.Host == "" {
		pinned.Host = request.URL.Host
	}
	if proxyURL != nil {
		transport.Proxy = http.ProxyURL(proxyURL)
		transport.DialContext = t.dial
		pinned.URL.Host = net.JoinHostPort(addresses[0].IP.String(), port)
		if request.URL.Scheme == "http" && (proxyURL.Scheme == "http" || proxyURL.Scheme == "https") {
			// Absolute-form proxy requests make the numeric target override
			// Host at conforming proxies. CONNECT preserves provider routing
			// inside the tunnel without a second provider DNS lookup.
			transport.Proxy = nil
			pinned.URL.Host = request.URL.Host
			transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return t.dialHTTPProxyTunnel(ctx, network, proxyURL, net.JoinHostPort(addresses[0].IP.String(), port), transport.TLSClientConfig)
			}
		} else if proxyURL.Scheme == "https" {
			// The proxy TLS hop has its own certificate identity. The inner TLS
			// handshake after CONNECT still verifies the original provider host.
			transport.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				return t.dialProxy(ctx, network, address, proxyURL, transport.TLSClientConfig)
			}
		}
	} else {
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			var dialErr error
			for _, address := range addresses {
				connection, err := t.dial(ctx, network, net.JoinHostPort(address.IP.String(), port))
				if err == nil {
					return connection, nil
				}
				dialErr = err
			}
			return nil, dialErr
		}
	}
	return transport.RoundTrip(pinned)
}

func (t *providerTransport) dialProxy(ctx context.Context, network, address string, proxyURL *url.URL, tlsConfig *tls.Config) (net.Conn, error) {
	connection, err := t.dial(ctx, network, address)
	if err != nil {
		return nil, err
	}
	if proxyURL.Scheme != "https" {
		return connection, nil
	}
	proxyTLS := tlsConfig.Clone()
	proxyTLS.ServerName = proxyURL.Hostname()
	secured := tls.Client(connection, proxyTLS)
	handshakeContext, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := secured.HandshakeContext(handshakeContext); err != nil {
		connection.Close()
		return nil, err
	}
	return secured, nil
}

func (t *providerTransport) dialHTTPProxyTunnel(ctx context.Context, network string, proxyURL *url.URL, target string, tlsConfig *tls.Config) (net.Conn, error) {
	port := proxyURL.Port()
	if port == "" {
		port = "80"
		if proxyURL.Scheme == "https" {
			port = "443"
		}
	}
	connection, err := t.dialProxy(ctx, network, net.JoinHostPort(proxyURL.Hostname(), port), proxyURL, tlsConfig)
	if err != nil {
		return nil, err
	}
	completed := false
	defer func() {
		if !completed {
			connection.Close()
		}
	}()
	stopCancellation := context.AfterFunc(ctx, func() { connection.Close() })
	defer stopCancellation()
	deadline := time.Now().Add(10 * time.Second)
	if contextDeadline, ok := ctx.Deadline(); ok && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	if err := connection.SetDeadline(deadline); err != nil {
		return nil, err
	}
	connect := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target, Header: make(http.Header)}
	if proxyURL.User != nil {
		password, _ := proxyURL.User.Password()
		credentials := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + password))
		connect.Header.Set("Proxy-Authorization", "Basic "+credentials)
	}
	if err := connect.Write(connection); err != nil {
		return nil, errors.New("OAuth proxy CONNECT request failed")
	}
	limited := &io.LimitedReader{R: connection, N: 64 << 10}
	reader := bufio.NewReader(limited)
	response, err := http.ReadResponse(reader, connect)
	if err != nil || limited.N == 0 {
		return nil, errors.New("invalid OAuth proxy CONNECT response")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("OAuth proxy CONNECT returned HTTP %d", response.StatusCode)
	}
	// An HTTP origin receives no request until CONNECT succeeds. Unsolicited
	// bytes are rejected rather than losing buffered tunnel data or accepting
	// a prefabricated provider response from a misconfigured proxy.
	if reader.Buffered() != 0 {
		return nil, errors.New("unexpected OAuth proxy CONNECT data")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := connection.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	completed = true
	return connection, nil
}

// ReadProviderResponse never includes a provider's error body, which can echo
// authorization codes or credentials. A response is successful only on 2xx.
func ReadProviderResponse(response *http.Response) ([]byte, error) {
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("OAuth endpoint returned HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxOAuthResponseBytes+1))
	if err != nil {
		return nil, errors.New("OAuth endpoint response could not be read")
	}
	if len(body) > maxOAuthResponseBytes {
		return nil, errors.New("OAuth endpoint response is too large")
	}
	return body, nil
}

func decodeProviderResponse(response *http.Response, destination any) error {
	body, err := ReadProviderResponse(response)
	if err != nil {
		return err
	}
	if err := common.Unmarshal(body, destination); err != nil {
		return errors.New("invalid OAuth provider response")
	}
	return nil
}

func FetchDiscovery(ctx context.Context, endpoint string) (map[string]any, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(endpoint), nil)
	if err != nil {
		return nil, errors.New("invalid OAuth discovery URL")
	}
	request.Header.Set("Accept", "application/json")
	response, err := providerHTTPClient.Do(request)
	if err != nil {
		return nil, errors.New("OAuth discovery request failed")
	}
	body, err := ReadProviderResponse(response)
	if err != nil {
		return nil, err
	}
	var discovery map[string]any
	if err := common.Unmarshal(body, &discovery); err != nil || discovery == nil {
		return nil, errors.New("invalid OAuth discovery response")
	}
	return discovery, nil
}
