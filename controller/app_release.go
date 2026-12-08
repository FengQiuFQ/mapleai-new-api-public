package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func appReleaseSlot(c *gin.Context) (string, bool) {
	c.Header("Cache-Control", "no-store")
	channel, track := c.Query("channel"), c.Query("track")
	if channel != "" && track != "" && channel != track {
		appContentError(c, model.ErrAppReleaseInput)
		return "", false
	}
	if track != "" {
		channel = track
	}
	slot, err := model.AppReleaseSlot(c.Query("platform"), channel)
	if err != nil {
		appContentError(c, err)
		return "", false
	}
	return slot, true
}

func appReleaseRoot(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	identity, ok := middleware.GetSessionAuthIdentity(c)
	_, machine := model.ParseAccessTokenSessionID(identity.SessionID)
	if !ok || machine || c.GetBool("use_access_token") || identity.SubsiteID != 0 || service.SubsiteTenantID(c.Request.Context()) != 0 || identity.UserID != c.GetInt("id") || c.GetInt("role") != common.RoleRootUser {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Root administrator browser sign-in is required"), gin.H{"code": "insufficient_permissions"})
		return false
	}
	return true
}

func GetAppReleaseConfiguration(c *gin.Context) {
	if !appReleaseRoot(c) {
		return
	}
	slot, ok := appReleaseSlot(c)
	if !ok {
		return
	}
	config, err := model.LoadAppReleaseConfig(c.Request.Context(), slot)
	if err != nil {
		appContentError(c, err)
		return
	}
	common.ApiSuccess(c, config)
}

func UpdateAppReleaseConfiguration(c *gin.Context) {
	if !appReleaseRoot(c) {
		return
	}
	slot, ok := appReleaseSlot(c)
	if !ok {
		return
	}
	var input model.AppReleaseConfig
	if !appContentDecode(c, &input, 64<<10) {
		return
	}
	config, err := model.SaveAppReleaseConfig(c.Request.Context(), slot, input)
	if err != nil {
		appContentError(c, err)
		return
	}
	common.ApiSuccess(c, config)
}

func publicAppRelease(c *gin.Context) (*model.AppReleaseConfig, bool) {
	slot, ok := appReleaseSlot(c)
	if !ok {
		return nil, false
	}
	config, err := model.LoadAppReleaseConfig(c.Request.Context(), slot)
	if err == nil && (!config.Enabled || config.Latest == nil) {
		err = model.ErrAppReleaseUnconfigured
	}
	if err != nil {
		appContentError(c, err)
		return nil, false
	}
	return config, true
}

func GetAppRelease(c *gin.Context) {
	var installed int64
	if value := c.Query("version_code"); value != "" {
		var err error
		installed, err = strconv.ParseInt(value, 10, 32)
		if err != nil || installed < 0 {
			appContentError(c, model.ErrAppReleaseInput)
			return
		}
	}
	config, ok := publicAppRelease(c)
	if !ok {
		return
	}
	common.ApiSuccess(c, gin.H{"latest": config.Latest, "min_supported_version_code": config.MinSupportedVersionCode, "force_update": installed > 0 && installed < config.MinSupportedVersionCode})
}

// GetAppReleaseManifest intentionally has no success/data envelope because the
// already shipped AppUpdateChecker consumes this exact minimal format.
func GetAppReleaseManifest(c *gin.Context) {
	config, ok := publicAppRelease(c)
	if !ok {
		return
	}
	release := config.Latest
	c.Header("X-Content-Type-Options", "nosniff")
	c.JSON(http.StatusOK, gin.H{"version": release.VersionName, "url": release.APK.URL, "notes": release.Notes, "size": release.APK.Size, "sha256": release.APK.SHA256})
}
