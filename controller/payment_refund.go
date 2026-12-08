package controller

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func requirePaymentRefundBrowser(c *gin.Context, root bool) bool {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || identity.SessionID == "" || machine || identity.SubsiteID != 0 || service.SubsiteTenantID(c.Request.Context()) != 0 || root && c.GetInt("role") != common.RoleRootUser {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Main-site browser sign-in is required"})
		return false
	}
	return true
}

func decodePaymentRefundBody(c *gin.Context, target any, names ...string) error {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 10<<10))
	if err != nil || common.GetJsonType(body) != "object" {
		return model.ErrPaymentRefundInput
	}
	var fields map[string]common.RawMessage
	if common.Unmarshal(body, &fields) != nil {
		return model.ErrPaymentRefundInput
	}
	for _, name := range names {
		delete(fields, name)
	}
	if len(fields) != 0 || common.Unmarshal(body, target) != nil {
		return model.ErrPaymentRefundInput
	}
	return nil
}

func paymentRefundError(c *gin.Context, err error) {
	status, message := http.StatusServiceUnavailable, "Refund operation requires reconciliation; refresh before retrying"
	if errors.Is(err, model.ErrPaymentRefundInput) {
		status, message = http.StatusBadRequest, "Invalid refund parameters"
	}
	if errors.Is(err, model.ErrSubsiteForbidden) {
		status, message = http.StatusForbidden, "Refund access is not permitted"
	}
	if errors.Is(err, model.ErrPaymentRefundConflict) || errors.Is(err, model.ErrInvoiceConflict) || errors.Is(err, model.ErrWalletInsufficient) {
		status, message = http.StatusConflict, "Refund or its source changed; refresh before retrying"
	}
	if errors.Is(err, model.ErrPaymentRefundUnavailable) {
		status, message = http.StatusConflict, "Verified refund is not available for this order"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message))
}

func paymentRefundProof(c *gin.Context, scope string, value any) bool {
	raw, _ := common.Marshal(value)
	return middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: scope, Context: raw}) != nil
}

func paymentRefundModelInput(c *gin.Context, input service.PaymentRefundRequestContext) model.PaymentRefundCreateInput {
	return model.PaymentRefundCreateInput{ActorID: c.GetInt("id"), SourceKind: input.SourceKind, SourceID: input.SourceID, Amount: input.Amount, Reason: input.Reason, IdempotencyKey: input.IdempotencyKey, Force: input.Force, Deduct: input.Deduct}
}

func ListAdminPaymentRefunds(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, true) {
		return
	}
	rows, err := service.ListPaymentRefunds(c.Request.Context(), c.GetInt("id"), 0, c.Query("source_kind"), c.Query("source_id"))
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows})
}

func PreviewAdminPaymentRefund(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, true) {
		return
	}
	var input service.PaymentRefundRequestContext
	if err := decodePaymentRefundBody(c, &input, "source_kind", "source_id", "amount", "reason", "idempotency_key", "force", "deduct"); err != nil {
		paymentRefundError(c, err)
		return
	}
	plan, err := service.PreviewPaymentRefund(c.Request.Context(), paymentRefundModelInput(c, input))
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, plan)
}

func CreateAdminPaymentRefund(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, true) {
		return
	}
	var input service.PaymentRefundRequestContext
	if err := decodePaymentRefundBody(c, &input, "source_kind", "source_id", "amount", "reason", "idempotency_key", "force", "deduct"); err != nil {
		paymentRefundError(c, err)
		return
	}
	if !paymentRefundProof(c, service.VerificationScopePaymentRefundRequest, input) {
		return
	}
	row, err := service.RequestPaymentRefundWithOptions(c.Request.Context(), paymentRefundModelInput(c, input))
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}

func AdminPaymentRefundAction(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, true) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		paymentRefundError(c, model.ErrPaymentRefundInput)
		return
	}
	var input struct {
		Version int64  `json:"version"`
		Reason  string `json:"reason,omitempty"`
	}
	if decodePaymentRefundBody(c, &input, "version", "reason") != nil || input.Version < 1 {
		paymentRefundError(c, model.ErrPaymentRefundInput)
		return
	}
	action := c.Param("action")
	var row model.PaymentRefund
	if action == "reject" {
		if !paymentRefundProof(c, service.VerificationScopePaymentRefundReject, service.PaymentRefundRejectContext{RefundID: id, Version: input.Version, Reason: input.Reason}) {
			return
		}
		row, err = model.RejectPaymentRefund(c.Request.Context(), id, input.Version, c.GetInt("id"), input.Reason)
	} else if action == "approve" || action == "reconcile" {
		if input.Reason != "" {
			paymentRefundError(c, model.ErrPaymentRefundInput)
			return
		}
		scope := service.VerificationScopePaymentRefundApprove
		if action == "reconcile" {
			scope = service.VerificationScopePaymentRefundReconcile
		}
		if !paymentRefundProof(c, scope, service.PaymentRefundActionContext{RefundID: id, Version: input.Version}) {
			return
		}
		row, err = service.ExecutePaymentRefund(c.Request.Context(), id, input.Version, c.GetInt("id"), action == "reconcile")
	} else {
		paymentRefundError(c, model.ErrPaymentRefundInput)
		return
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation, Action: "payment_refund." + action, Success: err == nil, Content: "Payment refund operation", Other: model.AuditOther{Op: &model.AuditOperation{Action: action, Params: model.AuditFields{"refund_id": id, "version": input.Version}}}})
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}

