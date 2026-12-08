package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerCryptoPaymentRoutes(api *gin.RouterGroup, bodyLimit gin.HandlerFunc) {
	api.POST("/crypto-payment/notify/:id", bodyLimit, middleware.DisableCache(), controller.NotifyCryptoPayment)
	user := api.Group("/user/crypto-payment", middleware.UserAuth(), middleware.DisableCache())
	user.GET("/options", controller.GetCryptoPaymentOptions)
	user.GET("/orders", controller.ListSelfCryptoPayments)
	user.GET("/orders/:id", controller.GetSelfCryptoPayment)
	user.POST("/orders", middleware.CriticalRateLimit(), bodyLimit, controller.CreateCryptoPayment)
	user.POST("/orders/:id/cancel", middleware.CriticalRateLimit(), bodyLimit, controller.CancelCryptoPayment)
	admin := api.Group("/admin/crypto-payment", middleware.RootAuth(), middleware.DisableCache())
	admin.GET("/config", controller.GetAdminCryptoPaymentConfig)
	admin.POST("/prepare", middleware.CriticalRateLimit(), bodyLimit, controller.PrepareAdminCryptoPaymentOperation)
	admin.PUT("/config", middleware.CriticalRateLimit(), bodyLimit, controller.UpdateAdminCryptoPaymentConfig)
	admin.GET("/orders", controller.ListAdminCryptoPayments)
	admin.POST("/orders/:id/retry", middleware.CriticalRateLimit(), bodyLimit, controller.RetryAdminCryptoPayment)
	admin.POST("/orders/:id/close-review", middleware.CriticalRateLimit(), bodyLimit, controller.CloseAdminCryptoPaymentReview)
}
