package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// registerAppHumanCheckRoute serves a separate anonymous bundle, not the SPA
// shell that bootstraps an account session before loading its page routes.
func registerAppHumanCheckRoute(router *gin.Engine, assets WebAssets) {
	page, err := assets.BuildFS.ReadFile("web/dist/human-check.html")
	router.GET("/app/human-check", middleware.AppHumanCheckHeaders, func(c *gin.Context) {
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", page)
	})
}
