package controller

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	invoiceapi "github.com/QuantumNous/new-api/pkg/invoice"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func invoiceMainUser(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	if c.GetInt("id") <= 0 || service.SubsiteTenantID(c.Request.Context()) != 0 {
		c.AbortWithStatus(http.StatusForbidden)
		return false
	}
	var user model.User
	if model.DB.WithContext(c.Request.Context()).Select("id", "subsite_id").First(&user, c.GetInt("id")).Error != nil || user.SubsiteID != 0 {
		c.AbortWithStatus(http.StatusForbidden)
		return false
	}
	return true
}
func invoiceAdmin(c *gin.Context) bool {
	if !invoiceMainUser(c) {
		return false
	}
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || machine || identity.SubsiteID != 0 || c.GetInt("role") != common.RoleRootUser {
		c.AbortWithStatus(http.StatusForbidden)
		return false
	}
	return true
}
func invoiceError(c *gin.Context, err error) {
	status, message := http.StatusServiceUnavailable, "Invoice operation is temporarily unavailable; refresh its status before retrying"
	switch {
	case errors.Is(err, model.ErrInvoiceInput):
		status, message = http.StatusBadRequest, "Invalid invoice parameters"
	case errors.Is(err, model.ErrInvoiceConflict):
		status, message = http.StatusConflict, "Invoice or its sources changed; refresh before retrying"
	case errors.Is(err, model.ErrInvoiceDisabled):
		status, message = http.StatusConflict, "Invoice service is not enabled"
	case model.InvoiceIsNotFound(err):
		status, message = http.StatusNotFound, "Invoice was not found"
	case errors.Is(err, model.ErrWalletInsufficient):
		status, message = http.StatusConflict, "Insufficient wallet balance for invoice service fees"
	}
	common.ApiErrorStatus(c, status, common.NewMessage(message))
}
func invoiceID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		invoiceError(c, model.ErrInvoiceInput)
		return 0, false
	}
	return id, true
}
func invoiceDecode(c *gin.Context, target any) bool {
	if common.DecodeJsonBody(http.MaxBytesReader(c.Writer, c.Request.Body, 32768), target) != nil {
		invoiceError(c, model.ErrInvoiceInput)
		return false
	}
	return true
}

func InvoiceUserOptions(c *gin.Context) {
	if !invoiceMainUser(c) {
		return
	}
	out, err := service.GetInvoiceOptions(c.Request.Context(), c.GetInt("id"))
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, out)
}
func InvoiceUserSources(c *gin.Context) {
	if !invoiceMainUser(c) {
		return
	}
	cfg, err := model.ReadInvoiceConfig(c.Request.Context())
	if err != nil {
		invoiceError(c, err)
		return
	}
	if !cfg.Enabled {
		common.ApiSuccess(c, model.InvoiceSourcePage{Items: []model.InvoiceSource{}, NextTopup: -1, NextRedeem: -1})
		return
	}
	cursor := model.InvoiceSourceCursor{}
	for name, target := range map[string]*int{"before_topup": &cursor.TopupBefore, "before_redeem": &cursor.RedeemBefore} {
		if raw, exists := c.GetQuery(name); exists {
			value, err := strconv.Atoi(raw)
			if err != nil || value < -1 {
				invoiceError(c, model.ErrInvoiceInput)
				return
			}
			*target = value
		}
	}
	page, err := model.ReadInvoiceSourcesPage(c.Request.Context(), c.GetInt("id"), cfg, cursor)
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, page)
}
func InvoiceUserPreview(c *gin.Context) {
	if !invoiceMainUser(c) {
		return
	}
	var input service.InvoicePreviewInput
	if !invoiceDecode(c, &input) {
		return
	}
	out, err := service.PreviewInvoice(c.Request.Context(), c.GetInt("id"), input)
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, out)
}
func InvoiceUserSubmit(c *gin.Context) {
	if !invoiceMainUser(c) {
		return
	}
	var input service.InvoiceSubmitInput
	if !invoiceDecode(c, &input) {
		return
	}
	row, replay, err := service.SubmitInvoice(c.Request.Context(), c.GetInt("id"), input)
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"invoice": row, "idempotent_replay": replay})
}
func invoiceList(c *gin.Context, admin bool) {
	if admin {
		if !invoiceAdmin(c) {
			return
		}
	} else if !invoiceMainUser(c) {
		return
	}
	before := 0
	if raw := c.Query("before"); raw != "" {
		var err error
		before, err = strconv.Atoi(raw)
		if err != nil || before <= 0 {
			invoiceError(c, model.ErrInvoiceInput)
			return
		}
	}
	userID := c.GetInt("id")
	if admin {
		userID = 0
	}
	rows, err := model.ListInvoices(c.Request.Context(), userID, before)
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows})
}
func InvoiceUserList(c *gin.Context)  { invoiceList(c, false) }
func InvoiceAdminList(c *gin.Context) { invoiceList(c, true) }
func invoiceDetail(c *gin.Context, admin bool) {
	if admin {
		if !invoiceAdmin(c) {
			return
		}
	} else if !invoiceMainUser(c) {
		return
	}
	id, ok := invoiceID(c)
	if !ok {
		return
	}
	userID := c.GetInt("id")
	if admin {
		userID = 0
	}
	row, err := model.GetInvoice(c.Request.Context(), id, userID)
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}
func InvoiceUserDetail(c *gin.Context)  { invoiceDetail(c, false) }
func InvoiceAdminDetail(c *gin.Context) { invoiceDetail(c, true) }
func InvoiceUserSync(c *gin.Context) {
	if !invoiceMainUser(c) {
		return
	}
	id, ok := invoiceID(c)
	if !ok {
		return
	}
	row, err := service.SyncInvoice(c.Request.Context(), id, c.GetInt("id"))
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}
func invoiceDownload(c *gin.Context, admin bool) {
	if admin {
		if !invoiceAdmin(c) {
			return
		}
	} else if !invoiceMainUser(c) {
		return
	}
	id, ok := invoiceID(c)
	if !ok {
		return
	}
	userID := c.GetInt("id")
	if admin {
		userID = 0
	}
	format := c.DefaultQuery("format", "pdf")
	if format != "pdf" && format != "original" {
		invoiceError(c, model.ErrInvoiceInput)
		return
	}
	result, row, err := service.DownloadInvoice(c.Request.Context(), id, userID, format)
	if err != nil {
		invoiceError(c, err)
		return
	}
	media, name := invoiceapi.SanitizeDownloadFile(row.InvoiceNo, format, result.ContentType)
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, media, result.Data)
}
func InvoiceUserDownload(c *gin.Context)  { invoiceDownload(c, false) }
func InvoiceAdminDownload(c *gin.Context) { invoiceDownload(c, true) }

