package router

import (
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/humancheck"

	"github.com/gin-gonic/gin"
)

// setMapleCapRoutes registers the Cap widget API under /api/cap/:scope/. The
// widget appends "challenge" and "redeem" to the endpoint prefix it is given.
func setMapleCapRoutes(apiRouter *gin.RouterGroup) {
	verifier := humancheck.DefaultCap()
	capRoute := apiRouter.Group("/cap/:scope")
	capRoute.Use(middleware.DisableCache(), middleware.CapEndpointPolicy())
	capRoute.POST("/challenge", middleware.CapRateLimit("challenge"), verifier.HandleChallenge)
	capRoute.POST("/redeem", middleware.CapRateLimit("redeem"), verifier.HandleRedeem)
}
