package controller

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func requireCaptureRoot(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machineIdentity := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || machineIdentity || c.GetBool("use_access_token") || identity.SubsiteID != 0 || service.SubsiteTenantID(c.Request.Context()) != 0 || c.GetInt("role") != common.RoleRootUser {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "A main-site root administrator session is required"})
		return false
	}
	return true
}

func captureInstance(c *gin.Context, required bool) *requestcapture.Manager {
	m := service.GetRequestCaptureManager()
	if m == nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Capture storage is not configured on this instance"})
		return nil
	}
	c.Header("X-Capture-Instance", m.InstanceID())
	wanted := c.GetHeader("X-Capture-Instance")
	if required && wanted == "" || wanted != "" && wanted != m.InstanceID() {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"success": false, "message": "Capture instance changed; refresh before continuing"})
		return nil
	}
	return m
}

func captureAPIError(c *gin.Context, err error) {
	status, message := http.StatusServiceUnavailable, "Capture storage is temporarily unavailable"
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, requestcapture.ErrNotFound):
		status, message = http.StatusNotFound, "Capture was not found on this instance"
	case errors.Is(err, requestcapture.ErrDisabled):
		status, message = http.StatusConflict, "Request capture is disabled"
	case errors.Is(err, requestcapture.ErrFinalizing):
		status, message = http.StatusConflict, "Stop the task and wait for active requests before exporting"
	case errors.Is(err, requestcapture.ErrCapacity):
		status, message = http.StatusTooManyRequests, "Capture capacity reached"
	case errors.Is(err, service.ErrCaptureSettingChanged):
		status, message = http.StatusConflict, err.Error()
	}
	c.AbortWithStatusJSON(status, gin.H{"success": false, "message": message})
}

func captureBody(c *gin.Context, limit int64) ([]byte, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid capture parameters"})
		return nil, false
	}
	return raw, true
}

func captureOffset(c *gin.Context) (int64, bool) {
	offset, err := strconv.ParseInt(c.DefaultQuery("offset", "0"), 10, 64)
	if err != nil || offset < 0 {
		common.ApiErrorMsg(c, "Invalid content offset")
		return 0, false
	}
	return offset, true
}

func captureProof(c *gin.Context, action string, raw []byte) bool {
	offset, ok := captureOffset(c)
	if !ok {
		return false
	}
	op := service.RequestCaptureOperation(action, c.Param("task"), c.Param("record"), c.Param("part"), offset, raw)
	return middleware.RequireSecurityProof(c, op) != nil
}

// Prepare returns only an operation digest. It neither collects traffic nor
// grants a payload read; each final endpoint consumes its own one-use proof.
func PrepareRequestCapture(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	raw, ok := captureBody(c, 4096)
	if !ok {
		return
	}
	offset, ok := captureOffset(c)
	if !ok {
		return
	}
	op := service.RequestCaptureOperation(c.Query("action"), c.Query("task_id"), c.Query("record_id"), c.Query("part"), offset, raw)
	if _, err := service.BindVerificationOperation(op); err != nil {
		common.ApiErrorMsg(c, "Invalid capture action")
		return
	}
	common.ApiSuccess(c, op)
}

func GetRequestCaptureConfig(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	cfg, err := service.GetCaptureSettings(c.Request.Context())
	if err != nil {
		captureAPIError(c, err)
		return
	}
	instance := ""
	var stats any
	if m := service.GetRequestCaptureManager(); m != nil {
		instance = m.InstanceID()
		stats = m.Stats()
		c.Header("X-Capture-Instance", instance)
	}
	common.ApiSuccess(c, gin.H{"configuration": cfg, "instance_id": instance, "storage_ready": instance != "", "stats": stats})
}

