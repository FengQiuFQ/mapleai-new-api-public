package controller

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

func usablePerfMetricGroups(c *gin.Context) []string {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	usableGroups := service.GetUserUsableGroups(userGroup)
	// A non-nil empty list restricts the metrics query to zero groups.
	groups := make([]string, 0, len(usableGroups))
	for group := range usableGroups {
		if group == "auto" || ratio_setting.ContainsGroupRatio(group) {
			groups = append(groups, group)
		}
	}
	return groups
}

func scopedPerfMetricGroups(c *gin.Context) ([]string, error) {
	siteID := c.GetInt("user_subsite_id")
	if siteID == 0 {
		return usablePerfMetricGroups(c), nil
	}
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok || tenant.ID != siteID {
		return nil, errors.New("tenant scope mismatch")
	}
	configs, err := model.ListSubsiteGroups(c.Request.Context(), siteID)
	if err != nil {
		return nil, err
	}
	groups := []string{}
	for _, config := range configs {
		if !config.Enabled || (!tenant.ShowSelfOperatedMonitor && strings.HasPrefix(config.Route, fmt.Sprintf("s%d:ch-", siteID))) {
			continue
		}
		if service.IsRequestSelectableGroup(c, c.GetString("user_group"), config.Route) {
			groups = append(groups, config.Route)
		}
	}
	return groups, nil
}

func GetPerfMetricsSummary(c *gin.Context) {
	groups, err := scopedPerfMetricGroups(c)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Failed to load performance metrics"))
		return
	}
	getPerfMetricsSummary(c, groups)
}

func GetDashboardPerfMetricsSummary(c *gin.Context) {
	if c.GetInt("user_subsite_id") != 0 {
		GetPerfMetricsSummary(c)
		return
	}
	getPerfMetricsSummary(c, append(lo.Keys(ratio_setting.GetGroupRatioCopy()), "auto"))
}

func getPerfMetricsSummary(c *gin.Context, groups []string) {
	hours := 24
	if rawHours := c.Query("hours"); rawHours != "" {
		if parsed, err := strconv.Atoi(rawHours); err == nil {
			hours = parsed
		}
	}

	recentModels := c.QueryArray("recent_model")
	if len(recentModels) > perfmetrics.MaxRecentModels {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	result, err := perfmetrics.QuerySummaryAllForTenant(c.GetInt("user_subsite_id"), hours, groups, recentModels...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}

func GetPerfMetrics(c *gin.Context) {
	modelName := c.Query("model")
	if modelName == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "model is required",
		})
		return
	}

	hours := 24
	if rawHours := c.Query("hours"); rawHours != "" {
		if parsed, err := strconv.Atoi(rawHours); err == nil {
			hours = parsed
		}
	}

	groups, err := scopedPerfMetricGroups(c)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Failed to load performance metrics"))
		return
	}
	result, err := perfmetrics.Query(perfmetrics.QueryParams{
		SubsiteID:     c.GetInt("user_subsite_id"),
		Model:         modelName,
		Group:         c.Query("group"),
		Hours:         hours,
		AllowedGroups: groups,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    result,
	})
}
