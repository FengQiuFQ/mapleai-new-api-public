package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerAppClientRoutes(api *gin.RouterGroup) {
	app := api.Group("/app", middleware.UserAuth(), middleware.DisableCache())
	app.POST("/token/ensure", middleware.CriticalRateLimit(), middleware.UserCriticalRateLimit("app-token"), controller.EnsureAppClientToken)
	controller.RegisterAppTokenProofRoutes(app)
	app.GET("/models", controller.GetAppClientModels)
	app.GET("/usage/summary", controller.GetAppClientUsageSummary)
}
