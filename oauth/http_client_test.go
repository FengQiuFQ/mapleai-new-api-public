package oauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func oauthPublicLookup(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
}

func oauthNoProxy(*http.Request) (*url.URL, error) { return nil, nil }

func oauthHTTPFixture(t *testing.T, handler http.Handler) (*http.Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := newProviderHTTPClient(oauthPublicLookup, func(ctx context.Context, network, address string) (net.Conn, error) {
		assert.Equal(t, "8.8.8.8:80", address)
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}, oauthNoProxy)
	return client, server
}

func TestProviderHTTPRejectsUnsafeTargetsBeforeDial(t *testing.T) {
	settings := system_setting.GetFetchSetting()
	original := *settings
	*settings = system_setting.FetchSetting{AllowedPorts: []string{"80", "443"}}
	t.Cleanup(func() { *settings = original })
	for _, endpoint := range []string{
		"http://127.0.0.1/", "http://10.0.0.1/", "http://169.254.169.254/", "http://0.0.0.0/",
		"http://[::1]/", "http://[fe80::1]/", "http://[::ffff:127.0.0.1]/", "http://provider.test:22/",
		"http://user:password@provider.test/", "http://provider.test/#fragment", "file:///etc/passwd",
	} {
		t.Run(endpoint, func(t *testing.T) {
			var dials atomic.Int64
			client := newProviderHTTPClient(oauthPublicLookup, func(context.Context, string, string) (net.Conn, error) {
				dials.Add(1)
				return nil, errors.New("unexpected dial")
			}, oauthNoProxy)
			_, err := client.Get(endpoint)
			assert.Error(t, err)
			assert.Zero(t, dials.Load())
		})
	}
	t.Run("mixed DNS addresses", func(t *testing.T) {
		var dials atomic.Int64
		client := newProviderHTTPClient(func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("127.0.0.1")}}, nil
		}, func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("unexpected dial")
		}, oauthNoProxy)
		_, err := client.Get("http://provider.test/")
		assert.Error(t, err)
		assert.Zero(t, dials.Load())
	})
}

func TestProviderHTTPPinsOneDNSResolutionAndDoesNotFollowRedirect(t *testing.T) {
	var requests, lookups atomic.Int64
	client, _ := oauthHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, "provider.test", r.Host)
		assert.Equal(t, "Bearer fixture-secret", r.Header.Get("Authorization"))
		w.Header().Set("Location", "http://127.0.0.1/steal")
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = io.WriteString(w, `{"access_token":"fixture-secret"}`)
	}))
	client.Transport.(*providerTransport).lookup = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		assert.Equal(t, "provider.test", host)
		lookups.Add(1)
		return oauthPublicLookup(ctx, host)
	}
	request, err := http.NewRequest(http.MethodPost, "http://provider.test/token", strings.NewReader("code=fixture-code"))
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer fixture-secret")
	response, err := client.Do(request)
	require.NoError(t, err)
	_, err = ReadProviderResponse(response)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "fixture-secret")
	assert.EqualValues(t, 1, requests.Load())
	assert.EqualValues(t, 1, lookups.Load())
}

