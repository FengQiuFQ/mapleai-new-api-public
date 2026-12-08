package controller

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func PatchTokenFields(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10))
	var fields map[string]json.RawMessage
	if err != nil || common.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	for name, value := range fields {
		switch name {
		case "group", "status", "remain_quota", "unlimited_quota", "expired_time", "allow_ips", "quota_5h", "quota_1d", "quota_7d":
		default:
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
	}
	var patch model.TokenFieldPatch
	if common.Unmarshal(raw, &patch) != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if patch.RemainQuota != nil && (*patch.RemainQuota < 0 || *patch.RemainQuota > maxTokenQuota()) {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if patch.Group != nil {
		*patch.Group = strings.TrimSpace(*patch.Group)
		group, err := getTokenRequestUserGroup(c)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if *patch.Group != "" && *patch.Group != "auto" && !service.IsRequestSelectableGroup(c, group, *patch.Group) {
			common.ApiErrorT(c, "Invalid parameters")
			return
		}
		if !validateSubsiteTokenGroups(c, &model.Token{Group: *patch.Group}) {
			return
		}
	}
	token, err := model.PatchPersonalToken(c.Request.Context(), id, c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()), patch)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	params := tokenAuditParams(c)
	params["id"], params["name"] = token.Id, token.Name
	changed := make([]string, 0, len(fields))
	for _, name := range []string{"group", "status", "remain_quota", "unlimited_quota", "expired_time", "allow_ips", "quota_5h", "quota_1d", "quota_7d"} {
		if _, ok := fields[name]; ok {
			changed = append(changed, name)
		}
	}
	params["changed_fields"] = changed
	common.SetContextKey(c, constant.ContextKeyTokenAuditSucceeded, true)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": buildMaskedTokenResponse(token)})
}

func GetTokenUsage24h(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	asOf := common.GetTimestamp()
	rows, err := model.GetPersonalTokenUsage24h(c.Request.Context(), c.GetInt("id"), service.SubsiteTenantID(c.Request.Context()), asOf)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"as_of": asOf, "window_start": asOf - 86400, "window_end": asOf, "source": "stored_consumption_logs", "items": rows,
	}})
}