func GetPaymentRefundConfig(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, true) {
		return
	}
	config, err := model.ReadPaymentRefundConfig(c.Request.Context())
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, config)
}
func UpdatePaymentRefundConfig(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, true) {
		return
	}
	var input service.PaymentRefundConfigContext
	if decodePaymentRefundBody(c, &input, "version", "stripe_enabled", "epay_enabled", "allow_user_refund", "allow_subsite_refund") != nil || input.Version < 1 {
		paymentRefundError(c, model.ErrPaymentRefundInput)
		return
	}
	if !paymentRefundProof(c, service.VerificationScopePaymentRefundConfig, input) {
		return
	}
	config, err := model.SavePaymentRefundConfig(c.Request.Context(), model.PaymentRefundConfig{Version: input.Version, StripeEnabled: input.StripeEnabled, EpayEnabled: input.EpayEnabled, AllowUserRefund: input.AllowUserRefund, AllowSubsiteRefund: input.AllowSubsiteRefund})
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, config)
}

func ListUserPaymentRefunds(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, false) {
		return
	}
	rows, err := service.ListPaymentRefunds(c.Request.Context(), c.GetInt("id"), 0, c.Query("source_kind"), c.Query("source_id"))
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows})
}

// The order projection supplies native amount units; the UI never guesses
// whether a provider uses cents or major currency units.
func GetUserPaymentRefundSource(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, false) {
		return
	}
	source, err := model.PaymentRefundSourceTx(model.DB.WithContext(c.Request.Context()), c.Query("source_kind"), c.Query("source_id"))
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	if source.SubsiteID != 0 || source.UserID != c.GetInt("id") && c.GetInt("role") != common.RoleRootUser {
		paymentRefundError(c, model.ErrSubsiteForbidden)
		return
	}
	common.ApiSuccess(c, source)
}

func CreateUserPaymentRefund(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, false) {
		return
	}
	var input service.PaymentRefundRequestContext
	if decodePaymentRefundBody(c, &input, "source_kind", "source_id", "amount", "reason", "idempotency_key", "force", "deduct") != nil || input.Force || !input.Deduct {
		paymentRefundError(c, model.ErrPaymentRefundInput)
		return
	}
	row, err := service.RequestPaymentRefund(c.Request.Context(), c.GetInt("id"), 0, input.SourceKind, input.SourceID, input.Amount, input.Reason, input.IdempotencyKey)
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}
func CancelUserPaymentRefund(c *gin.Context) {
	if !requirePaymentRefundBrowser(c, false) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	var input struct {
		Version int64 `json:"version"`
	}
	if err != nil || id <= 0 || decodePaymentRefundBody(c, &input, "version") != nil || input.Version < 1 {
		paymentRefundError(c, model.ErrPaymentRefundInput)
		return
	}
	row, err := service.CancelPaymentRefund(c.Request.Context(), id, input.Version, c.GetInt("id"), 0)
	if err != nil {
		paymentRefundError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}

func RegisterPaymentRefundRoutes(api *gin.RouterGroup) {
	admin := api.Group("/admin/payment-refunds", middleware.RootAuth(), middleware.DisableCache())
	admin.GET("", ListAdminPaymentRefunds)
	admin.GET("/config", GetPaymentRefundConfig)
	admin.PUT("/config", middleware.CriticalRateLimit(), UpdatePaymentRefundConfig)
	admin.POST("/prepare", middleware.CriticalRateLimit(), PreviewAdminPaymentRefund)
	admin.POST("", middleware.CriticalRateLimit(), CreateAdminPaymentRefund)
	admin.POST("/:id/:action", middleware.CriticalRateLimit(), AdminPaymentRefundAction)
	user := api.Group("/user/payment-refunds", middleware.UserAuth(), middleware.DisableCache())
	user.GET("", ListUserPaymentRefunds)
	user.GET("/source", GetUserPaymentRefundSource)
	user.POST("", middleware.CriticalRateLimit(), CreateUserPaymentRefund)
	user.POST("/:id/cancel", middleware.CriticalRateLimit(), CancelUserPaymentRefund)
}
