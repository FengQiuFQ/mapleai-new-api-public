package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func SetAppDeviceRoutes(apiRouter *gin.RouterGroup) {
	device := apiRouter.Group("/app/device", middleware.DisableCache(), middleware.AnonymousRequestBodyLimit())
	device.POST("/code", middleware.AppDeviceCodeRateLimit(), controller.AppDeviceCode)
	device.POST("/token", middleware.AppDevicePollRateLimit(), controller.AppDeviceToken)
	browser := device.Group("", middleware.UserAuth(), middleware.SessionCookieOriginGuard(), middleware.AppDeviceInspectRateLimit())
	browser.GET("/authorization", controller.InspectAppDevice)
	browser.POST("/approve", controller.ApproveAppDevice)
	browser.POST("/deny", controller.DenyAppDevice)
}