func InvoiceAdminConfig(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	cfg, err := model.ReadInvoiceConfig(c.Request.Context())
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, invoiceConfigResponse(cfg))
}

type invoiceAdminActionBody struct {
	Version int64  `json:"version"`
	Reason  string `json:"reason"`
}

func invoiceAdminBody(c *gin.Context, action string, id int) ([]byte, int64, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 32768))
	if err != nil {
		invoiceError(c, model.ErrInvoiceInput)
		return nil, 0, false
	}
	version := int64(0)
	if action == "configure" {
		var input service.InvoiceConfigUpdate
		if common.DecodeJsonBody(bytes.NewReader(raw), &input) != nil {
			invoiceError(c, model.ErrInvoiceInput)
			return nil, 0, false
		}
		version = input.Configuration.Version
	} else {
		var input invoiceAdminActionBody
		if common.DecodeJsonBody(bytes.NewReader(raw), &input) != nil || !service.InvoiceAdminReasonValid(input.Reason) {
			invoiceError(c, model.ErrInvoiceInput)
			return nil, 0, false
		}
		version = input.Version
	}
	if version < 1 {
		invoiceError(c, model.ErrInvoiceInput)
		return nil, 0, false
	}
	operation, err := service.InvoiceOperation(action, id, version, raw)
	if err != nil {
		invoiceError(c, model.ErrInvoiceInput)
		return nil, 0, false
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	if c.FullPath() == "/api/admin/invoices/prepare" {
		common.ApiSuccess(c, operation)
		return raw, version, true
	}
	if middleware.RequireSecurityProof(c, operation) == nil {
		return nil, 0, false
	}
	return raw, version, true
}

func InvoiceAdminPrepare(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	id := 0
	if raw := c.Query("invoice_id"); raw != "" {
		var err error
		id, err = strconv.Atoi(raw)
		if err != nil {
			invoiceError(c, model.ErrInvoiceInput)
			return
		}
	}
	_, _, _ = invoiceAdminBody(c, c.Query("action"), id)
}
func InvoiceAdminSaveConfig(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	raw, _, ok := invoiceAdminBody(c, "configure", 0)
	if !ok {
		return
	}
	var input service.InvoiceConfigUpdate
	_ = common.Unmarshal(raw, &input)
	cfg, err := service.SaveInvoiceConfig(c.Request.Context(), input)
	if err != nil {
		invoiceError(c, err)
		return
	}
	recordManageAudit(c, "invoice.configure", map[string]any{"version": cfg.Version, "enabled": cfg.Enabled})
	common.ApiSuccess(c, invoiceConfigResponse(cfg))
}
func InvoiceAdminAction(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	id, ok := invoiceID(c)
	if !ok {
		return
	}
	action := c.Param("action")
	raw, version, ok := invoiceAdminBody(c, action, id)
	if !ok {
		return
	}
	var input invoiceAdminActionBody
	_ = common.Unmarshal(raw, &input)
	var row model.InvoiceRequest
	var err error
	switch action {
	case "approve":
		row, err = service.ApproveInvoice(c.Request.Context(), id, version, c.GetInt("id"))
	case "reject":
		if strings.TrimSpace(input.Reason) == "" {
			invoiceError(c, model.ErrInvoiceInput)
			return
		}
		row, err = model.RejectInvoice(c.Request.Context(), id, version, c.GetInt("id"), input.Reason, false)
	case "cancel":
		row, err = service.CancelInvoice(c.Request.Context(), id, version, c.GetInt("id"), input.Reason)
	case "sync":
		row, err = model.GetInvoice(c.Request.Context(), id, 0)
		if err == nil && row.Version != version {
			err = model.ErrInvoiceConflict
		}
		if err == nil {
			row, err = service.SyncInvoice(c.Request.Context(), id, 0)
		}
	default:
		err = model.ErrInvoiceInput
	}
	recordManageAudit(c, "invoice."+action, map[string]any{"invoice_id": id, "version": version, "success": err == nil})
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, row)
}
func InvoiceWebhook(c *gin.Context) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
	if err != nil || service.HandleInvoiceWebhook(c.Request.Context(), c.Request.Header, raw) != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	c.Status(http.StatusNoContent)
}

