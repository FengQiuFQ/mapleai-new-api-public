package middleware

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteTenantTrustsOnlyVerifiedIngressAndActiveDomains(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Subsite{}, &model.SubsiteDomain{}))
	row := model.Subsite{OwnerUserID: 1, Status: model.SubsiteActive, SiteName: "Tenant", Revision: 1}
	require.NoError(t, model.DB.Create(&row).Error)
	now := time.Now()
	domain := model.SubsiteDomain{SubsiteID: row.ID, Domain: "tenant.example.com", Status: model.SubsiteActive, DNSVerifiedAt: &now, CNAMEVerifiedAt: &now, CertStatus: "valid"}
	require.NoError(t, model.DB.Create(&domain).Error)
	t.Setenv("SUBSITE_ENABLED", "true")
	t.Setenv("SUBSITE_EDGE_SECRET", "current-secret")
	t.Setenv("SUBSITE_EDGE_SECRET_PREVIOUS", "previous-secret")
	router := gin.New()
	router.Use(SubsiteTenant())
	router.GET("/", func(c *gin.Context) {
		assert.Empty(t, c.GetHeader("X-Subsite-Edge-Secret"))
		c.String(http.StatusOK, "%d", service.SubsiteTenantID(c.Request.Context()))
	})
	for _, test := range []struct {
		name, secret, host string
		want               int
		tenant             int
	}{
		{"raw host is main site", "", "", http.StatusOK, 0},
		{"host header alone is ignored", "", domain.Domain, http.StatusOK, 0},
		{"current ingress secret", "current-secret", domain.Domain, http.StatusOK, row.ID},
		{"previous ingress secret", "previous-secret", domain.Domain, http.StatusOK, row.ID},
		{"invalid ingress never falls back", "wrong-secret", domain.Domain, http.StatusServiceUnavailable, 0},
		{"unknown ingress host never falls back", "current-secret", "other.example.com", http.StatusNotFound, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "https://tenant.example.com/", nil)
			request.Header.Set("X-Forwarded-Host", domain.Domain)
			if test.secret != "" {
				request.Header.Set("X-Subsite-Edge-Secret", test.secret)
			}
			if test.host != "" {
				request.Header.Set("X-Subsite-Host", test.host)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			assert.Equal(t, test.want, response.Code)
			assert.Contains(t, response.Header().Values("Vary"), "Host")
			if test.want == http.StatusOK {
				assert.Equal(t, strconv.Itoa(test.tenant), response.Body.String())
			}
		})
	}
	for _, values := range [][]string{{"", "current-secret"}, {"current-secret", "current-secret"}} {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.Header["X-Subsite-Edge-Secret"] = values
		request.Header.Set("X-Subsite-Host", domain.Domain)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		assert.Equal(t, http.StatusServiceUnavailable, response.Code, "duplicate secrets never fall back to the main site")
		assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	}
	require.NoError(t, model.DB.Model(&row).Update("status", model.SubsiteSuspended).Error)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("X-Subsite-Edge-Secret", "current-secret")
	request.Header.Set("X-Subsite-Host", domain.Domain)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
}
