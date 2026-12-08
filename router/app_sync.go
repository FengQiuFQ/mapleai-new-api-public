package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

// RegisterAppSyncRoutes is wired into the existing /api group by the host.
func RegisterAppSyncRoutes(api *gin.RouterGroup) {
	sync := api.Group("/app/sync", middleware.UserAuth(), middleware.DisableCache())
	sync.GET("/state", controller.GetAppSyncState)
	sync.GET("/items", controller.ListAppSyncItems)
	sync.PUT("/items/:kind/:id", controller.PutAppSyncItem)
	sync.PUT("/key-check", controller.SetAppSyncKeyCheck)
	sync.DELETE("", controller.ClearAppSync)
}
