package service

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const SubsiteDNSVerifyTXTPrefix = "_maple-verify."

type SubsiteDNSResolver interface {
	LookupTXT(context.Context, string) ([]string, error)
	LookupCNAME(context.Context, string) (string, error)
	LookupIPAddr(context.Context, string) ([]net.IPAddr, error)
}

func AddSubsiteDomain(ctx context.Context, siteID, actorID int, raw string, primary bool) (*model.SubsiteDomain, error) {
	domain, err := NormalizeSubsiteDomain(raw)
	if err != nil {
		return nil, err
	}
	if label, ok := strings.CutSuffix(domain, "."+model.SubsiteManagedDomainSuffix); ok && strings.HasPrefix(label, "s") {
		id, err := strconv.ParseInt(strings.TrimPrefix(label, "s"), 36, strconv.IntSize)
		if err == nil && id > 0 && domain == model.ManagedSubsiteDomain(int(id)) {
			return nil, ErrSubsiteDomainInvalid
		}
	}
	// A tenant may never claim the main site or an ingress/service hostname.
	for reserved := range strings.SplitSeq(os.Getenv("SUBSITE_RESERVED_DOMAINS"), ",") {
		if strings.EqualFold(strings.TrimSpace(reserved), domain) {
			return nil, ErrSubsiteDomainInvalid
		}
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	return model.AddSubsiteDomain(ctx, siteID, actorID, domain, hex.EncodeToString(token), primary)
}

func VerifySubsiteDomainDNS(ctx context.Context, resolver SubsiteDNSResolver, domain, token string) (bool, error) {
	normalized, err := NormalizeSubsiteDomain(domain)
	if err != nil {
		return false, err
	}
	if len(token) != 64 {
		return false, model.ErrSubsiteInvalid
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	records, err := resolver.LookupTXT(ctx, SubsiteDNSVerifyTXTPrefix+normalized+".")
	if err != nil {
		return false, errors.New("Domain ownership record not found")
	}
	for _, record := range records {
		if record == token || record == "maple-verify="+token {
			return true, nil
		}
	}
	return false, nil
}

func CheckSubsiteDomainCNAME(ctx context.Context, resolver SubsiteDNSResolver, domain, target string) (bool, error) {
	domain, err := NormalizeSubsiteDomain(domain)
	if err != nil {
		return false, err
	}
	target, err = NormalizeSubsiteDomain(target)
	if err != nil || domain == target {
		return false, model.ErrSubsiteInvalid
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cname, err := resolver.LookupCNAME(ctx, domain+".")
	if err == nil && strings.EqualFold(strings.TrimSuffix(cname, "."), target) {
		return true, nil
	}
	// Cloudflare's apex/proxied CNAME flattening has no visible CNAME. Every
	// resolved address must belong to the configured public ingress target.
	want, err := resolver.LookupIPAddr(ctx, target+".")
	if err != nil {
		return false, errors.New("Domain routing target lookup failed")
	}
	got, err := resolver.LookupIPAddr(ctx, domain+".")
	if err != nil {
		return false, errors.New("Domain routing lookup failed")
	}
	allowed := make(map[string]bool, len(want))
	for _, addr := range want {
		if !subsitePublicIP(addr.IP) {
			return false, ErrSubsiteDomainInvalid
		}
		allowed[addr.IP.String()] = true
	}
	if len(allowed) == 0 || len(got) == 0 {
		return false, nil
	}
	for _, addr := range got {
		if !subsitePublicIP(addr.IP) || !allowed[addr.IP.String()] {
			return false, nil
		}
	}
	return true, nil
}

var subsiteBlockedIPRanges = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func subsitePublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() {
		return false
	}
	for _, prefix := range subsiteBlockedIPRanges {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func CheckSubsiteDomainHTTPS(ctx context.Context, resolver SubsiteDNSResolver, domain string) error {
	return checkSubsiteDomainHTTPS(ctx, resolver, domain, 0)
}

func CheckManagedSubsiteDomainHTTPS(ctx context.Context, resolver SubsiteDNSResolver, domain string, siteID int) error {
	if siteID <= 0 {
		return model.ErrSubsiteInvalid
	}
	return checkSubsiteDomainHTTPS(ctx, resolver, domain, siteID)
}

func checkSubsiteDomainHTTPS(ctx context.Context, resolver SubsiteDNSResolver, domain string, siteID int) error {
	domain, err := NormalizeSubsiteDomain(domain)
	if err != nil {
		return err
	}
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	addresses, err := resolver.LookupIPAddr(ctx, domain+".")
	if err != nil || len(addresses) == 0 {
		return errors.New("Domain HTTPS lookup failed")
	}
	for _, addr := range addresses {
		if !subsitePublicIP(addr.IP) {
			return ErrSubsiteDomainInvalid
		}
	}
	// Resolve once and pin the transport dial to the validated addresses. TLS
	// still verifies the requested hostname. No proxy, redirects or second DNS
	// lookup may turn the probe into an internal-network request.
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: domain},
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			var last error
			for _, addr := range addresses {
				conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr.IP.String(), "443"))
				if err == nil {
					return conn, nil
				}
				last = err
			}
			return nil, last
		}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	method, path := http.MethodHead, "/"
	if siteID > 0 {
		method, path = http.MethodGet, "/api/status"
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+domain+path, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("Domain HTTPS certificate or connection verification failed")
	}
	defer resp.Body.Close()
	if siteID > 0 {
		var result struct {
			Success bool `json:"success"`
			Data    struct {
				Subsite *SubsiteTenant `json:"subsite"`
			} `json:"data"`
		}
		if resp.StatusCode != http.StatusOK || common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &result) != nil || !result.Success || result.Data.Subsite == nil || result.Data.Subsite.ID != siteID || result.Data.Subsite.Domain != domain || result.Data.Subsite.Status != model.SubsiteActive {
			return errors.New("Subsite HTTPS verification is pending")
		}
		return nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 500 {
		return errors.New("Domain HTTPS endpoint is not ready")
	}
	return nil
}
