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
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mapleTestThemeScript = "\n      ;(function () { document.documentElement.classList.add('dark') })()\n    "

var mapleTestIndexPage = []byte("<!doctype html><html><head><title>t</title><script>" + mapleTestThemeScript +
	"</script><script defer src=\"/static/js/index.js\"></script></head><body><div id=\"root\"></div></body></html>")

func useMapleHeadersPolicy(t *testing.T, setting system_setting.MapleHeadersSetting) []string {
	t.Helper()
	t.Setenv("UMAMI_WEBSITE_ID", "")
	t.Setenv("GOOGLE_ANALYTICS_ID", "")
	policy, problems := compileMapleHeadersPolicy(setting, newMapleHeadersBase(mapleTestIndexPage))
	previous := mapleHeadersPolicyPointer.Load()
	mapleHeadersPolicyPointer.Store(policy)
	t.Cleanup(func() { mapleHeadersPolicyPointer.Store(previous) })
	return problems
}

func newMapleHeadersRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(mapleSecurityHeadersHandler)
	router.GET("/api/status", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	router.GET("/v1/videos/:id/content", func(c *gin.Context) {
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
		c.String(http.StatusOK, "media")
	})
	router.NoRoute(func(c *gin.Context) { c.Data(http.StatusOK, "text/html; charset=utf-8", mapleTestIndexPage) })
	return router
}

func TestAppHumanCheckHeadersRestrictTheIsolatedDocument(t *testing.T) {
	require.Empty(t, useMapleHeadersPolicy(t, system_setting.DefaultMapleHeadersSetting))
	router := newMapleHeadersRouter()
	router.GET("/app/human-check", AppHumanCheckHeaders, func(c *gin.Context) { c.String(http.StatusOK, "verification") })
	headers := serveMapleHeaders(router, "/app/human-check?scope=login&nonce=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Equal(t, "no-referrer", headers.Get("Referrer-Policy"))
	assert.Equal(t, "DENY", headers.Get("X-Frame-Options"))
	policy := headers.Get("Content-Security-Policy")
	assert.Contains(t, policy, "script-src 'self' 'wasm-unsafe-eval' https://challenges.cloudflare.com;")
	assert.Contains(t, policy, "connect-src 'self' https://challenges.cloudflare.com;")
	assert.Contains(t, policy, "frame-src https://challenges.cloudflare.com;")
	assert.Contains(t, policy, "worker-src 'self' blob:;")
	assert.Contains(t, policy, "form-action 'none'; frame-ancestors 'none'")
	assert.NotContains(t, policy, "https:;")
	assert.NotContains(t, policy, "'unsafe-eval'")
	assert.NotContains(t, policy, "telegram")
}

func serveMapleHeaders(router http.Handler, target string) http.Header {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	return recorder.Header()
}

func TestMapleSecurityHeadersDefaults(t *testing.T) {
	problems := useMapleHeadersPolicy(t, system_setting.DefaultMapleHeadersSetting)
	require.Empty(t, problems)
	router := newMapleHeadersRouter()
	sum := sha256.Sum256([]byte(mapleTestThemeScript))
	themeHash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

	wantDocumentCSP := "default-src 'self'; " +
		"script-src 'self' 'wasm-unsafe-eval' " + themeHash + " https://challenges.cloudflare.com https://telegram.org; " +
		"style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:; " +
		"media-src 'self' data: blob: https:; connect-src 'self' https://challenges.cloudflare.com https://api.github.com; " +
		"frame-src 'self' https:; worker-src 'self' blob:; manifest-src 'self'; object-src 'none'; base-uri 'self'; " +
		"frame-ancestors 'self'"

	for _, target := range []string{"/", "/dashboard", "/static/js/index.js"} {
		t.Run("document "+target, func(t *testing.T) {
			header := serveMapleHeaders(router, target)
			assert.Equal(t, wantDocumentCSP, header.Get("Content-Security-Policy-Report-Only"))
			assert.Equal(t, "object-src 'none'; base-uri 'self'; frame-ancestors 'self'", header.Get("Content-Security-Policy"), "script and connection restrictions stay report-only")
			assert.Equal(t, "SAMEORIGIN", header.Get("X-Frame-Options"))
			assert.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
			assert.Equal(t, "strict-origin-when-cross-origin", header.Get("Referrer-Policy"))
			assert.Equal(t, maplePermissionsPolicy, header.Get("Permissions-Policy"))
			assert.Empty(t, header.Get("Strict-Transport-Security"))
		})
	}
	for _, target := range []string{"/api/status", "/v1/unknown", "/api/unknown", "/pg/chat"} {
		t.Run("api "+target, func(t *testing.T) {
			header := serveMapleHeaders(router, target)
			assert.Equal(t, "default-src 'none'; frame-ancestors 'none'", header.Get("Content-Security-Policy"))
			assert.Empty(t, header.Get("Content-Security-Policy-Report-Only"))
			assert.Equal(t, "DENY", header.Get("X-Frame-Options"))
			assert.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))
		})
	}
	t.Run("a handler's own policy wins", func(t *testing.T) {
		header := serveMapleHeaders(router, "/v1/videos/v1/content")
		assert.Equal(t, []string{"sandbox; default-src 'none'"}, header.Values("Content-Security-Policy"))
	})
}