func UpdateRequestCaptureConfig(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	raw, ok := captureBody(c, 4096)
	if !ok {
		return
	}
	var cfg service.CaptureSettings
	if common.Unmarshal(raw, &cfg) != nil || cfg.Config().Validate() != nil {
		common.ApiErrorMsg(c, "Invalid capture settings")
		return
	}
	if service.GetRequestCaptureManager() != nil && captureInstance(c, true) == nil {
		return
	}
	if !captureProof(c, "configure", raw) {
		return
	}
	// Older capture clients do not own the independent small-retention switch.
	var fields map[string]json.RawMessage
	if common.Unmarshal(raw, &fields) == nil {
		if _, present := fields["small_request_enabled"]; !present {
			current, err := service.GetCaptureSettings(c.Request.Context())
			if err != nil {
				captureAPIError(c, err)
				return
			}
			cfg.SmallRequestEnabled = current.SmallRequestEnabled
		}
	}
	if err := service.SaveCaptureSettings(c.Request.Context(), cfg); err != nil {
		captureAPIError(c, err)
		return
	}
	recordManageAudit(c, "request_capture.configure", map[string]any{"enabled": cfg.Enabled, "diagnostic_enabled": cfg.ID1DiagnosticEnabled, "quota_mib": cfg.QuotaMiB, "retention_days": cfg.RetentionDays})
	GetRequestCaptureConfig(c)
}

func capturePagination(c *gin.Context) (int, int) {
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "25"))
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size = min(max(size, 1), 100)
	page = min(max(page, 1), 1000)
	return size, (page - 1) * size
}

func ListRequestCaptureTasks(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, false)
	if m == nil {
		return
	}
	size, offset := capturePagination(c)
	rows, err := m.Tasks(c.Request.Context(), size, offset)
	if err != nil {
		captureAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "has_more": len(rows) == size, "stats": m.Stats()})
}

func CreateRequestCaptureTask(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	raw, ok := captureBody(c, 4096)
	if !ok {
		return
	}
	var req requestcapture.CreateTask
	if common.Unmarshal(raw, &req) != nil || req.DurationMinutes < 1 || req.DurationMinutes > 1440 {
		common.ApiErrorMsg(c, "Invalid capture task")
		return
	}
	name := ""
	switch req.TargetType {
	case "user":
		var user model.User
		if req.TargetID <= 0 || model.DB.WithContext(c.Request.Context()).Where("id = ? AND subsite_id = ?", req.TargetID, 0).First(&user).Error != nil {
			common.ApiErrorMsg(c, "User was not found")
			return
		}
		name = user.Username
	case "account":
		var channel model.Channel
		if req.TargetID <= 0 || model.DB.WithContext(c.Request.Context()).Where("id = ? AND subsite_id = ?", req.TargetID, 0).First(&channel).Error != nil {
			common.ApiErrorMsg(c, "Channel was not found")
			return
		}
		name = channel.Name
	case "group":
		if !ratio_setting.ContainsGroupRatio(req.TargetGroup) {
			common.ApiErrorMsg(c, "Group was not found")
			return
		}
		name = req.TargetGroup
	default:
		common.ApiErrorMsg(c, "Invalid capture target")
		return
	}
	if !captureProof(c, "create", raw) {
		return
	}
	task, err := m.Create(c.Request.Context(), req, name)
	if err != nil {
		captureAPIError(c, err)
		return
	}
	recordManageAudit(c, "request_capture.create", map[string]any{"task_id": task.ID, "target_type": req.TargetType, "target_id": req.TargetID, "duration_minutes": req.DurationMinutes, "save_media": req.SaveMedia})
	common.ApiSuccess(c, task)
}

func StopRequestCaptureTask(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	if !captureProof(c, "stop", nil) {
		return
	}
	if err := m.Stop(c.Request.Context(), c.Param("task")); err != nil {
		captureAPIError(c, err)
		return
	}
	recordManageAudit(c, "request_capture.stop", map[string]any{"task_id": c.Param("task")})
	common.ApiSuccess(c, nil)
}

func DeleteRequestCaptureTask(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	if !captureProof(c, "delete", nil) {
		return
	}
	if err := m.Delete(c.Request.Context(), c.Param("task")); err != nil {
		captureAPIError(c, err)
		return
	}
	recordManageAudit(c, "request_capture.delete", map[string]any{"task_id": c.Param("task")})
	common.ApiSuccess(c, nil)
}

