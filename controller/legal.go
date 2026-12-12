package controller

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func legalDocumentForRequest(c *gin.Context, id string) (system_setting.LegalDocument, bool) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	document, ok := system_setting.GetLegalSettings().Document(id, c.Query("lang"))
	if !ok {
		return document, false
	}
	name, domain := common.SystemName, ""
	if address, err := url.Parse(system_setting.ServerAddress); err == nil {
		domain = address.Hostname()
	}
	if tenant, exists := service.SubsiteTenantFromContext(c.Request.Context()); exists {
		name, domain = tenant.SiteName, tenant.Domain
	}
	// A configured public address, rather than the request Host, supplies branding.
	document.Content = strings.NewReplacer("{{site_name}}", name, "{{site_domain}}", domain).Replace(document.Content)
	return document, true
}

func GetLegalDocument(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	document, ok := legalDocumentForRequest(c, c.Param("document"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Document not available"})
		return
	}
	if document.Locale != "" {
		c.Header("Content-Language", document.Locale)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": document})
}
