package controller

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func requireCryptoSharedUser(c *gin.Context) bool {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok || c.GetBool("use_access_token") || identity.UserID != c.GetInt("id") || identity.SubsiteID != 0 {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "A main-site dashboard session is required"})
		return false
	}
	return true
}

func cryptoSharedOrderID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid shared order ID")
		return 0, false
	}
	return id, true
}

func cryptoSharedResponse(c *gin.Context, order model.CryptoSharedOrder, err error) {
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"order": order, "server_time": time.Now().Unix()})
}

func createCryptoSharedOrder(c *gin.Context) {
	if !requireCryptoSharedUser(c) || !requirePaymentCompliance(c) {
		return
	}
	var request struct {
		Chain  string `json:"chain"`
		Token  string `json:"token"`
		Amount string `json:"amount"`
	}
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &request) != nil {
		common.ApiErrorT(c, "Invalid shared order parameters")
		return
	}
	order, err := service.CreateCryptoSharedOrder(c.GetInt("id"), request.Chain, request.Token, request.Amount)
	cryptoSharedResponse(c, order, err)
}

func cryptoSharedFilter(c *gin.Context) model.CryptoSharedOrderFilter {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	offset, _ := strconv.Atoi(c.DefaultQuery("offset", "0"))
	return model.CryptoSharedOrderFilter{Status: strings.TrimSpace(c.Query("status")), Chain: strings.TrimSpace(c.Query("chain")), Search: strings.TrimSpace(c.Query("search")), Limit: limit, Offset: offset}
}

func listSelfCryptoSharedOrders(c *gin.Context) {
	if !requireCryptoSharedUser(c) {
		return
	}
	filter := cryptoSharedFilter(c)
	filter.UserID = c.GetInt("id")
	rows, err := model.ListCryptoSharedOrders(filter)
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

func listActiveCryptoSharedOrders(c *gin.Context) {
	if !requireCryptoSharedUser(c) {
		return
	}
	rows, err := model.ListCryptoSharedOrders(model.CryptoSharedOrderFilter{UserID: c.GetInt("id"), Active: true, Limit: 5})
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

func getSelfCryptoSharedOrder(c *gin.Context) {
	if !requireCryptoSharedUser(c) {
		return
	}
	id, ok := cryptoSharedOrderID(c)
	if !ok {
		return
	}
	order, err := model.GetCryptoSharedOrder(id, c.GetInt("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Shared order was not found"})
		return
	}
	cryptoSharedResponse(c, order, nil)
}

func cancelSelfCryptoSharedOrder(c *gin.Context) {
	if !requireCryptoSharedUser(c) {
		return
	}
	id, ok := cryptoSharedOrderID(c)
	if !ok {
		return
	}
	order, err := model.CancelCryptoSharedOrder(id, c.GetInt("id"), 0, "")
	cryptoSharedResponse(c, order, err)
}

func listAdminCryptoSharedOrders(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	rows, err := model.ListCryptoSharedOrders(cryptoSharedFilter(c))
	if err != nil {
		cryptoChainError(c, err)
		return
	}
	common.ApiSuccess(c, rows)
}

func getAdminCryptoSharedOrder(c *gin.Context) {
	if !requireCryptoChainRoot(c) {
		return
	}
	id, ok := cryptoSharedOrderID(c)
	if !ok {
		return
	}
	order, err := model.GetCryptoSharedOrder(id, 0)
	cryptoSharedResponse(c, order, err)
}
