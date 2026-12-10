package controller

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

//go:embed agent_setup_prompt.md
var agentSetupPrompt string

// GetAgentSetupPrompt exposes public setup instructions without account data.
func GetAgentSetupPrompt(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("Vary", "Host")
	c.Header("X-Content-Type-Options", "nosniff")
	name, console, inference := common.SystemName, system_setting.ServerAddress, system_setting.GetAPIAddress()
	if tenant, ok := service.SubsiteTenantFromContext(c.Request.Context()); ok {
		name, console, inference = tenant.SiteName, "https://"+tenant.Domain, "https://"+tenant.Domain
	}
	console, inference = agentSetupOrigin(console), agentSetupOrigin(inference)
	if console == "" || inference == "" {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	name = strings.Join(strings.Fields(name), " ")
	name = strings.NewReplacer("`", "", "*", "", "[", "", "]", "", "<", "", ">", "", "#", "", "\"", "", "\\", "").Replace(name)
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	if name == "" {
		name = strings.TrimPrefix(console, "https://")
	}
	destination := sha256.Sum256([]byte(console + "\x00" + inference))
	providerID := fmt.Sprintf("site_%x", destination[:8])
	credentialEnv := strings.ToUpper(providerID) + "_API_KEY"
	body := strings.NewReplacer("{{SITE_NAME}}", name, "{{CONSOLE}}", console, "{{API}}", inference, "{{PROVIDER_ID}}", providerID, "{{PROVIDER_ENV}}", credentialEnv).Replace(agentSetupPrompt)
	c.Header("Content-Type", "text/markdown; charset=utf-8")
	c.Header("Content-Length", strconv.Itoa(len(body)))
	if c.Request.Method == http.MethodHead {
		c.Status(http.StatusOK)
		return
	}
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(body))
}

func agentSetupOrigin(raw string) string {
	if system_setting.ValidateAPIAddress(raw) != nil {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	if _, err = service.NormalizeSubsiteDomain(u.Hostname()); err != nil {
		return ""
	}
	return "https://" + u.Host
}