func InvoiceAdminUpstreamStatus(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	out, err := service.GetInvoiceUpstreamStatus(c.Request.Context())
	if err != nil {
		invoiceError(c, err)
		return
	}
	common.ApiSuccess(c, out)
}

func InvoiceAdminSaveWebhook(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	raw, version, ok := invoiceAdminBody(c, "webhook_save", 0)
	if !ok {
		return
	}
	var input struct {
		URL     string `json:"url"`
		Enabled bool   `json:"enabled"`
	}
	if common.Unmarshal(raw, &input) != nil {
		invoiceError(c, model.ErrInvoiceInput)
		return
	}
	out, err := service.SaveInvoiceUpstreamWebhook(c.Request.Context(), version, input.URL, input.Enabled)
	if err != nil {
		invoiceError(c, err)
		return
	}
	recordManageAudit(c, "invoice.webhook_save", map[string]any{"version": version, "enabled": input.Enabled})
	common.ApiSuccess(c, out)
}

func InvoiceAdminTestWebhook(c *gin.Context) {
	if !invoiceAdmin(c) {
		return
	}
	_, version, ok := invoiceAdminBody(c, "webhook_test", 0)
	if !ok {
		return
	}
	out, err := service.TestInvoiceUpstreamWebhook(c.Request.Context(), version)
	if err != nil {
		invoiceError(c, err)
		return
	}
	recordManageAudit(c, "invoice.webhook_test", map[string]any{"version": version})
	common.ApiSuccess(c, out)
}

func RegisterInvoiceRoutes(api *gin.RouterGroup) {
	api.POST("/invoice/webhook", middleware.DisableCache(), InvoiceWebhook)
	user := api.Group("/user/invoices", middleware.UserAuth(), middleware.DisableCache())
	user.GET("/options", InvoiceUserOptions)
	user.GET("/sources", InvoiceUserSources)
	user.POST("/preview", middleware.UserCriticalRateLimit("invoice"), InvoiceUserPreview)
	user.GET("", InvoiceUserList)
	user.POST("", middleware.UserCriticalRateLimit("invoice"), InvoiceUserSubmit)
	user.GET("/:id", InvoiceUserDetail)
	user.POST("/:id/sync", middleware.UserCriticalRateLimit("invoice"), InvoiceUserSync)
	user.GET("/:id/download", middleware.UserCriticalRateLimit("invoice"), InvoiceUserDownload)
	admin := api.Group("/admin/invoices", middleware.RootAuth(), middleware.DisableCache())
	admin.GET("/config", InvoiceAdminConfig)
	admin.GET("/upstream-status", InvoiceAdminUpstreamStatus)
	admin.PUT("/webhook", middleware.CriticalRateLimit(), InvoiceAdminSaveWebhook)
	admin.POST("/webhook/test", middleware.CriticalRateLimit(), InvoiceAdminTestWebhook)
	admin.PUT("/config", middleware.CriticalRateLimit(), InvoiceAdminSaveConfig)
	admin.POST("/prepare", middleware.CriticalRateLimit(), InvoiceAdminPrepare)
	admin.GET("/orders", InvoiceAdminList)
	admin.GET("/:id", InvoiceAdminDetail)
	admin.GET("/:id/download", InvoiceAdminDownload)
	admin.POST("/:id/:action", middleware.CriticalRateLimit(), InvoiceAdminAction)
}

func invoiceConfigResponse(cfg model.InvoiceConfig) any {
	return struct {
		model.InvoiceConfig
		APIKeyConfigured        bool `json:"api_key_configured"`
		WebhookSecretConfigured bool `json:"webhook_secret_configured"`
	}{cfg, cfg.APIKeyCiphertext != "", cfg.WebhookSecretCiphertext != ""}
}
