package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func channelQualityError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrChannelQualityChanged):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "The quality plan changed or is running; refresh before retrying"})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Quality plan or channel was not found"})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Quality plan configuration or storage operation failed"})
	}
}

func ListChannelQualityPlans(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	plans, err := model.ListChannelQualityPlans(c.Request.Context())
	if err != nil {
		channelQualityError(c, err)
		return
	}
	common.ApiSuccess(c, plans)
}

func SaveChannelQualityPlan(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	var request struct {
		ID              int64  `json:"id"`
		ChannelID       int    `json:"channel_id"`
		Name            string `json:"name"`
		Model           string `json:"model"`
		Enabled         bool   `json:"enabled"`
		IntervalMinutes int    `json:"interval_minutes"`
		ConfigJSON      string `json:"config_json"`
		Revision        int64  `json:"revision"`
		ShareCredential bool   `json:"share_credential"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&request) != nil || !request.ShareCredential {
		common.ApiErrorMsg(c, "Confirm the audit service may receive the selected channel's API key")
		return
	}
	plan := &model.ChannelQualityPlan{ID: request.ID, ChannelID: request.ChannelID, Name: request.Name, Model: request.Model, Enabled: request.Enabled, IntervalMinutes: request.IntervalMinutes, ConfigJSON: request.ConfigJSON, Revision: request.Revision}
	if err := model.SaveChannelQualityPlan(c.Request.Context(), plan); err != nil {
		channelQualityError(c, err)
		return
	}
	common.ApiSuccess(c, plan)
}

func RunChannelQualityPlanNow(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var request struct {
		Revision int64 `json:"revision"`
	}
	if err != nil || id <= 0 || c.ShouldBindJSON(&request) != nil || request.Revision <= 0 {
		common.ApiErrorMsg(c, "Invalid quality plan")
		return
	}
	if err := model.RunChannelQualityPlanNow(c.Request.Context(), id, request.Revision); err != nil {
		channelQualityError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"scheduled": true})
}

func DeleteChannelQualityPlan(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	revision, revisionErr := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revisionErr != nil || id <= 0 || revision <= 0 {
		common.ApiErrorMsg(c, "Invalid quality plan")
		return
	}
	if err := model.DeleteChannelQualityPlan(c.Request.Context(), id, revision); err != nil {
		channelQualityError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"deleted": true})
}

func ListChannelQualityResults(c *gin.Context) {
	if !requireCaptureRoot(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "Invalid quality plan")
		return
	}
	var results []model.ChannelQualityResult
	if err := model.DB.WithContext(c.Request.Context()).Where("plan_id = ?", id).Order("id DESC").Limit(100).Find(&results).Error; err != nil {
		channelQualityError(c, err)
		return
	}
	common.ApiSuccess(c, results)
}

func RegisterChannelQualityRoutes(api *gin.RouterGroup) {
	r := api.Group("/ops-center/quality", middleware.RootAuth(), middleware.DisableCache())
	r.GET("/plans", ListChannelQualityPlans)
	r.POST("/plans", middleware.CriticalRateLimit(), SaveChannelQualityPlan)
	r.POST("/plans/:id/run", middleware.CriticalRateLimit(), RunChannelQualityPlanNow)
	r.DELETE("/plans/:id", middleware.CriticalRateLimit(), DeleteChannelQualityPlan)
	r.GET("/plans/:id/results", ListChannelQualityResults)
}
