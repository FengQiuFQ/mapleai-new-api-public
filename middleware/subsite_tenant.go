package middleware

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// SubsiteTenant accepts a tenant host only after an ingress secret matches.
// Ordinary Host/Forwarded headers never select a tenant. In a main-site-only
// deployment the headers have no effect, including when no secret is set.
func SubsiteTenant() gin.HandlerFunc {
	enabled, _ := strconv.ParseBool(os.Getenv("SUBSITE_ENABLED"))
	secret := os.Getenv("SUBSITE_EDGE_SECRET")
	previous := os.Getenv("SUBSITE_EDGE_SECRET_PREVIOUS")
	return func(c *gin.Context) {
		c.Writer.Header().Add("Vary", "Host")
		c.Set("subsite_id", 0)
		if !enabled || secret == "" {
			c.Next()
			return
		}
		secretValues := c.Request.Header.Values("X-Subsite-Edge-Secret")
		hasSecret := false
		for _, value := range secretValues {
			hasSecret = hasSecret || value != ""
		}
		if !hasSecret {
			c.Next()
			return
		}
		provided := secretValues[0]
		valid := subtle.ConstantTimeCompare([]byte(provided), []byte(secret)) == 1
		if previous != "" {
			valid = valid || subtle.ConstantTimeCompare([]byte(provided), []byte(previous)) == 1
		}
		if !valid || len(c.Request.Header.Values("X-Subsite-Edge-Secret")) != 1 || len(c.Request.Header.Values("X-Subsite-Host")) != 1 {
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "SUBSITE_UNAVAILABLE", "message": "Service Unavailable"})
			return
		}
		host := strings.TrimSpace(c.GetHeader("X-Subsite-Host"))
		tenant, err := service.ResolveSubsiteByDomain(c.Request.Context(), host)
		if err != nil {
			c.Header("Cache-Control", "no-store")
			if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, service.ErrSubsiteDomainInvalid) {
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"success": false, "code": "SUBSITE_NOT_FOUND", "message": "Not Found"})
			} else {
				c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "SUBSITE_UNAVAILABLE", "message": "Service Unavailable"})
			}
			return
		}
		c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
		c.Set("subsite_id", tenant.ID)
		// Downstream code can inspect the canonical public host, but never the
		// shared ingress secret or the unverified forwarding value.
		c.Request.Header.Del("X-Subsite-Edge-Secret")
		c.Request.Header.Del("X-Subsite-Host")
		c.Next()
	}
}
