package controller

import (
	"io"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/payment_setting"
	"github.com/gin-gonic/gin"
)

func GetCryptoPaymentOptions(c *gin.Context) { common.ApiSuccess(c, service.GetCryptoPaymentOptions()) }

func ListSelfCryptoPayments(c *gin.Context) {
	if c.GetInt("id") <= 0 {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	orders, err := model.ListCryptoPaymentOrders(c.GetInt("id"), 100)
	if err != nil {
		common.ApiErrorT(c, "Failed to load crypto payment orders")
		return
	}
	common.ApiSuccess(c, orders)
}

func GetSelfCryptoPayment(c *gin.Context) {
	if c.GetInt("id") <= 0 {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	order, err := model.GetCryptoPaymentOrder(c.Param("id"), c.GetInt("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Crypto payment order was not found"})
		return
	}
	common.ApiSuccess(c, order)
}

func CreateCryptoPayment(c *gin.Context) {
	if c.GetInt("id") <= 0 {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	if !requirePaymentCompliance(c) {
		return
	}
	var request struct {
		Amount    string `json:"amount"`
		RequestID string `json:"request_id"`
	}
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 4096), &request) != nil {
		common.ApiErrorT(c, "Invalid crypto payment parameters")
		return
	}
	order, err := service.CreateCryptoPayment(c.Request.Context(), c.GetInt("id"), request.Amount, request.RequestID)
	if err != nil {
		common.ApiErrorT(c, err.Error())
		return
	}
	common.ApiSuccess(c, order)
}

func CancelCryptoPayment(c *gin.Context) {
	if c.GetInt("id") <= 0 {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	order, err := service.CancelCryptoPayment(c.Request.Context(), c.Param("id"), c.GetInt("id"))
	if err != nil {
		common.ApiErrorT(c, err.Error())
		return
	}
	common.ApiSuccess(c, order)
}

// Provider notifications remain live for previously created orders even when
// new checkout creation is disabled. No query string or return page is proof.
func NotifyCryptoPayment(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	if err != nil || service.ProcessCryptoPaymentNotification(c.Request.Context(), c.Param("id"), body) != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	c.String(http.StatusOK, "success")
}

func GetAdminCryptoPaymentConfig(c *gin.Context) {
	if !requireCryptoPaymentRoot(c) {
		return
	}
	cfg, err := payment_setting.GetCryptoPaymentConfig()
	configured := cfg.SecretCiphertext != ""
	cfg.SecretCiphertext = ""
	common.ApiSuccess(c, gin.H{"configuration": cfg, "secret_configured": configured, "valid": err == nil})
}

func UpdateAdminCryptoPaymentConfig(c *gin.Context) {
	body, ok := requireCryptoMerchantOperation(c, "configure", "")
	if !ok {
		return
	}
	var request struct {
		Configuration payment_setting.CryptoPaymentConfig `json:"configuration"`
		Secret        string                              `json:"secret"`
		ClearSecret   bool                                `json:"clear_secret"`
	}
	if common.Unmarshal(body, &request) != nil {
		common.ApiErrorT(c, "Invalid crypto payment configuration")
		return
	}
	if err := service.SaveCryptoPaymentConfig(request.Configuration, request.Secret, request.ClearSecret); err != nil {
		common.ApiErrorT(c, err.Error())
		return
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "crypto_payment.configure", Success: true, Content: "Crypto payment configuration updated"})
	GetAdminCryptoPaymentConfig(c)
}

func ListAdminCryptoPayments(c *gin.Context) {
	if !requireCryptoPaymentRoot(c) {
		return
	}
	userID := 0
	if raw := c.Query("user_id"); raw != "" {
		var err error
		userID, err = strconv.Atoi(raw)
		if err != nil || userID <= 0 {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	orders, err := model.ListCryptoPaymentOrders(userID, 100)
	if err != nil {
		common.ApiErrorT(c, "Failed to load crypto payment orders")
		return
	}
	common.ApiSuccess(c, orders)
}

func RetryAdminCryptoPayment(c *gin.Context) {
	if _, ok := requireCryptoMerchantOperation(c, "retry", c.Param("id")); !ok {
		return
	}
	if err := service.RetryCryptoPaymentCredit(c.Param("id")); err != nil {
		common.ApiErrorT(c, err.Error())
		return
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "crypto_payment.retry_credit", Success: true, Content: "Verified crypto payment credit retried", Other: model.AuditOther{Op: &model.AuditOperation{Action: "crypto_payment.retry_credit", Params: model.AuditFields{"order_id": c.Param("id")}}}})
	common.ApiSuccess(c, nil)
}

func CloseAdminCryptoPaymentReview(c *gin.Context) {
	body, ok := requireCryptoMerchantOperation(c, "close_review", c.Param("id"))
	if !ok {
		return
	}
	var request struct {
		ProviderChecked bool `json:"provider_checked"`
	}
	if common.Unmarshal(body, &request) != nil || !request.ProviderChecked {
		common.ApiErrorT(c, "Confirm provider reconciliation before closing this checkout")
		return
	}
	if err := model.CloseCryptoPaymentReview(c.Param("id")); err != nil {
		common.ApiErrorT(c, "Crypto payment order changed; refresh its status")
		return
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "crypto_payment.close_review", Success: true, Content: "Provider reconciliation closed a crypto checkout", Other: model.AuditOther{Op: &model.AuditOperation{Action: "crypto_payment.close_review", Params: model.AuditFields{"order_id": c.Param("id")}}}})
	common.ApiSuccess(c, nil)
}

func requireCryptoPaymentRoot(c *gin.Context) bool {
	if c.GetInt("id") <= 0 || c.GetInt("role") != common.RoleRootUser || c.GetInt("subsite_id") != 0 || c.GetInt("user_subsite_id") != 0 {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root administrator access is required"})
		return false
	}
	return true
}

func requireCryptoMerchantSession(c *gin.Context) bool {
	if !requireCryptoPaymentRoot(c) {
		return false
	}
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || machine || identity.SubsiteID != 0 {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "A main-site administrator session is required"})
		return false
	}
	return true
}

func readCryptoMerchantOperation(c *gin.Context, action, orderID string) ([]byte, service.VerificationOperation, bool) {
	if !requireCryptoMerchantSession(c) {
		return nil, service.VerificationOperation{}, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 16384))
	if err != nil {
		common.ApiErrorT(c, "Invalid crypto payment parameters")
		return nil, service.VerificationOperation{}, false
	}
	operation, err := service.CryptoMerchantOperation(action, orderID, body)
	if err != nil {
		common.ApiErrorT(c, "Invalid crypto payment parameters")
		return nil, service.VerificationOperation{}, false
	}
	return body, operation, true
}

func PrepareAdminCryptoPaymentOperation(c *gin.Context) {
	_, operation, ok := readCryptoMerchantOperation(c, c.Query("action"), c.Query("order_id"))
	if ok {
		common.ApiSuccess(c, operation)
	}
}

func requireCryptoMerchantOperation(c *gin.Context, action, orderID string) ([]byte, bool) {
	body, operation, ok := readCryptoMerchantOperation(c, action, orderID)
	if !ok || middleware.RequireSecurityProof(c, operation) == nil {
		return nil, false
	}
	return body, true
}