func TestMapleAPIResponsesAreNotStoredBeforeAuthenticationOrFailures(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		setting := system_setting.DefaultMapleHeadersSetting
		setting.Enabled = enabled
		require.Empty(t, useMapleHeadersPolicy(t, setting))
		gin.SetMode(gin.TestMode)
		router := gin.New()
		router.Use(mapleSecurityHeadersHandler)
		router.POST("/api/user/login", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
		router.POST("/api/user/register", func(c *gin.Context) { c.AbortWithStatus(http.StatusBadRequest) })
		router.POST("/api/oauth/state", func(c *gin.Context) { c.AbortWithStatus(http.StatusTooManyRequests) }, DisableCache())
		router.POST("/api/payment/view", func(c *gin.Context) { c.AbortWithStatus(http.StatusInternalServerError) })
		for _, path := range []string{"/api/user/self", "/api/token/1/key", "/api/option", "/api/user/self/epay/orders/order"} {
			router.GET(path, UserAuth(), DisableCache())
		}
		router.GET("/v1/models", TokenAuth())
		router.GET("/v1beta/models", TokenAuth())
		router.NoRoute(Cache(), func(c *gin.Context) { c.AbortWithStatus(http.StatusNotFound) })
		for _, tc := range []struct {
			method string
			path   string
			status int
		}{
			{http.MethodPost, "/api/user/login", http.StatusOK},
			{http.MethodPost, "/api/user/register", http.StatusBadRequest},
			{http.MethodPost, "/api/oauth/state", http.StatusTooManyRequests},
			{http.MethodPost, "/api/payment/view", http.StatusInternalServerError},
			{http.MethodGet, "/api/user/self", http.StatusUnauthorized},
			{http.MethodGet, "/api/token/1/key", http.StatusUnauthorized},
			{http.MethodGet, "/api/option", http.StatusUnauthorized},
			{http.MethodGet, "/api/user/self/epay/orders/order", http.StatusUnauthorized},
			{http.MethodGet, "/api/unknown", http.StatusNotFound},
			{http.MethodGet, "/v1/models", http.StatusUnauthorized},
			{http.MethodGet, "/v1beta/models", http.StatusUnauthorized},
			{http.MethodGet, "/v1/unknown", http.StatusNotFound},
		} {
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, httptest.NewRequest(tc.method, tc.path, nil))
			response := recorder.Result()
			assert.Equal(t, tc.status, response.StatusCode, tc.path)
			assert.Contains(t, response.Header.Get("Cache-Control"), "no-store", tc.path)
			assert.Equal(t, "no-cache", response.Header.Get("Pragma"), tc.path)
			assert.Equal(t, "0", response.Header.Get("Expires"), tc.path)
			require.NoError(t, response.Body.Close())
		}
		assert.Equal(t, "max-age=604800", serveMapleHeaders(router, "/static/js/app.js").Get("Cache-Control"))
	}
}

