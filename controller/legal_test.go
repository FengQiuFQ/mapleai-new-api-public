package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func legalTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	settings := system_setting.GetLegalSettings()
	before, name, address := *settings, common.SystemName, system_setting.ServerAddress
	t.Cleanup(func() { *settings, common.SystemName, system_setting.ServerAddress = before, name, address })
	*settings = system_setting.LegalSettings{DefaultDocumentsEnabled: true}
	common.SystemName, system_setting.ServerAddress = "Example Service", "https://service.example"
	router := gin.New()
	router.GET("/api/legal/:document", GetLegalDocument)
	router.GET("/api/user-agreement", GetUserAgreement)
	router.GET("/api/privacy-policy", GetPrivacyPolicy)
	return router
}

func TestLegalDocumentUsesTrustedBrandAndRequestedLanguage(t *testing.T) {
	router := legalTestRouter(t)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/legal/terms?lang=en", nil)
	request.Host = "injected.example"
	router.ServeHTTP(response, request)
	var payload struct {
		Success bool                         `json:"success"`
		Data    system_setting.LegalDocument `json:"data"`
	}
	if err := common.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusOK || !payload.Success || payload.Data.Locale != "en" {
		t.Fatal("public legal response is invalid")
	}
	if !strings.Contains(payload.Data.Content, "Example Service") || !strings.Contains(payload.Data.Content, "service.example") || strings.Contains(payload.Data.Content, "injected.example") || strings.Contains(payload.Data.Content, "{{site_") {
		t.Fatal("legal documents must use configured public branding")
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Content-Language") != "en" {
		t.Fatal("document response must not persist a stale localized policy")
	}
}

func TestLegalDocumentUnknownOrDisabledIsNotFound(t *testing.T) {
	router := legalTestRouter(t)
	system_setting.GetLegalSettings().DefaultDocumentsEnabled = false
	for _, path := range []string{"/api/legal/unknown", "/api/legal/terms"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("disabled or unknown document should return an uncached 404: %s", path)
		}
	}
}

func TestLegalLegacyEndpointKeepsEnvelopeAndCustomOverride(t *testing.T) {
	router := legalTestRouter(t)
	system_setting.GetLegalSettings().UserAgreement = "Custom terms for {{site_name}}"
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/user-agreement", nil))
	var payload publicContentResponse
	if err := common.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || !payload.Success || payload.Data != "Custom terms for Example Service" || response.Header().Get("ETag") == "" {
		t.Fatal("legacy response shape, custom content and validators must remain available")
	}
}

func TestLegalDocumentUsesTenantBrandWithoutMainDomain(t *testing.T) {
	legalTestRouter(t)
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Params = gin.Params{{Key: "document", Value: "terms"}}
	c.Request = httptest.NewRequest(http.MethodGet, "/api/legal/terms?lang=en", nil)
	c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: 7, SiteName: "Tenant Service", Domain: "tenant.example"}))
	GetLegalDocument(c)
	if !strings.Contains(response.Body.String(), "Tenant Service") || !strings.Contains(response.Body.String(), "tenant.example") || strings.Contains(response.Body.String(), "service.example") {
		t.Fatal("tenant document must use its own public brand and domain")
	}
}
