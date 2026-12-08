package service

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type vendorRoundTrip func(*http.Request) (*http.Response, error)

func (f vendorRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func TestOfficialVendorStatusURLAndResolvedAddressAreRestricted(t *testing.T) {
	for _, raw := range []string{"http://status.openai.com", "https://user:pass@status.openai.com", "https://status.openai.com:444/api/v2/status.json", "https://127.0.0.1", "https://status.openai.com.evil.example", "https://evil.example"} {
		require.False(t, validVendorStatusURL(raw), raw)
	}
	require.True(t, validVendorStatusURL("https://status.openai.com/api/v2/summary.json"))
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "192.0.2.1", "::1", "::ffff:10.0.0.1", "fc00::1"} {
		require.False(t, isPublicVendorIP(netip.MustParseAddr(raw)), raw)
	}
	require.True(t, isPublicVendorIP(netip.MustParseAddr("1.1.1.1")))
	require.True(t, isPublicVendorIP(netip.MustParseAddr("2606:4700:4700::1111")))
}

func TestOfficialVendorStatusParsingNeverConvertsInvalidFeedToHealthy(t *testing.T) {
	source := officialVendorSources[0]
	for _, body := range []string{"null", "{}", "[]", "not-json", `{"status":{"indicator":"unexpected"}}`} {
		_, _, err := parseVendorStatus(source, []byte(body))
		require.Error(t, err, body)
	}
	for indicator, want := range map[string]string{"none": "operational", "minor": "degraded", "major": "outage", "critical": "outage", "maintenance": "maintenance"} {
		status, _, err := parseVendorStatus(source, []byte(`{"status":{"indicator":"`+indicator+`"}}`))
		require.NoError(t, err)
		require.Equal(t, want, status)
	}
	google := officialVendorSources[3]
	status, _, err := parseVendorStatus(google, []byte(`[{"severity":"high","end":"","affected_products":[{"title":"Vertex AI"}]}]`))
	require.NoError(t, err)
	require.Equal(t, "outage", status)
	status, _, err = parseVendorStatus(google, []byte(`[{"severity":"high","end":"done","affected_products":[{"title":"Vertex AI"}]},{"severity":"high","affected_products":[{"title":"Other Product"}]}]`))
	require.NoError(t, err)
	require.Equal(t, "operational", status)
}

func TestOfficialVendorStatusCachesRealFactsAndKeepsLinkOnlyUnknown(t *testing.T) {
	var requests atomic.Int64
	client := &http.Client{Transport: vendorRoundTrip(func(request *http.Request) (*http.Response, error) {
		requests.Add(1)
		body := `{"status":{"indicator":"none","description":"Operational"}}`
		if strings.Contains(request.URL.Path, "incidents.json") {
			body = "[]"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	now := time.Unix(1800000000, 0)
	service := &vendorStatusService{client: client, now: func() time.Time { return now }}
	snapshot := service.get(context.Background())
	require.False(t, snapshot.Refreshing)
	require.Len(t, snapshot.Vendors, 15)
	for _, vendor := range snapshot.Vendors {
		if vendor.LinkOnly {
			require.Equal(t, "unknown", vendor.Status)
			require.Zero(t, vendor.CheckedAt)
		} else {
			require.Equal(t, "operational", vendor.Status)
			require.Equal(t, now.Unix(), vendor.CheckedAt)
		}
	}
	count := requests.Load()
	service.get(context.Background())
	require.Equal(t, count, requests.Load())
	service.mu.Lock()
	service.snapshot.Vendors[0].CheckedAt = now.Add(-11 * time.Minute).Unix()
	service.mu.Unlock()
	stale := service.get(context.Background())
	require.Equal(t, "unknown", stale.Vendors[0].Status)
	require.True(t, stale.Vendors[0].Stale)
}