func TestMapleSecurityHeadersOptions(t *testing.T) {
	setting := system_setting.DefaultMapleHeadersSetting
	setting.CSPMode = "enforce"
	setting.FrameOptions = "deny"
	setting.HSTSMaxAge = 31536000
	setting.HSTSIncludeSubdomains = true
	setting.CSPReportURI = "/api/csp-report"
	setting.CSPExtraOrigins = []string{"https://cap.example.com", "wss://*.relay-a.test:8443", "https://evil.test; script-src *", "javascript:alert(1)"}
	problems := useMapleHeadersPolicy(t, setting)
	assert.Len(t, problems, 2, "the two invalid origins are reported and dropped")
	header := serveMapleHeaders(newMapleHeadersRouter(), "/dashboard")

	csp := header.Get("Content-Security-Policy")
	assert.Empty(t, header.Get("Content-Security-Policy-Report-Only"))
	assert.Contains(t, csp, "https://telegram.org https://cap.example.com wss://*.relay-a.test:8443;")
	assert.Contains(t, csp, "connect-src 'self' https://challenges.cloudflare.com https://api.github.com https://cap.example.com wss://*.relay-a.test:8443;")
	assert.Contains(t, csp, "frame-ancestors 'none'; report-uri /api/csp-report")
	assert.NotContains(t, csp, "evil.test")
	assert.NotContains(t, csp, "javascript:")
	assert.Equal(t, "DENY", header.Get("X-Frame-Options"))
	assert.Equal(t, "max-age=31536000; includeSubDomains", header.Get("Strict-Transport-Security"))

	broken := system_setting.DefaultMapleHeadersSetting
	broken.CSPMode = "strict"
	broken.FrameOptions = "ALLOW-FROM https://x.test"
	broken.CSPReportURI = "javascript:alert(1)"
	problems = useMapleHeadersPolicy(t, broken)
	assert.Len(t, problems, 3)
	header = serveMapleHeaders(newMapleHeadersRouter(), "/dashboard")
	assert.NotEmpty(t, header.Get("Content-Security-Policy-Report-Only"), "an unknown mode keeps report-only")
	assert.Equal(t, "SAMEORIGIN", header.Get("X-Frame-Options"))
	assert.NotContains(t, header.Get("Content-Security-Policy-Report-Only"), "report-uri")

	broken.FrameOptions = "deny"
	useMapleHeadersPolicy(t, broken)
	header = serveMapleHeaders(newMapleHeadersRouter(), "/dashboard")
	assert.Equal(t, "object-src 'none'; base-uri 'self'; frame-ancestors 'none'", header.Get("Content-Security-Policy"))

	off := system_setting.DefaultMapleHeadersSetting
	off.CSPMode = "off"
	useMapleHeadersPolicy(t, off)
	header = serveMapleHeaders(newMapleHeadersRouter(), "/dashboard")
	assert.Empty(t, header.Get("Content-Security-Policy-Report-Only"))
	assert.Empty(t, header.Get("Content-Security-Policy"))
	assert.Equal(t, "nosniff", header.Get("X-Content-Type-Options"))

	disabled := system_setting.DefaultMapleHeadersSetting
	disabled.Enabled = false
	useMapleHeadersPolicy(t, disabled)
	header = serveMapleHeaders(newMapleHeadersRouter(), "/api/status")
	assert.Empty(t, header.Get("X-Content-Type-Options"))
}

func TestMapleHeadersBaseHashesInjectedAnalytics(t *testing.T) {
	t.Setenv("UMAMI_WEBSITE_ID", "site")
	t.Setenv("UMAMI_SCRIPT_URL", "https://stats.example.com/script.js")
	t.Setenv("GOOGLE_ANALYTICS_ID", "G-TEST")
	page := []byte(`<script>a()</script><script async src="https://www.googletagmanager.com/gtag/js?id=G-TEST"></script><script>window.dataLayer = window.dataLayer || [];</script><script>a()</script>`)
	base := newMapleHeadersBase(page)
	assert.Len(t, base.inlineScriptHashes, 2, "one hash per distinct inline script; external scripts are not hashed")
	assert.Equal(t, []string{"https://stats.example.com", "https://www.googletagmanager.com"}, base.scriptOrigins)
	assert.Contains(t, base.connectOrigins, "https://stats.example.com")
	assert.Contains(t, base.connectOrigins, "https://*.google-analytics.com")
}

