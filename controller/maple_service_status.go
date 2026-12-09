package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// GetMapleServiceStatus reports availability and latency for the groups the
// caller can use, over range=90m|24h|7d|30d (default 24h). The data comes
// from tenant-scoped aggregate samples, which hold no channel identity.
func GetMapleServiceStatus(c *gin.Context) {
	rangeKey := c.DefaultQuery("range", perfmetrics.DefaultServiceStatusRange)
	siteID := c.GetInt("user_subsite_id")
	groups, err := scopedPerfMetricGroups(c)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Failed to load service status"))
		return
	}
	visible := make([]string, 0, len(groups))
	for _, group := range groups {
		if service.IsGroupPubliclyVisibleForTenant(siteID, group) {
			visible = append(visible, group)
		}
	}
	status, err := perfmetrics.QueryServiceStatusForTenant(c.Request.Context(), siteID, rangeKey, visible)
	if errors.Is(err, perfmetrics.ErrInvalidServiceStatusRange) {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		common.SysError(common.LogText("failed to build service status: %s", err.Error()))
		common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to load service status"))
		return
	}
	common.ApiSuccess(c, status)
}
