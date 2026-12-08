package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// RegisterAppContentRoutes is mounted on the common /api router so all public
// and authenticated endpoints retain its rate limits, audit and body cleanup.
func RegisterAppContentRoutes(api *gin.RouterGroup) {
	app := api.Group("/app", middleware.DisableCache())
	app.GET("/release", controller.GetAppRelease)
	app.GET("/release/manifest.json", controller.GetAppReleaseManifest)
	shares := app.Group("/share", middleware.UserAuth())
	shares.POST("", middleware.UserCriticalRateLimit("app-share"), controller.CreateAppShare)
	shares.GET("", controller.ListAppShares)
	shares.DELETE("/:id", middleware.UserCriticalRateLimit("app-share"), controller.RevokeAppShare)
	admin := api.Group("/admin/app-release", middleware.DisableCache(), middleware.RootAuth())
	admin.GET("", controller.GetAppReleaseConfiguration)
	admin.PUT("", middleware.UserCriticalRateLimit("app-release"), controller.UpdateAppReleaseConfiguration)
}

// RegisterAppContentWebRoutes must run before SetWebRouter's SPA fallback.
func RegisterAppContentWebRoutes(web *gin.Engine) {
	web.GET("/s/:id", middleware.RouteTag("web"), middleware.CriticalRateLimit(), controller.PublicAppShare)
}
