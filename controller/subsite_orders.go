package controller

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func registerSubsiteOrderRoutes(owner *gin.RouterGroup) {
	owner.GET("/orders", listSubsiteOrders)
	owner.GET("/orders/:order_key", getSubsiteOrder)
	owner.GET("/orders/:order_key/refunds", listSubsiteOrderRefunds)
	owner.POST("/orders/:order_key/refund-request", requestSubsiteOrderRefund)
	owner.POST("/refunds/:id/cancel", cancelSubsiteOrderRefund)
}

func listSubsiteOrders(c *gin.Context) {
	filter := model.SubsiteOrderFilter{Kind: c.Query("kind"), Status: c.Query("status"), Search: strings.TrimSpace(c.Query("search"))}
	if raw := c.Query("user_id"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
		filter.UserID = value
	}
	page, size, offset := contentPage(c)
	rows, total, err := model.ListSubsiteOrders(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), filter, offset, size)
	subsiteResult(c, gin.H{"items": rows, "total": total, "page": page, "page_size": size}, err)
}

func getSubsiteOrder(c *gin.Context) {
	row, balance, err := model.GetSubsiteOrder(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), c.Param("order_key"))
	subsiteResult(c, gin.H{"order": row, "user_balance": balance}, err)
}

// A tenant receives the financial state needed for its customers, without
// provider diagnostics, platform review notes or merchant identifiers.
type subsiteRefundView struct {
	ID               int    `json:"id"`
	SourceKind       string `json:"source_kind"`
	SourceID         string `json:"source_id"`
	UserID           int    `json:"user_id"`
	Amount           string `json:"amount"`
	AmountUnit       string `json:"amount_unit"`
	CurrencyExponent int32  `json:"currency_exponent"`
	DisplayAmount    string `json:"display_amount"`
	Currency         string `json:"currency"`
	State            string `json:"state"`
	Version          int64  `json:"version"`
	ReservedQuota    int    `json:"reserved_quota"`
	ReservedSeconds  int64  `json:"reserved_seconds"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	CompletedAt      int64  `json:"completed_at"`
}

func projectSubsiteRefund(row model.PaymentRefund) subsiteRefundView {
	return subsiteRefundView{ID: row.ID, SourceKind: row.SourceKind, SourceID: row.SourceID, UserID: row.UserID, Amount: row.Amount, AmountUnit: row.AmountUnit, CurrencyExponent: row.CurrencyExponent, DisplayAmount: row.DisplayAmount, Currency: row.Currency, State: row.State, Version: row.Version, ReservedQuota: row.ReservedQuota, ReservedSeconds: row.ReservedSeconds, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, CompletedAt: row.CompletedAt}
}

func subsiteRefundResult(c *gin.Context, data any, err error) {
	switch {
	case errors.Is(err, model.ErrPaymentRefundInput):
		err = model.ErrSubsiteInvalid
	case errors.Is(err, model.ErrPaymentRefundConflict), errors.Is(err, model.ErrPaymentRefundUnavailable), errors.Is(err, model.ErrInvoiceConflict):
		err = model.ErrSubsiteConflict
	}
	subsiteResult(c, data, err)
}

func listSubsiteOrderRefunds(c *gin.Context) {
	site, actor := managedSubsite(c), c.GetInt("subsite_actor_id")
	kind, id, err := model.ParseSubsiteOrderKey(c.Param("order_key"))
	if err != nil || kind != "topup" && kind != "subscription" {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	// Recheck that the order is actually visible, including shadow exclusion.
	if _, _, err := model.GetSubsiteOrder(c.Request.Context(), site.ID, actor, c.Param("order_key")); err != nil {
		subsiteResult(c, nil, err)
		return
	}
	rows, err := service.ListPaymentRefunds(c.Request.Context(), actor, site.ID, kind, id)
	views := make([]subsiteRefundView, 0, len(rows))
	for _, row := range rows {
		views = append(views, projectSubsiteRefund(row))
	}
	subsiteRefundResult(c, gin.H{"items": views, "limit": 100}, err)
}

func requestSubsiteOrderRefund(c *gin.Context) {
	kind, id, err := model.ParseSubsiteOrderKey(c.Param("order_key"))
	if err != nil || kind != "topup" && kind != "subscription" {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	var input struct {
		SourceKind     string `json:"source_kind"`
		SourceID       string `json:"source_id"`
		Amount         string `json:"amount"`
		Reason         string `json:"reason"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if input.SourceKind != kind || input.SourceID != id {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	numericID, _ := strconv.Atoi(id)
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "refund_request", numericID, 0, input) {
		return
	}
	row, err := service.RequestPaymentRefund(c.Request.Context(), c.GetInt("subsite_actor_id"), site.ID, kind, id, input.Amount, input.Reason, input.IdempotencyKey)
	subsiteRefundResult(c, projectSubsiteRefund(row), err)
}

func cancelSubsiteOrderRefund(c *gin.Context) {
	id := subsiteID(c, "id")
	if id == 0 {
		return
	}
	var input struct {
		ID      int   `json:"id"`
		Version int64 `json:"version"`
	}
	if !subsiteBind(c, &input) {
		return
	}
	if input.ID != id || input.Version < 1 {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "refund_cancel", id, input.Version, input) {
		return
	}
	row, err := service.CancelPaymentRefund(c.Request.Context(), id, input.Version, c.GetInt("subsite_actor_id"), site.ID)
	subsiteRefundResult(c, projectSubsiteRefund(row), err)
}
