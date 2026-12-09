/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package middleware

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

const (
	mapleAPIContentSecurityPolicy = "default-src 'none'; frame-ancestors 'none'"
	// Camera, microphone and clipboard stay allowed: the playground uses
	// speech input and admin-configured chat pages are framed with
	// allow="camera; microphone".
	maplePermissionsPolicy = "accelerometer=(), geolocation=(), gyroscope=(), magnetometer=(), payment=(), usb=()"
)

// mapleHeadersBase holds what the HTML policy derives from the served shell
// and the environment at startup.
type mapleHeadersBase struct {
	inlineScriptHashes []string
	scriptOrigins      []string
	connectOrigins     []string
}

// mapleHeadersPolicy is the compiled, immutable form of the maple_headers
// options.
type mapleHeadersPolicy struct {
	enabled          bool
	documentCSPName  string
	documentCSP      string
	documentBaseline string
	documentFraming  string
	strictTransport  string
}

var (
	mapleHeadersBasePointer   atomic.Pointer[mapleHeadersBase]
	mapleHeadersPolicyPointer atomic.Pointer[mapleHeadersPolicy]

	mapleInlineScriptPattern = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	mapleScriptSrcAttribute  = regexp.MustCompile(`(?i)\bsrc\s*=`)
	mapleCSPOriginPattern    = regexp.MustCompile(`(?i)^(?:https|wss)://(?:\*\.)?[a-z0-9-]+(?:\.[a-z0-9-]+)*(?::\d{1,5})?(?:/[a-z0-9._~/-]*)?$`)
	mapleCSPReportURIPattern = regexp.MustCompile(`^(?:https://[A-Za-z0-9.-]+(?::\d{1,5})?)?/[A-Za-z0-9._~/-]*$`)
)

// newMapleHeadersBase hashes every inline script of the final shell (after
// the analytics injection), so the hashes always match what is served.
func newMapleHeadersBase(indexPage []byte) *mapleHeadersBase {
	base := &mapleHeadersBase{}
	for _, match := range mapleInlineScriptPattern.FindAllSubmatch(indexPage, -1) {
		if mapleScriptSrcAttribute.Match(match[1]) {
			continue
		}
		sum := sha256.Sum256(match[2])
		hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if !slices.Contains(base.inlineScriptHashes, hash) {
			base.inlineScriptHashes = append(base.inlineScriptHashes, hash)
		}
	}
	if os.Getenv("UMAMI_WEBSITE_ID") != "" {
		scriptURL := os.Getenv("UMAMI_SCRIPT_URL")
		if scriptURL == "" {
			scriptURL = "https://analytics.umami.is/script.js"
		}
		if parsed, err := url.Parse(scriptURL); err == nil && parsed.Scheme != "" && parsed.Host != "" {
			origin := parsed.Scheme + "://" + parsed.Host
			base.scriptOrigins = append(base.scriptOrigins, origin)
			base.connectOrigins = append(base.connectOrigins, origin)
		}
	}
	if os.Getenv("GOOGLE_ANALYTICS_ID") != "" {
		base.scriptOrigins = append(base.scriptOrigins, "https://www.googletagmanager.com")
		base.connectOrigins = append(base.connectOrigins, "https://*.google-analytics.com", "https://*.analytics.google.com", "https://*.googletagmanager.com")
	}
	return base
}

