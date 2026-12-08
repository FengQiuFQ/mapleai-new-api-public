package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// Payment reconciliation is a main-site root console operation. Machine tokens
// and subsite sessions never gain access to provider receipts or replay.
func requirePaymentEventAdmin(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || machine || identity.SubsiteID != 0 || service.SubsiteTenantID(c.Request.Context()) != 0 || c.GetInt("role") != common.RoleRootUser {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "Root administrator browser sign-in is required"})
		return false
	}
	return true
}

func ListAdminPaymentEvents(c *gin.Context) {
	if !requirePaymentEventAdmin(c) {
		return
	}
	provider, state := c.Query("provider"), c.Query("state")
	if provider != "" && provider != model.PaymentProviderStripe && provider != model.PaymentProviderCreem && provider != model.PaymentProviderWaffo && provider != model.PaymentProviderEpay && provider != model.PaymentProviderWaffoPancake ||
		state != "" && state != "pending" && state != "processing" && state != "completed" && state != "manual_review" {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	before := 0
	if raw := c.Query("before"); raw != "" {
		var err error
		before, err = strconv.Atoi(raw)
		if err != nil || before <= 0 {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
			return
		}
	}
	rows, err := model.ListPaymentEvents(c.Request.Context(), provider, state, before, 50)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("Failed to load payment events"))
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows})
}

func ReplayAdminPaymentEvent(c *gin.Context) {
	if !requirePaymentEventAdmin(c) {
		return
	}
	id, err := strconv.Atoi(c.Param("id"))
	var request struct {
		Version int64 `json:"version"`
	}
	if err != nil || id <= 0 || common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 1024), &request) != nil || request.Version < 1 {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	context, _ := common.Marshal(service.PaymentEventReplayContext{EventID: id, Version: request.Version})
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopePaymentEventReplay, Context: context}) == nil {
		return
	}
	err = service.ReplayPaymentEvent(c.Request.Context(), id, true, request.Version)
	status := http.StatusServiceUnavailable
	if errors.Is(err, model.ErrPaymentEventConflict) || errors.Is(err, model.ErrPaymentEventReceipt) || errors.Is(err, model.ErrPaymentReceiptMismatch) {
		status = http.StatusConflict
	}
	model.RecordAuditLog(c, model.AuditLog{UserId: c.GetInt("id"), ActorRole: c.GetInt("role"), Category: model.AuditCategoryOperation,
		Action: "payment_event.replay", Success: err == nil, Content: "Verified payment event reconciliation", Other: model.AuditOther{Op: &model.AuditOperation{Action: "payment_event.replay", Params: model.AuditFields{"event_id": id, "version": request.Version}}}})
	if err != nil {
		common.ApiErrorStatus(c, status, common.NewMessage("Payment event requires reconciliation; refresh its state before retrying"))
		return
	}
	row, err := model.ReadPaymentEvent(c.Request.Context(), id)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("Reconciliation finished; refresh payment events to read its result"))
		return
	}
	common.ApiSuccess(c, row)
}

func RegisterPaymentEventRoutes(api *gin.RouterGroup) {
	admin := api.Group("/admin/payment-events", middleware.RootAuth(), middleware.DisableCache())
	admin.GET("", ListAdminPaymentEvents)
	admin.POST("/:id/replay", middleware.CriticalRateLimit(), ReplayAdminPaymentEvent)
}