func TestProviderHTTPBoundsStatusBodyAndLifetime(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusInternalServerError} {
		response := &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"access_token":"secret-from-error-body"}`))}
		_, err := ReadProviderResponse(response)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "secret-from-error-body")
	}
	response := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", maxOAuthResponseBytes+1)))}
	_, err := ReadProviderResponse(response)
	require.ErrorContains(t, err, "too large")
	client, _ := oauthHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	client.Timeout = 40 * time.Millisecond
	_, err = client.Get("http://provider.test/slow")
	require.Error(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://provider.test/cancelled", nil)
	require.NoError(t, err)
	_, err = client.Do(request)
	assert.ErrorIs(t, err, context.Canceled)
}

func oauthCONNECTProxy(t *testing.T, encrypted bool, targetAddress, pinnedTarget string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	connects := &atomic.Int64{}
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connects.Add(1)
		assert.Equal(t, http.MethodConnect, r.Method)
		assert.Equal(t, pinnedTarget, r.Host)
		assert.Empty(t, r.Header.Get("Authorization"))
		upstream, err := net.Dial("tcp", targetAddress)
		if !assert.NoError(t, err) {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer upstream.Close()
		connection, buffered, err := w.(http.Hijacker).Hijack()
		if !assert.NoError(t, err) {
			return
		}
		defer connection.Close()
		_, _ = fmt.Fprint(connection, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { _, _ = io.Copy(upstream, buffered); upstream.Close() }()
		_, _ = io.Copy(connection, upstream)
	}))
	if encrypted {
		proxy.StartTLS()
	} else {
		proxy.Start()
	}
	t.Cleanup(proxy.Close)
	return proxy, connects
}

func TestProviderHTTPTrustedProxyReceivesPinnedTargetAndOriginalHost(t *testing.T) {
	for _, encryptedProxy := range []bool{false, true} {
		t.Run(map[bool]string{false: "http", true: "https"}[encryptedProxy], func(t *testing.T) {
			var calls atomic.Int64
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, "/discovery?format=json", r.RequestURI)
				assert.Equal(t, "provider.test", r.Host)
				_, _ = io.WriteString(w, `{"issuer":"https://provider.test"}`)
			})
			provider := httptest.NewServer(handler)
			t.Cleanup(provider.Close)
			proxy, connects := oauthCONNECTProxy(t, encryptedProxy, provider.Listener.Addr().String(), "8.8.8.8:80")
			proxyURL, err := url.Parse(proxy.URL)
			require.NoError(t, err)
			client := newProviderHTTPClient(oauthPublicLookup, (&net.Dialer{}).DialContext, http.ProxyURL(proxyURL))
			if encryptedProxy {
				roots := x509.NewCertPool()
				roots.AddCert(proxy.Certificate())
				client.Transport.(*providerTransport).tlsConfig = &tls.Config{RootCAs: roots}
			}
			response, err := client.Get("http://provider.test/discovery?format=json")
			require.NoError(t, err)
			_, err = ReadProviderResponse(response)
			require.NoError(t, err)
			assert.EqualValues(t, 1, calls.Load())
			assert.EqualValues(t, 1, connects.Load())
		})
	}
}

func oauthTLSFixture(t *testing.T, handler http.Handler) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	certificate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "provider.test"}, DNSNames: []string{"provider.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, &key.PublicKey, key)
	require.NoError(t, err)
	parsed, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return server, roots
}

func TestProviderHTTPPinsTLSAddressAndVerifiesProviderIdentity(t *testing.T) {
	server, roots := oauthTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "provider.test", r.TLS.ServerName)
		assert.Equal(t, "provider.test", r.Host)
		_, _ = io.WriteString(w, `{"issuer":"https://provider.test"}`)
	}))
	client := newProviderHTTPClient(oauthPublicLookup, func(ctx context.Context, network, address string) (net.Conn, error) {
		assert.Equal(t, "8.8.8.8:443", address)
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}, oauthNoProxy)
	client.Transport.(*providerTransport).tlsConfig = &tls.Config{RootCAs: roots}
	response, err := client.Get("https://provider.test/discovery")
	require.NoError(t, err)
	_, err = ReadProviderResponse(response)
	require.NoError(t, err)
	_, err = client.Get("https://wrong-provider.test/discovery")
	assert.Error(t, err, "the pinned address must not bypass hostname verification")
}

func TestProviderHTTPProxyCONNECTPinsTargetAndPreservesInnerTLS(t *testing.T) {
	for _, encryptedProxy := range []bool{false, true} {
		t.Run(map[bool]string{false: "http", true: "https"}[encryptedProxy], func(t *testing.T) {
			var providerCalls atomic.Int64
			provider, roots := oauthTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				providerCalls.Add(1)
				assert.Equal(t, "provider.test", r.TLS.ServerName)
				assert.Equal(t, "provider.test", r.Host)
				assert.Equal(t, "Bearer fixture-token", r.Header.Get("Authorization"))
				assert.Empty(t, r.Header.Get("Proxy-Authorization"))
				_, _ = io.WriteString(w, `{"access_token":"fixture-result"}`)
			}))
			proxy, connects := oauthCONNECTProxy(t, encryptedProxy, provider.Listener.Addr().String(), "8.8.8.8:443")
			if encryptedProxy {
				roots.AddCert(proxy.Certificate())
			}
			proxyURL, err := url.Parse(proxy.URL)
			require.NoError(t, err)
			client := newProviderHTTPClient(oauthPublicLookup, (&net.Dialer{}).DialContext, http.ProxyURL(proxyURL))
			client.Transport.(*providerTransport).tlsConfig = &tls.Config{RootCAs: roots}
			request, err := http.NewRequest(http.MethodPost, "https://provider.test/token", strings.NewReader("code=fixture-code"))
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer fixture-token")
			response, err := client.Do(request)
			require.NoError(t, err)
			_, err = ReadProviderResponse(response)
			require.NoError(t, err)
			assert.EqualValues(t, 1, connects.Load())
			assert.EqualValues(t, 1, providerCalls.Load())
			_, err = client.Get("https://wrong-provider.test/token")
			assert.Error(t, err, "CONNECT must preserve inner provider certificate verification")
			assert.EqualValues(t, 2, connects.Load())
			assert.EqualValues(t, 1, providerCalls.Load(), "no HTTP request reaches a provider with the wrong certificate")
		})
	}
}

func TestDiscoveryAndProviderFlowsRejectInvalidResponses(t *testing.T) {
	original := providerHTTPClient
	t.Cleanup(func() { providerHTTPClient = original })
	for _, fixture := range []struct {
		name, body string
		status     int
	}{
		{"non-success containing tokens", `{"access_token":"secret","sub":"user","email":"user@example.com"}`, 500},
		{"oversize", strings.Repeat("x", maxOAuthResponseBytes+1), 200},
		{"malformed", `{"access_token":`, 200},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			providerHTTPClient, _ = oauthHTTPFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(fixture.status)
				_, _ = io.WriteString(w, fixture.body)
			}))
			_, err := FetchDiscovery(context.Background(), "http://provider.test/discovery")
			assert.Error(t, err)
			provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{Name: "fixture", TokenEndpoint: "http://provider.test/token", UserInfoEndpoint: "http://provider.test/user", UserIdField: "sub", EmailField: "email"})
			_, err = provider.ExchangeToken(context.Background(), "fixture-code", nil)
			assert.Error(t, err)
			_, err = provider.GetUserInfo(context.Background(), &OAuthToken{AccessToken: "fixture-token"})
			assert.Error(t, err)
		})
	}
}

type nativeProviderTransport func(*http.Request) (*http.Response, error)

func (transport nativeProviderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestNativeProvidersUseBoundedSharedTransport(t *testing.T) {
	original := providerHTTPClient
	t.Cleanup(func() { providerHTTPClient = original })
	for _, fixture := range []struct {
		name, body string
		status     int
	}{
		{"provider error does not echo credentials", `{"message":"fixture-token","access_token":"fixture-token","id":"123","username":"fixture-user"}`, http.StatusBadRequest},
		{"oversize response", strings.Repeat(" ", maxOAuthResponseBytes+1), http.StatusOK},
		{"invalid JSON", `{"access_token":`, http.StatusOK},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var requests atomic.Int64
			providerHTTPClient = &http.Client{Transport: nativeProviderTransport(func(request *http.Request) (*http.Response, error) {
				requests.Add(1)
				require.Equal(t, "https", request.URL.Scheme)
				return &http.Response{StatusCode: fixture.status, Body: io.NopCloser(strings.NewReader(fixture.body)), Header: make(http.Header)}, nil
			})}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			for _, provider := range []Provider{&GitHubProvider{}, &DiscordProvider{}, &LinuxDOProvider{}} {
				_, err := provider.ExchangeToken(context.Background(), "fixture-code", c)
				require.Error(t, err, provider.GetName())
				require.NotContains(t, err.Error(), "fixture-token")
				_, err = provider.GetUserInfo(context.Background(), &OAuthToken{AccessToken: "fixture-token"})
				require.Error(t, err, provider.GetName())
				require.NotContains(t, err.Error(), "fixture-token")
			}
			_, err := (&GitHubProvider{}).GetVerifiedEmails(context.Background(), &OAuthToken{AccessToken: "fixture-token"})
			require.Error(t, err)
			require.NotContains(t, err.Error(), "fixture-token")
			require.EqualValues(t, 7, requests.Load())
		})
	}
}
