package controller

import (
	"net/http"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

func GetGroups(c *gin.Context) {
	if c.Query("type") == "user" {
		names, err := model.UserGroupNames(service.SubsiteTenantID(c.Request.Context()))
		if err != nil {
			common.ApiError(c, err)
			return
		}
		common.ApiSuccess(c, names)
		return
	}
	groupNames := make([]string, 0)
	for groupName := range ratio_setting.GetGroupRatioCopy() {
		groupNames = append(groupNames, groupName)
	}
	slices.Sort(groupNames)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    groupNames,
	})
}

func GetUserGroups(c *gin.Context) {
	usableGroups := make(map[string]map[string]any)
	if c.Request != nil {
		if tenant, ok := service.SubsiteTenantFromContext(c.Request.Context()); ok {
			rows, err := service.GetSubsiteRequestGroups(c.Request.Context(), c.GetInt("id"))
			if err != nil {
				common.ApiError(c, err)
				return
			}
			for _, row := range rows {
				if !service.IsGroupPubliclyVisibleForTenant(tenant.ID, row.Route) {
					continue
				}
				display := system_setting.GetGroupDisplay(row.Route)
				label := row.DisplayName
				if label == "" {
					label = row.Route
				}
				usableGroups[row.Route] = map[string]any{
					"ratio": row.RateMultiplier, "desc": row.Description, "label": label,
					"platform": display.Platform, "order": row.SortOrder,
					"free_fast_enabled":    display.FreeFastEnabled,
					"free_fast_start_time": display.FreeFastStartTime,
					"free_fast_end_time":   display.FreeFastEndTime,
				}
			}
			common.ApiSuccess(c, usableGroups)
			return
		}
	}
	userGroup := ""
	// /api/user/groups is public, so anonymous requests have no user id and use the public groups
	userId := c.GetInt("id")
	if userId > 0 {
		c.Header("Cache-Control", "private, no-store")
		userGroup, _ = model.GetUserGroup(userId, false)
	}
	userUsableGroups := service.GetUserUsableGroups(userGroup)
	for groupName, baseRate := range ratio_setting.GetGroupRatioCopy() {
		if !service.IsGroupPubliclyVisible(groupName) {
			continue
		}
		// UserUsableGroups contains the groups that the user can use
		if desc, ok := userUsableGroups[groupName]; ok {
			display := system_setting.GetGroupDisplay(groupName)
			if display.Description != nil {
				desc = *display.Description
			}
			price := service.ResolveAccountGroupRatio(userId, 0, userGroup, groupName)
			usableGroups[groupName] = map[string]any{
				"ratio":                price.GroupRatio,
				"desc":                 desc,
				"platform":             display.Platform,
				"label":                display.Label,
				"order":                display.Order,
				"hidden":               display.Hidden,
				"free_fast_enabled":    display.FreeFastEnabled,
				"free_fast_start_time": display.FreeFastStartTime,
				"free_fast_end_time":   display.FreeFastEndTime,
			}
			if userId > 0 && price.HasSpecialRatio {
				regular := service.GetUserGroupRatio(userGroup, groupName)
				if price.GroupRatio < regular {
					usableGroups[groupName]["original_ratio"] = regular
				} else if price.GroupRatio < baseRate {
					usableGroups[groupName]["original_ratio"] = baseRate
				}
				if groupName == userGroup {
					usableGroups[groupName]["inherited"] = true
				}
			}
		}
	}
	if _, ok := userUsableGroups["auto"]; ok && service.IsGroupPubliclyVisible("auto") {
		display := system_setting.GetGroupDisplay("auto")
		desc := setting.GetUsableGroupDescription("auto")
		if display.Description != nil {
			desc = *display.Description
		}
		usableGroups["auto"] = map[string]any{
			"ratio":  "auto",
			"desc":   desc,
			"label":  display.Label,
			"order":  display.Order,
			"hidden": display.Hidden,
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    usableGroups,
	})
}