func TestMapleIsUnknownNonPagePath(t *testing.T) {
	for path, want := range map[string]bool{
		"/api":                      true,
		"/api/unknown":              true,
		"/v1/unknown":               true,
		"/v1beta/unknown":           true,
		"/pg/unknown":               true,
		"/mj/unknown":               true,
		"/dashboard/billing/x":      true,
		"/static/js/missing.js":     true,
		"/":                         false,
		"/dashboard":                false,
		"/dashboard/overview":       false,
		"/pricing/gpt-4o":           false,
		"/apidocs":                  false,
		"/staticpage":               false,
		"/.well-known/security.txt": false,
	} {
		assert.Equal(t, want, MapleIsUnknownNonPagePath(path), path)
	}
}

func TestMapleHardenHTTPServer(t *testing.T) {
	t.Setenv("HTTP_READ_HEADER_TIMEOUT_SECONDS", "")
	t.Setenv("HTTP_IDLE_TIMEOUT_SECONDS", "")
	t.Setenv("HTTP_MAX_HEADER_KB", "")
	server := &http.Server{}
	common.MapleHardenHTTPServer(server)
	assert.Equal(t, 15*time.Second, server.ReadHeaderTimeout)
	assert.Equal(t, 120*time.Second, server.IdleTimeout)
	assert.Equal(t, 128<<10, server.MaxHeaderBytes)
	assert.Zero(t, server.ReadTimeout, "a read timeout would cut long uploads")
	assert.Zero(t, server.WriteTimeout, "a write timeout would cut SSE streams")

	t.Setenv("HTTP_READ_HEADER_TIMEOUT_SECONDS", "0")
	t.Setenv("HTTP_IDLE_TIMEOUT_SECONDS", "300")
	t.Setenv("HTTP_MAX_HEADER_KB", "64")
	server = &http.Server{}
	common.MapleHardenHTTPServer(server)
	assert.Zero(t, server.ReadHeaderTimeout)
	assert.Equal(t, 300*time.Second, server.IdleTimeout)
	assert.Equal(t, 64<<10, server.MaxHeaderBytes)

	t.Setenv("PPROF_HOST", "")
	assert.Equal(t, "127.0.0.1", common.MaplePprofHost())
}

func TestPanicRecoverHidesPanicValue(t *testing.T) {
	gin.SetMode(gin.TestMode)
	shield := system_setting.GetMapleShieldSetting()
	shieldWasEnabled := shield.Enabled
	t.Cleanup(func() { shield.Enabled = shieldWasEnabled })

	// Panic errors use the stable public envelope with success scanning on or off.
	for _, tc := range []struct {
		name          string
		shieldEnabled bool
		marker        string
	}{
		{name: "shield on", shieldEnabled: true, marker: `"code":"INTERNAL_ERROR"`},
		{name: "shield off", shieldEnabled: false, marker: `"code":"INTERNAL_ERROR"`},
	} {
		for name, recoverer := range map[string]gin.HandlerFunc{"server": PanicRecover(), "relay": RelayPanicRecover()} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				shield.Enabled = tc.shieldEnabled
				router := gin.New()
				router.Use(RequestId(), recoverer)
				router.GET("/boom", func(c *gin.Context) { panic("dial https://upstream.example/v1 with key sk-test-123") })
				recorder := httptest.NewRecorder()
				router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/boom", nil))

				assert.Equal(t, http.StatusInternalServerError, recorder.Code)
				assert.NotContains(t, recorder.Body.String(), "sk-test-123")
				assert.NotContains(t, recorder.Body.String(), "upstream.example")
				assert.Contains(t, recorder.Body.String(), "request id: "+recorder.Header().Get(common.RequestIdKey))
				assert.Contains(t, recorder.Body.String(), tc.marker)
			})
		}
	}
}
