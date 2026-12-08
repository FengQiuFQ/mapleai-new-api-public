package service

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type vendorStatusSource struct {
	id, name, category, url, mode string
	keywords                      []string
}

var officialVendorSources = []vendorStatusSource{
	{id: "openai", name: "OpenAI", category: "overseas", url: "https://status.openai.com", mode: "statuspage"},
	{id: "anthropic", name: "Anthropic", category: "overseas", url: "https://status.claude.com", mode: "statuspage"},
	{id: "google_ai_studio", name: "Google AI Studio", category: "overseas", url: "https://aistudio.google.com/status"},
	{id: "google_vertex_ai", name: "Google Vertex AI", category: "overseas", url: "https://status.cloud.google.com", mode: "google", keywords: []string{"vertex", "gemini"}},
	{id: "google_gemini_app", name: "Google Gemini", category: "overseas", url: "https://www.google.com/appsstatus/dashboard/", mode: "google", keywords: []string{"gemini"}},
	{id: "xai", name: "xAI", category: "overseas", url: "https://status.x.ai"},
	{id: "mistral", name: "Mistral AI", category: "overseas", url: "https://status.mistral.ai", mode: "statuspage"},
	{id: "cohere", name: "Cohere", category: "overseas", url: "https://status.cohere.com", mode: "statuspage"},
	{id: "perplexity", name: "Perplexity", category: "overseas", url: "https://status.perplexity.com", mode: "statuspage"},
	{id: "deepseek", name: "DeepSeek", category: "domestic", url: "https://status.deepseek.com"},
	{id: "moonshot", name: "Moonshot AI", category: "domestic", url: "https://status.moonshot.cn", mode: "statuspage"},
	{id: "zhipu", name: "Zhipu AI", category: "domestic", url: "https://bigmodel.cn/status"},
	{id: "aliyun", name: "Alibaba Cloud", category: "domestic", url: "https://status.aliyun.com"},
	{id: "baidu", name: "Baidu AI Cloud", category: "domestic", url: "https://cloud.baidu.com/status.html"},
	{id: "openrouter", name: "OpenRouter", category: "gateway", url: "https://status.openrouter.ai"},
}

type VendorStatusItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	URL         string `json:"url"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
	CheckedAt   int64  `json:"checked_at,omitempty"`
	Stale       bool   `json:"stale"`
	LinkOnly    bool   `json:"link_only"`
}
type VendorStatusSnapshot struct {
	UpdatedAt  int64              `json:"updated_at"`
	Refreshing bool               `json:"refreshing"`
	Vendors    []VendorStatusItem `json:"vendors"`
}

type vendorStatusService struct {
	mu        sync.Mutex
	client    *http.Client
	now       func() time.Time
	snapshot  VendorStatusSnapshot
	fetchedAt time.Time
	done      chan struct{}
}

var officialVendorStatus = &vendorStatusService{client: newVendorStatusHTTPClient(), now: time.Now}

func validVendorStatusURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	for _, source := range officialVendorSources {
		known, _ := url.Parse(source.url)
		if u.Hostname() == known.Hostname() {
			return true
		}
	}
	return false
}

func isPublicVendorIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, block := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return false
		}
	}
	return true
}

func newVendorStatusHTTPClient() *http.Client {
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 4 * time.Second, MaxIdleConnsPerHost: 2}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil || port != "443" || !validVendorStatusURL("https://"+host) {
			return nil, errors.New("status source is not allowed")
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if !isPublicVendorIP(ip) {
				return nil, errors.New("status source resolved to a restricted address")
			}
		}
		dialer := &net.Dialer{Timeout: 3 * time.Second}
		var lastErr error
		for _, ip := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr == nil {
			lastErr = errors.New("status source has no addresses")
		}
		return nil, lastErr
	}
	return &http.Client{Transport: transport, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func baseVendorStatus(source vendorStatusSource) VendorStatusItem {
	return VendorStatusItem{ID: source.id, Name: source.name, Category: source.category, URL: source.url, Status: "unknown", LinkOnly: source.mode == ""}
}

// A single bounded refresh serves all users. No request parameters control a
// destination, and stale facts retain their checked_at instead of implying a
// new successful observation. Link-only vendors always remain unknown.
func GetOfficialVendorStatus(ctx context.Context) VendorStatusSnapshot {
	return officialVendorStatus.get(ctx)
}
func (s *vendorStatusService) get(ctx context.Context) VendorStatusSnapshot {
	s.mu.Lock()
	if s.done == nil && (s.fetchedAt.IsZero() || s.now().Sub(s.fetchedAt) >= 2*time.Minute) {
		s.done = make(chan struct{})
		go s.refresh()
	}
	done := s.done
	cold := len(s.snapshot.Vendors) == 0
	s.mu.Unlock()
	if cold && done != nil {
		timer := time.NewTimer(1200 * time.Millisecond)
		select {
		case <-done:
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := VendorStatusSnapshot{UpdatedAt: s.snapshot.UpdatedAt, Refreshing: s.done != nil, Vendors: append([]VendorStatusItem(nil), s.snapshot.Vendors...)}
	if len(result.Vendors) == 0 {
		for _, source := range officialVendorSources {
			result.Vendors = append(result.Vendors, baseVendorStatus(source))
		}
	}
	for i := range result.Vendors {
		item := &result.Vendors[i]
		if item.CheckedAt > 0 && s.now().Unix()-item.CheckedAt >= 120 {
			item.Stale = true
		}
		if item.CheckedAt > 0 && s.now().Unix()-item.CheckedAt > 600 {
			item.Status = "unknown"
			item.Description = ""
		}
	}
	return result
}

func (s *vendorStatusService) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s.mu.Lock()
	previous := append([]VendorStatusItem(nil), s.snapshot.Vendors...)
	s.mu.Unlock()
	now := s.now()
	items := make([]VendorStatusItem, len(officialVendorSources))
	var wait sync.WaitGroup
	for index, source := range officialVendorSources {
		wait.Add(1)
		go func(index int, source vendorStatusSource) {
			defer wait.Done()
			item := baseVendorStatus(source)
			if source.mode != "" {
				status, description, err := s.probe(ctx, source)
				if err == nil {
					item.Status, item.Description, item.CheckedAt = status, description, now.Unix()
				} else if index < len(previous) && previous[index].ID == source.id && previous[index].CheckedAt > 0 && now.Unix()-previous[index].CheckedAt <= 600 {
					item = previous[index]
					item.Stale = true
				}
			}
			items[index] = item
		}(index, source)
	}
	wait.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot = VendorStatusSnapshot{UpdatedAt: now.Unix(), Vendors: items}
	s.fetchedAt = now
	close(s.done)
	s.done = nil
}

func (s *vendorStatusService) probe(ctx context.Context, source vendorStatusSource) (string, string, error) {
	path := "/api/v2/summary.json"
	if source.mode == "google" {
		path = "/incidents.json"
		if source.id == "google_gemini_app" {
			path = "/appsstatus/dashboard/incidents.json"
		}
	}
	u, _ := url.Parse(source.url)
	u.Path = path
	u.RawQuery = ""
	u.Fragment = ""
	load := func(raw string) ([]byte, error) {
		if !validVendorStatusURL(raw) {
			return nil, errors.New("status source is not allowed")
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("User-Agent", "MapleAI-Status/1.0")
		response, err := s.client.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("status source HTTP %d", response.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 512*1024+1))
		if len(body) > 512*1024 {
			return nil, errors.New("status response exceeds limit")
		}
		return body, err
	}
	body, err := load(u.String())
	if err != nil && source.mode == "statuspage" {
		u.Path = "/api/v2/status.json"
		body, err = load(u.String())
	}
	if err != nil {
		return "", "", err
	}
	return parseVendorStatus(source, body)
}

func parseVendorStatus(source vendorStatusSource, body []byte) (string, string, error) {
	if source.mode == "google" {
		var entries []struct {
			End      string `json:"end"`
			Severity string `json:"severity"`
			Impact   string `json:"status_impact"`
			Affected []struct {
				Title string `json:"title"`
			} `json:"affected_products"`
		}
		if err := common.Unmarshal(body, &entries); err != nil {
			return "", "", err
		}
		if strings.TrimSpace(string(body)) == "null" {
			return "", "", errors.New("missing incident list")
		}
		status := "operational"
		for _, entry := range entries {
			if entry.End != "" {
				continue
			}
			matched := false
			for _, product := range entry.Affected {
				for _, keyword := range source.keywords {
					if strings.Contains(strings.ToLower(product.Title), keyword) {
						matched = true
					}
				}
			}
			if !matched {
				continue
			}
			if entry.Impact == "SERVICE_OUTAGE" || entry.Severity == "high" {
				return "outage", "", nil
			}
			status = "degraded"
		}
		return status, "", nil
	}
	var response struct {
		Status struct {
			Indicator   string `json:"indicator"`
			Description string `json:"description"`
		} `json:"status"`
	}
	if err := common.Unmarshal(body, &response); err != nil {
		return "", "", err
	}
	status := map[string]string{"none": "operational", "minor": "degraded", "major": "outage", "critical": "outage", "maintenance": "maintenance"}[strings.ToLower(response.Status.Indicator)]
	if status == "" {
		return "", "", errors.New("unknown official status indicator")
	}
	runes := []rune(strings.TrimSpace(response.Status.Description))
	if len(runes) > 200 {
		runes = runes[:200]
	}
	return status, string(runes), nil
}
