package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type subsiteRelayResolverFixture struct {
	addresses []net.IPAddr
	lookups   int
}

func (resolver *subsiteRelayResolverFixture) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	resolver.lookups++
	return resolver.addresses, nil
}

type subsiteRelayDialFixture struct{ addresses []string }

func (dialer *subsiteRelayDialFixture) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	dialer.addresses = append(dialer.addresses, address)
	return nil, errors.New("fixture dial stopped")
}

func TestSubsiteRelayPinsOnlyPublicDNSAnswers(t *testing.T) {
	for _, test := range []struct {
		name string
		ips  []string
		want []string
	}{
		{"public pinned", []string{"1.1.1.1", "2606:4700:4700::1111"}, []string{"1.1.1.1:443", "[2606:4700:4700::1111]:443"}},
		{"private", []string{"10.0.0.1"}, nil},
		{"mixed DNS", []string{"1.1.1.1", "127.0.0.1"}, nil},
		{"metadata", []string{"169.254.169.254"}, nil},
		{"IPv4 mapped", []string{"::ffff:127.0.0.1"}, nil},
		{"IPv6 local", []string{"fc00::1"}, nil},
		{"IPv6 transition", []string{"64:ff9b::a00:1"}, nil},
		{"carrier NAT", []string{"100.64.0.1"}, nil},
		{"empty DNS", nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			resolver := &subsiteRelayResolverFixture{}
			for _, ip := range test.ips {
				resolver.addresses = append(resolver.addresses, net.IPAddr{IP: net.ParseIP(ip)})
			}
			dialer := &subsiteRelayDialFixture{}
			_, err := subsiteRelayDialContext(resolver, dialer)(context.Background(), "tcp", "api.example.com:443")
			require.Error(t, err)
			assert.Equal(t, 1, resolver.lookups, "the numeric dial must not perform another DNS lookup")
			assert.Equal(t, test.want, dialer.addresses)
		})
	}
}

func TestSubsiteRelayRejectsUnsafeActualEndpointWithoutContact(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer upstream.Close()
	for _, raw := range []string{upstream.URL, "https://127.0.0.1/v1", "https://169.254.169.254/v1", "http://example.com/v1", "https://example.com:8443/v1", "https://secret@example.com/v1", "https://localhost/v1", "https://example.com/v1#fragment"} {
		t.Run(raw, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodGet, raw, nil)
			require.NoError(t, err)
			response, err := SubsiteRelayHTTPClient().Do(request)
			require.Error(t, err)
			assert.Nil(t, response)
		})
	}
	assert.Zero(t, calls.Load(), "rejected addresses must receive no upstream request")
	target, err := url.Parse("wss://api.example.com/v1/responses")
	require.NoError(t, err)
	require.NoError(t, ValidateSubsiteRelayURL(target, true))
	assert.Error(t, ValidateSubsiteRelayURL(target, false))
}
