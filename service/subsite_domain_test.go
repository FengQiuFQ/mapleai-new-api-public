package service

import (
	"context"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"net"
	"strings"
	"testing"
)

type subsiteTestResolver struct {
	txt   []string
	cname string
	ips   []net.IPAddr
}

func (r subsiteTestResolver) LookupTXT(context.Context, string) ([]string, error) { return r.txt, nil }
func (r subsiteTestResolver) LookupCNAME(context.Context, string) (string, error) {
	return r.cname, nil
}
func (r subsiteTestResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return r.ips, nil
}

func TestSubsiteDomainOwnershipAndProbeBoundaries(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "2130706433", "0x7f.0.0.1", "https://tenant.example.com", "tenant.example.com:443", "tenant.local", "*.example.com", "tenant.example.com\\x", "tenant.example.com\n.evil.com"} {
		_, err := NormalizeSubsiteDomain(raw)
		assert.Error(t, err, raw)
	}
	domain, err := NormalizeSubsiteDomain("Tenant.Example.COM.")
	require.NoError(t, err)
	assert.Equal(t, "tenant.example.com", domain)
	token := strings.Repeat("a", 64)
	verified, err := VerifySubsiteDomainDNS(context.Background(), subsiteTestResolver{txt: []string{"maple-verify=" + token}}, domain, token)
	require.NoError(t, err)
	assert.True(t, verified)
	verified, err = VerifySubsiteDomainDNS(context.Background(), subsiteTestResolver{txt: []string{token + "-other"}}, domain, token)
	require.NoError(t, err)
	assert.False(t, verified)
	for _, raw := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1", "169.254.169.254", "10.0.0.1", "fc00::1", "100.64.0.1", "198.18.0.1", "64:ff9b::7f00:1"} {
		resolver := subsiteTestResolver{ips: []net.IPAddr{{IP: net.ParseIP("1.1.1.1")}, {IP: net.ParseIP(raw)}}}
		err := CheckSubsiteDomainHTTPS(context.Background(), resolver, domain)
		assert.ErrorIs(t, err, ErrSubsiteDomainInvalid, raw)
	}
	_, err = NormalizeSubsiteBrand(model.Subsite{SiteName: "Valid", LogoURL: "https://image.example.com/logo.svg?format=png"})
	assert.ErrorIs(t, err, model.ErrSubsiteInvalid)
	_, err = NormalizeSubsiteBrand(model.Subsite{SiteName: "Valid", ContactURL: "https://127.0.0.1/"})
	assert.Error(t, err)
}