func ListRequestCaptureRecords(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	if len(c.Query("request_id")) > 256 {
		common.ApiErrorMsg(c, "Invalid request ID")
		return
	}
	size, offset := capturePagination(c)
	rows, err := m.Records(c.Request.Context(), c.Param("task"), c.Query("request_id"), c.Query("errors_only") == "true", size, offset)
	if err != nil {
		captureAPIError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": rows, "has_more": len(rows) == size})
}

func GetRequestCaptureRecord(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	r, err := m.Record(c.Request.Context(), c.Param("task"), c.Param("record"))
	if err != nil {
		captureAPIError(c, err)
		return
	}
	common.ApiSuccess(c, r)
}

func GetRequestCaptureContent(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	offset, ok := captureOffset(c)
	if !ok || !captureProof(c, "content", nil) {
		return
	}
	text, next, more, err := m.Preview(c.Request.Context(), c.Param("task"), c.Param("record"), c.Param("part"), offset)
	if err != nil {
		captureAPIError(c, err)
		return
	}
	recordManageAudit(c, "request_capture.content", map[string]any{"task_id": c.Param("task"), "record_id": c.Param("record"), "part": c.Param("part"), "offset": offset})
	common.ApiSuccess(c, gin.H{"text": text, "next_offset": next, "has_more": more})
}

func ExportRequestCapture(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	m := captureInstance(c, true)
	if m == nil {
		return
	}
	if !captureProof(c, "export", nil) {
		return
	}
	task, err := m.Task(c.Request.Context(), c.Param("task"))
	if err != nil {
		captureAPIError(c, err)
		return
	}
	if task.Status == "running" && c.Param("record") == "" {
		captureAPIError(c, requestcapture.ErrFinalizing)
		return
	}
	recordManageAudit(c, "request_capture.export", map[string]any{"task_id": task.ID, "record_id": c.Param("record")})
	c.Header("Content-Type", "application/gzip")
	c.Header("Content-Disposition", "attachment; filename=request-capture-"+task.ID+".tar.gz")
	if err = m.Export(c.Request.Context(), c.Writer, task.ID, c.Param("record")); err != nil {
		if !c.Writer.Written() {
			c.Header("Content-Disposition", "")
			captureAPIError(c, err)
		} else {
			controller := http.NewResponseController(c.Writer)
			_ = controller.SetWriteDeadline(time.Now().Add(-time.Second))
			_ = controller.Flush()
			c.Abort()
		}
	}
}

func RegisterRequestCaptureRoutes(api *gin.RouterGroup) {
	r := api.Group("/ops-center/capture", middleware.RootAuth(), middleware.DisableCache())
	r.GET("/config", GetRequestCaptureConfig)
	r.POST("/prepare", middleware.CriticalRateLimit(), PrepareRequestCapture)
	r.PUT("/config", middleware.CriticalRateLimit(), UpdateRequestCaptureConfig)
	r.GET("/tasks", ListRequestCaptureTasks)
	r.POST("/tasks", middleware.CriticalRateLimit(), CreateRequestCaptureTask)
	r.POST("/tasks/:task/stop", middleware.CriticalRateLimit(), StopRequestCaptureTask)
	r.DELETE("/tasks/:task", middleware.CriticalRateLimit(), DeleteRequestCaptureTask)
	r.GET("/tasks/:task/records", ListRequestCaptureRecords)
	r.GET("/tasks/:task/records/:record", GetRequestCaptureRecord)
	r.GET("/tasks/:task/records/:record/content/:part", middleware.CriticalRateLimit(), GetRequestCaptureContent)
	r.GET("/tasks/:task/export", middleware.CriticalRateLimit(), ExportRequestCapture)
	r.GET("/tasks/:task/records/:record/export", middleware.CriticalRateLimit(), ExportRequestCapture)
}
