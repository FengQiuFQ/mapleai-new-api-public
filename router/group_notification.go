package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerGroupNotificationRoutes(api *gin.RouterGroup) {
	routes := api.Group("/group-notifications")
	routes.Use(middleware.UserAuth(), middleware.DisableCache())
	routes.GET("", controller.GetGroupNotifications)
	routes.PUT("/preferences", middleware.CriticalRateLimit(), controller.UpdateGroupNotificationPreferences)
	routes.PUT("/subscriptions", middleware.CriticalRateLimit(), controller.SubscribeGroupNotification)
	routes.DELETE("/subscriptions", middleware.CriticalRateLimit(), controller.UnsubscribeGroupNotification)
}
