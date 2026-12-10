package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAgentSetupPrompt(t *testing.T) {
	previousName, previousServer, previousAPI := common.SystemName, system_setting.ServerAddress, system_setting.ApiAddress
	t.Cleanup(func() {
		common.SystemName, system_setting.ServerAddress, system_setting.ApiAddress = previousName, previousServer, previousAPI
	})
	common.SystemName, system_setting.ServerAddress, system_setting.ApiAddress = "MapleAI", "https://console.example", "https://api.example"
	request := func(method string, tenant *service.SubsiteTenant) *httptest.ResponseRecorder {
		t.Helper()
		router := gin.New()
		router.Use(func(c *gin.Context) {
			if tenant != nil {
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
			}
		})
		router.Match([]string{http.MethodGet, http.MethodHead}, "/agent-setup/prompt.md", GetAgentSetupPrompt)
		req := httptest.NewRequest(method, "https://untrusted.example/agent-setup/prompt.md", nil)
		req.Header.Set("X-Forwarded-Host", "spoofed.example")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	t.Run("public document uses configured console and inference addresses", func(t *testing.T) {
		response := request(http.MethodGet, nil)
		require.Equal(t, http.StatusOK, response.Code)
		require.Equal(t, "text/markdown; charset=utf-8", response.Header().Get("Content-Type"))
		require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
		require.Contains(t, response.Header().Get("Vary"), "Host")
		for _, fragment := range []string{"MapleAI", "https://console.example/profile", "https://api.example/v1", "nap_", "sk-", "/api/user/self/groups", "/api/service-status", "/api/token/prepare-create", "X-Security-Proof", "~/.claude/settings.json", "~/.codex/config.toml", "opencode.json", "GEMINI_API_KEY"} {
			require.Contains(t, response.Body.String(), fragment)
		}
		for _, fragment := range []string{"untrusted.example", "spoofed.example", "uak_", "/api/v1/groups/available", "{{"} {
			require.NotContains(t, response.Body.String(), fragment)
		}
	})
	t.Run("HEAD exposes the same length without returning a body", func(t *testing.T) {
		get, head := request(http.MethodGet, nil), request(http.MethodHead, nil)
		require.Equal(t, http.StatusOK, head.Code)
		require.Empty(t, head.Body.String())
		require.Equal(t, strconv.Itoa(get.Body.Len()), head.Header().Get("Content-Length"))
	})
	t.Run("tenant document contains only its own branding and addresses", func(t *testing.T) {
		response := request(http.MethodGet, &service.SubsiteTenant{ID: 4, Domain: "branch.example", SiteName: "Branch AI"})
		require.Equal(t, http.StatusOK, response.Code)
		require.Contains(t, response.Body.String(), "Branch AI")
		require.Contains(t, response.Body.String(), "https://branch.example/v1")
		require.NotContains(t, response.Body.String(), "console.example")
		require.NotContains(t, response.Body.String(), "api.example")
		require.NotContains(t, response.Body.String(), "MapleAI")
	})
	t.Run("site name cannot inject Markdown or new instruction lines", func(t *testing.T) {
		response := request(http.MethodGet, &service.SubsiteTenant{ID: 4, Domain: "branch.example", SiteName: "Branch\n\r# heading [`link`](https://outside.example)"})
		require.Equal(t, http.StatusOK, response.Code)
		require.NotContains(t, response.Body.String(), "\n# heading")
		require.NotContains(t, response.Body.String(), "[`link`]")
	})
	t.Run("misconfigured addresses return an error without guessing a host", func(t *testing.T) {
		for _, address := range []string{"http://public.example", "https://user:secret@api.example", "https://api.example/a?token=private", ""} {
			system_setting.ApiAddress = address
			system_setting.ServerAddress = address
			response := request(http.MethodGet, nil)
			require.Equal(t, http.StatusServiceUnavailable, response.Code, address)
			require.NotContains(t, response.Body.String(), "secret")
			require.NotContains(t, response.Body.String(), "private")
			require.False(t, strings.Contains(response.Body.String(), "untrusted.example"))
		}
	})
}
