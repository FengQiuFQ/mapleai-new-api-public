package controller

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func opsCenterRequestContext(c *gin.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.Request.Context(), 15*time.Second)
}

func opsCenterFilter(c *gin.Context) (model.OpsIncidentFilter, bool) {
	end := common.GetTimestamp()
	start := end - 86400
	if value := c.Query("start_time"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid time range")
			return model.OpsIncidentFilter{}, false
		}
		start = parsed
	}
	if value := c.Query("end_time"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid time range")
			return model.OpsIncidentFilter{}, false
		}
		end = parsed
	}
	if start <= 0 || end < start || end-start > 31*86400 {
		common.ApiErrorMsg(c, "Invalid time range")
		return model.OpsIncidentFilter{}, false
	}
	filter := model.OpsIncidentFilter{StartTime: start, EndTime: end, RequestID: strings.TrimSpace(c.Query("request_id")), ModelName: strings.TrimSpace(c.Query("model"))}
	if len(filter.RequestID) > 128 || len(filter.ModelName) > 128 {
		common.ApiErrorMsg(c, "Invalid filter")
		return model.OpsIncidentFilter{}, false
	}
	if value := c.Query("resolved"); value != "" {
		resolved, err := strconv.ParseBool(value)
		if err != nil {
			common.ApiErrorMsg(c, "Invalid filter")
			return model.OpsIncidentFilter{}, false
		}
		filter.Resolved = &resolved
	}
	filter.Category = c.Query("category")
	switch filter.Category {
	case "", "upstream", "internal", "client_request", "client_disconnect", "rate_limit", "unknown":
	default:
		common.ApiErrorMsg(c, "Invalid filter")
		return model.OpsIncidentFilter{}, false
	}
	return filter, true
}

func GetOpsCenterSnapshot(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	filter, ok := opsCenterFilter(c)
	if !ok {
		return
	}
	ctx, cancel := opsCenterRequestContext(c)
	defer cancel()
	snapshot, err := service.GetOpsCenterSnapshot(ctx, filter)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, snapshot)
}

func ListOpsIncidents(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	filter, ok := opsCenterFilter(c)
	if !ok {
		return
	}
	page, size := 1, 25
	if value := c.Query("page"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 1000 {
			common.ApiErrorMsg(c, "Invalid page")
			return
		}
		page = parsed
	}
	if value := c.Query("page_size"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 100 {
			common.ApiErrorMsg(c, "Invalid page size")
			return
		}
		size = parsed
	}
	ctx, cancel := opsCenterRequestContext(c)
	defer cancel()
	items, total, err := model.ListOpsIncidents(ctx, filter, (page-1)*size, size)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"items": items, "total": total, "page": page, "page_size": size})
}

func GetOpsIncidentDetail(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid ID")
		return
	}
	ctx, cancel := opsCenterRequestContext(c)
	defer cancel()
	detail, err := service.GetOpsIncidentDetail(ctx, id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Not found"})
			return
		}
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, detail)
}

func SetOpsIncidentResolution(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Resolved *bool `json:"resolved"`
		Revision int64 `json:"revision"`
	}
	if err != nil || id <= 0 || c.ShouldBindJSON(&request) != nil || request.Resolved == nil || request.Revision < 1 {
		common.ApiErrorMsg(c, "Invalid request")
		return
	}
	ctx, cancel := opsCenterRequestContext(c)
	defer cancel()
	incident, err := model.SetOpsIncidentResolution(ctx, id, request.Revision, *request.Resolved, c.GetInt("id"))
	if err != nil {
		switch {
		case errors.Is(err, model.ErrOpsIncidentChanged):
			c.JSON(http.StatusConflict, gin.H{"success": false, "message": "This record changed. Refresh and try again."})
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Not found"})
		default:
			common.ApiError(c, err)
		}
		return
	}
	common.ApiSuccess(c, incident)
}

func GetOpsCenterSettings(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	days, err := service.OpsCenterRetentionDays()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"retention_days": days})
}

func UpdateOpsCenterSettings(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	var request struct {
		Days *int `json:"retention_days"`
	}
	if c.ShouldBindJSON(&request) != nil || request.Days == nil || *request.Days < 0 || *request.Days > 365 {
		common.ApiErrorMsg(c, "Invalid retention days")
		return
	}
	if err := model.UpdateOptionsBulk(map[string]string{service.OpsCenterRetentionOption: strconv.Itoa(*request.Days)}); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"retention_days": *request.Days})
}

func RegisterOpsCenterRoutes(api *gin.RouterGroup) {
	routes := api.Group("/ops-center", middleware.RootAuth(), middleware.DisableCache())
	routes.GET("/snapshot", GetOpsCenterSnapshot)
	routes.GET("/incidents", ListOpsIncidents)
	routes.GET("/incidents/:id", GetOpsIncidentDetail)
	routes.PUT("/incidents/:id/resolution", SetOpsIncidentResolution)
	routes.GET("/settings", GetOpsCenterSettings)
	routes.PUT("/settings", middleware.CriticalRateLimit(), UpdateOpsCenterSettings)
}
