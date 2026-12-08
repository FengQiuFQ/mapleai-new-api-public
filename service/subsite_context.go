package service

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/model"
	"golang.org/x/net/idna"
)

type subsiteTenantContextKey struct{}

// SubsiteTenant contains only public tenant metadata. The trusted-ingress
// middleware owns selection; raw Host and Forwarded headers are never read here.
type SubsiteTenant struct {
	ID                        int    `json:"id"`
	OwnerUserID               int    `json:"-"`
	Status                    string `json:"status"`
	Domain                    string `json:"domain"`
	SiteName                  string `json:"site_name"`
	SiteSubtitle              string `json:"site_subtitle"`
	LogoURL                   string `json:"logo_url"`
	ContactURL                string `json:"contact_url"`
	FooterText                string `json:"footer_text"`
	ModelPlazaDescription     string `json:"model_plaza_description"`
	ShowMainAnnouncements     bool   `json:"show_main_announcements"`
	ShowSelfOperatedMonitor   bool   `json:"show_self_operated_monitor"`
	UsageRankingPublicEnabled bool   `json:"usage_ranking_public_enabled"`
}

func WithSubsiteTenant(ctx context.Context, tenant *SubsiteTenant) context.Context {
	return context.WithValue(ctx, subsiteTenantContextKey{}, tenant)
}

func SubsiteTenantFromContext(ctx context.Context) (*SubsiteTenant, bool) {
	tenant, ok := ctx.Value(subsiteTenantContextKey{}).(*SubsiteTenant)
	return tenant, ok && tenant != nil && tenant.ID > 0
}

func subsiteTenant(row *model.Subsite, domain string) *SubsiteTenant {
	return &SubsiteTenant{ID: row.ID, OwnerUserID: row.OwnerUserID, Status: row.Status, Domain: domain,
		SiteName: row.SiteName, SiteSubtitle: row.SiteSubtitle, LogoURL: row.LogoURL, ContactURL: row.ContactURL,
		FooterText: row.FooterText, ModelPlazaDescription: row.ModelPlazaDescription,
		ShowMainAnnouncements: row.ShowMainAnnouncements, ShowSelfOperatedMonitor: row.ShowSelfOperatedMonitor,
		UsageRankingPublicEnabled: row.UsageRankingPublicEnabled}
}

func ResolveSubsiteByDomain(ctx context.Context, rawDomain string) (*SubsiteTenant, error) {
	domain, err := NormalizeSubsiteDomain(rawDomain)
	if err != nil {
		return nil, err
	}
	row, err := model.GetSubsiteByVerifiedDomain(ctx, domain)
	if err != nil {
		return nil, err
	}
	return subsiteTenant(row, domain), nil
}

func GetActiveSubsiteByID(ctx context.Context, id int) (*SubsiteTenant, error) {
	if id <= 0 {
		return nil, model.ErrSubsiteInvalid
	}
	var row model.Subsite
	if err := model.DB.WithContext(ctx).Where("id = ? AND status = ?", id, model.SubsiteActive).First(&row).Error; err != nil {
		return nil, err
	}
	return subsiteTenant(&row, ""), nil
}

var ErrSubsiteDomainInvalid = errors.New("Invalid subsite domain")

func NormalizeSubsiteDomain(raw string) (string, error) {
	domain := strings.TrimSuffix(strings.TrimSpace(raw), ".")
	if domain == "" || strings.ContainsAny(domain, "/\\:@?#%*[]") || strings.ContainsFunc(domain, unicode.IsControl) {
		return "", ErrSubsiteDomainInvalid
	}
	domain, err := idna.Lookup.ToASCII(domain)
	domain = strings.ToLower(domain)
	if err != nil || len(domain) > 253 || net.ParseIP(domain) != nil {
		return "", ErrSubsiteDomainInvalid
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return "", ErrSubsiteDomainInvalid
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrSubsiteDomainInvalid
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '-' {
				return "", ErrSubsiteDomainInvalid
			}
		}
	}
	tld := labels[len(labels)-1]
	if !strings.ContainsFunc(tld, unicode.IsLetter) || tld == "localhost" || tld == "local" || tld == "internal" || tld == "invalid" || tld == "arpa" || strings.HasPrefix(tld, "0x") {
		return "", ErrSubsiteDomainInvalid
	}
	return domain, nil
}

func validSubsiteText(value string, maxRunes int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= maxRunes && !strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

func validSubsiteBrandURL(raw string, image bool) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 1024 || strings.ContainsFunc(raw, unicode.IsControl) || strings.Contains(raw, "\\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Port() != "" || u.Fragment != "" {
		return false
	}
	if _, err = NormalizeSubsiteDomain(u.Hostname()); err != nil {
		return false
	}
	path := strings.ToLower(u.Path)
	if image && (strings.Contains(path, ".svg") || strings.Contains(strings.ToLower(u.RawQuery), "svg")) {
		return false
	}
	return true
}

func NormalizeSubsiteBrand(input model.Subsite) (model.Subsite, error) {
	input.SiteName = strings.TrimSpace(input.SiteName)
	input.SiteSubtitle = strings.TrimSpace(input.SiteSubtitle)
	input.LogoURL = strings.TrimSpace(input.LogoURL)
	input.ContactURL = strings.TrimSpace(input.ContactURL)
	input.FooterText = strings.TrimSpace(input.FooterText)
	input.ModelPlazaDescription = strings.TrimSpace(input.ModelPlazaDescription)
	if input.SiteName == "" || !validSubsiteText(input.SiteName, 120) || !validSubsiteText(input.SiteSubtitle, 200) || !validSubsiteText(input.FooterText, 500) || !validSubsiteText(input.ModelPlazaDescription, 10000) || !validSubsiteBrandURL(input.LogoURL, true) || !validSubsiteBrandURL(input.ContactURL, false) {
		return input, model.ErrSubsiteInvalid
	}
	for _, value := range []string{input.SiteName, input.SiteSubtitle, input.LogoURL, input.ContactURL, input.FooterText, input.ModelPlazaDescription} {
		if _, leaks := MapleDetectLeak([]byte(value), false); leaks {
			return input, model.ErrSubsiteInvalid
		}
	}
	return input, nil
}

func AuthorizeSubsiteGroup(ctx context.Context, userID int, group string) (float64, error) {
	tenant, ok := SubsiteTenantFromContext(ctx)
	if !ok {
		return 1, nil
	}
	return model.AuthorizeSubsiteGroup(ctx, tenant.ID, userID, group)
}