// compileMapleHeadersPolicy builds the header values. Invalid values fall
// back to the defaults and are reported in problems.
func compileMapleHeadersPolicy(setting system_setting.MapleHeadersSetting, base *mapleHeadersBase) (*mapleHeadersPolicy, []string) {
	if base == nil {
		base = &mapleHeadersBase{}
	}
	policy := &mapleHeadersPolicy{enabled: setting.Enabled, documentFraming: "SAMEORIGIN"}
	var problems []string
	switch strings.ToUpper(strings.TrimSpace(setting.FrameOptions)) {
	case "SAMEORIGIN":
	case "DENY":
		policy.documentFraming = "DENY"
	default:
		problems = append(problems, fmt.Sprintf("maple_headers.frame_options %q is not DENY or SAMEORIGIN", setting.FrameOptions))
	}
	if setting.HSTSMaxAge > 0 {
		policy.strictTransport = "max-age=" + strconv.Itoa(min(setting.HSTSMaxAge, 63072000))
		if setting.HSTSIncludeSubdomains {
			policy.strictTransport += "; includeSubDomains"
		}
	}

	switch strings.ToLower(strings.TrimSpace(setting.CSPMode)) {
	case system_setting.MapleCSPModeOff:
		return policy, problems
	case system_setting.MapleCSPModeEnforce:
		policy.documentCSPName = "Content-Security-Policy"
	case system_setting.MapleCSPModeReportOnly:
		policy.documentCSPName = "Content-Security-Policy-Report-Only"
	default:
		problems = append(problems, fmt.Sprintf("maple_headers.csp_mode %q is not off, report_only or enforce", setting.CSPMode))
		policy.documentCSPName = "Content-Security-Policy-Report-Only"
	}
	var extra []string
	for _, origin := range setting.CSPExtraOrigins {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		if !mapleCSPOriginPattern.MatchString(origin) {
			problems = append(problems, fmt.Sprintf("maple_headers.csp_extra_origins entry %q is not an https:// or wss:// origin", origin))
			continue
		}
		extra = append(extra, origin)
	}
	frameAncestors := "'self'"
	if policy.documentFraming == "DENY" {
		frameAncestors = "'none'"
	}
	// Report scripts/connections until their runtime origins are verified, while
	// enforcing the independent directives that do not restrict those flows.
	policy.documentBaseline = "object-src 'none'; base-uri 'self'; frame-ancestors " + frameAncestors
	directives := [][]string{
		{"default-src", "'self'"},
		slices.Concat([]string{"script-src", "'self'", "'wasm-unsafe-eval'"}, base.inlineScriptHashes,
			[]string{"https://challenges.cloudflare.com", "https://telegram.org"}, base.scriptOrigins, extra),
		slices.Concat([]string{"style-src", "'self'", "'unsafe-inline'"}, extra),
		{"img-src", "'self'", "data:", "blob:", "https:"},
		slices.Concat([]string{"font-src", "'self'", "data:"}, extra),
		{"media-src", "'self'", "data:", "blob:", "https:"},
		slices.Concat([]string{"connect-src", "'self'", "https://challenges.cloudflare.com", "https://api.github.com"}, base.connectOrigins, extra),
		{"frame-src", "'self'", "https:"},
		slices.Concat([]string{"worker-src", "'self'", "blob:"}, extra),
		{"manifest-src", "'self'"},
		{"object-src", "'none'"},
		{"base-uri", "'self'"},
		{"frame-ancestors", frameAncestors},
	}
	if reportURI := strings.TrimSpace(setting.CSPReportURI); reportURI != "" {
		if mapleCSPReportURIPattern.MatchString(reportURI) {
			directives = append(directives, []string{"report-uri", reportURI})
		} else {
			problems = append(problems, fmt.Sprintf("maple_headers.csp_report_uri %q is not an https URL or a path", reportURI))
		}
	}
	parts := make([]string, 0, len(directives))
	for _, directive := range directives {
		parts = append(parts, strings.Join(slices.Compact(directive), " "))
	}
	policy.documentCSP = strings.Join(parts, "; ")
	return policy, problems
}

// mapleIsAPIPath reports whether a path belongs to an API prefix of the
// gateway, as opposed to an SPA page or a static file.
func mapleIsAPIPath(requestPath string) bool {
	if requestPath == "/api" {
		return true
	}
	for _, prefix := range []string{"/api/", "/v1", "/pg/", "/mj/", "/dashboard/billing/"} {
		if strings.HasPrefix(requestPath, prefix) {
			return true
		}
	}
	return false
}

// MapleIsUnknownNonPagePath reports whether an unmatched path must get a 404
// instead of the SPA shell: API prefixes and missing build files.
func MapleIsUnknownNonPagePath(requestPath string) bool {
	return mapleIsAPIPath(requestPath) || strings.HasPrefix(requestPath, "/static/")
}

// MapleSecurityHeaders sets security response headers before the handlers
// run, so a handler that sets one of them deliberately (for example a media
// proxy's own Content-Security-Policy) still wins. Registered routes and API
// prefixes get the API policy; pages and static files get the HTML shell
// policy. WebSocket upgrades write their own response and are unaffected.
func MapleSecurityHeaders(indexPage []byte) gin.HandlerFunc {
	mapleHeadersBasePointer.Store(newMapleHeadersBase(indexPage))
	mapleStartSecurityReloader()
	mapleReloadSecurityPolicies(true)
	return mapleSecurityHeadersHandler
}

func mapleSecurityHeadersHandler(c *gin.Context) {
	// Run before tenant/authentication/rate-limit middleware can reject the
	// request. Credential and account errors are just as sensitive as success.
	if path := c.Request.URL.Path; path == "/api" || strings.HasPrefix(path, "/api/") {
		c.Header("Cache-Control", "no-store")
		c.Header("Pragma", "no-cache")
		c.Header("Expires", "0")
	}
	policy := mapleHeadersPolicyPointer.Load()
	if policy == nil || !policy.enabled {
		return
	}
	header := c.Writer.Header()
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	header.Set("Permissions-Policy", maplePermissionsPolicy)
	if policy.strictTransport != "" {
		header.Set("Strict-Transport-Security", policy.strictTransport)
	}
	if c.FullPath() == "" && !mapleIsAPIPath(c.Request.URL.Path) {
		header.Set("X-Frame-Options", policy.documentFraming)
		if policy.documentCSPName != "" {
			header.Set(policy.documentCSPName, policy.documentCSP)
			if policy.documentCSPName == "Content-Security-Policy-Report-Only" {
				header.Set("Content-Security-Policy", policy.documentBaseline)
			}
		}
		return
	}
	header.Set("X-Frame-Options", "DENY")
	header.Set("Content-Security-Policy", mapleAPIContentSecurityPolicy)
}
