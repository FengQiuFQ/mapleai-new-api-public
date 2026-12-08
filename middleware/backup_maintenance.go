package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// BackupRestoreMaintenance drains ordinary HTTP requests and keeps a persisted
// restore marker across process restarts. Asynchronous restores start with a
// distinct lifetime and drain the initiating HTTP request after it replies.
func BackupRestoreMaintenance() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, release, err := service.EnterBackupRequestContext(c.Request.Context())
		if err != nil {
			c.Header("Retry-After", "60")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Database maintenance is active"})
			return
		}
		defer release()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
