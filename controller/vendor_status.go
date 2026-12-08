package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetOfficialVendorStatus(c *gin.Context) {
	common.ApiSuccess(c, service.GetOfficialVendorStatus(c.Request.Context()))
}
