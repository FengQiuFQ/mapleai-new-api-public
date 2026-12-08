package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func smallRequestStore() *model.SmallRequestStore { return &model.SmallRequestStore{DB: model.DB} }
func smallRequestError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"success": false, "message": "Small request record is absent or expired"})
		return
	}
	if errors.Is(err, service.ErrCaptureSettingChanged) {
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"success": false, "message": "Capture settings changed; refresh before saving"})
		return
	}
	c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "Small request retention is temporarily unavailable"})
}
func smallRequestProof(c *gin.Context, action string, id int64, body []byte) bool {
	return middleware.RequireSecurityProof(c, service.SmallRequestOperation(action, id, body)) != nil
}
func PrepareSmallRequestAction(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	body, ok := captureBody(c, 4096)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.DefaultQuery("record_id", "0"), 10, 64)
	if err != nil {
		common.ApiErrorMsg(c, "Invalid record ID")
		return
	}
	op := service.SmallRequestOperation(c.Query("action"), id, body)
	if _, err := service.BindVerificationOperation(op); err != nil {
		common.ApiErrorMsg(c, "Invalid small request action")
		return
	}
	common.ApiSuccess(c, op)
}
func GetSmallRequestConfig(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	config, err := service.GetCaptureSettings(c.Request.Context())
	if err != nil {
		smallRequestError(c, err)
		return
	}
	ready := false
	if recorder := service.GetSmallRequestRecorder(); recorder != nil {
		ready = recorder.Ready()
	}
	common.ApiSuccess(c, gin.H{"enabled": config.SmallRequestEnabled, "ready": ready, "revision": config.Revision, "retention_hours": 24, "input_token_limit": 1000, "request_bytes": requestcapture.SmallRequestLimit, "response_bytes": requestcapture.SmallResponseLimit, "stored_bytes_limit": requestcapture.SmallStoredBytesLimit})
}
func SetSmallRequestConfig(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	body, ok := captureBody(c, 4096)
	if !ok {
		return
	}
	if !smallRequestProof(c, "configure", 0, body) {
		return
	}
	var request struct {
		Enabled  bool  `json:"enabled"`
		Revision int64 `json:"revision"`
	}
	if common.Unmarshal(body, &request) != nil || request.Revision < 0 {
		common.ApiErrorMsg(c, "Invalid configuration")
		return
	}
	config, err := service.GetCaptureSettings(c.Request.Context())
	if err != nil {
		smallRequestError(c, err)
		return
	}
	if config.Revision != request.Revision {
		smallRequestError(c, service.ErrCaptureSettingChanged)
		return
	}
	config.SmallRequestEnabled = request.Enabled
	if err := service.SaveCaptureSettings(c.Request.Context(), config); err != nil {
		smallRequestError(c, err)
		return
	}
	GetSmallRequestConfig(c)
}
func GetSmallRequestStats(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	stats, err := smallRequestStore().Stats(c.Request.Context())
	if err != nil {
		smallRequestError(c, err)
		return
	}
	common.ApiSuccess(c, stats)
}
func ListSmallRequests(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	filter := requestcapture.SmallFilter{Limit: 25}
	for _, field := range []struct {
		name   string
		target *int64
	}{{"user_id", &filter.UserID}, {"api_key_id", &filter.APIKeyID}, {"min_repeats", &filter.MinRepeats}} {
		if value := c.Query(field.name); value != "" {
			parsed, err := strconv.ParseInt(value, 10, 64)
			if err != nil || parsed < 0 {
				common.ApiErrorMsg(c, "Invalid filter")
				return
			}
			*field.target = parsed
		}
	}
	filter.Model, filter.RequestID = c.Query("model"), c.Query("request_id")
	if len(filter.Model) > 128 || len(filter.RequestID) > 128 {
		common.ApiErrorMsg(c, "Invalid filter")
		return
	}
	for _, field := range []struct {
		name    string
		target  *int
		maximum int
	}{{"limit", &filter.Limit, 100}, {"offset", &filter.Offset, 100000}, {"status", &filter.Status, 599}} {
		if value := c.Query(field.name); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 0 || parsed > field.maximum {
				common.ApiErrorMsg(c, "Invalid page")
				return
			}
			*field.target = parsed
		}
	}
	items, err := smallRequestStore().List(c.Request.Context(), filter)
	if err != nil {
		smallRequestError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "has_more": len(items) == filter.Limit})
}
func GetSmallRequestDetail(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid record ID")
		return
	}
	action := "detail"
	if c.Query("download") == "1" {
		action = "export"
	}
	if !smallRequestProof(c, action, id, nil) {
		return
	}
	detail, err := smallRequestStore().Detail(c.Request.Context(), id)
	if err != nil {
		smallRequestError(c, err)
		return
	}
	if action == "export" {
		body, err := common.Marshal(detail)
		if err != nil {
			smallRequestError(c, err)
			return
		}
		c.Header("Content-Disposition", `attachment; filename="small-request-`+strconv.FormatInt(id, 10)+`.json"`)
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
		return
	}
	common.ApiSuccess(c, detail)
}
func ClearSmallRequests(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	body, ok := captureBody(c, 4096)
	if !ok {
		return
	}
	if !smallRequestProof(c, "clear", 0, body) {
		return
	}
	if err := smallRequestStore().Clear(c.Request.Context()); err != nil {
		smallRequestError(c, err)
		return
	}
	if recorder := service.GetSmallRequestRecorder(); recorder != nil {
		recorder.Invalidate()
	}
	common.ApiSuccess(c, gin.H{"cleared": true})
}
func RegisterSmallRequestCaptureRoutes(api *gin.RouterGroup) {
	r := api.Group("/ops-center/small", middleware.RootAuth(), middleware.DisableCache())
	r.GET("/config", GetSmallRequestConfig)
	r.PUT("/config", middleware.CriticalRateLimit(), SetSmallRequestConfig)
	r.GET("/stats", GetSmallRequestStats)
	r.GET("/records", ListSmallRequests)
	r.GET("/records/:id", middleware.CriticalRateLimit(), GetSmallRequestDetail)
	r.POST("/prepare", middleware.CriticalRateLimit(), PrepareSmallRequestAction)
	r.DELETE("/records", middleware.CriticalRateLimit(), ClearSmallRequests)
}
