package controller

import (
	"bytes"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

func registerSubsiteUsageRoutes(owner *gin.RouterGroup) {
	owner.GET("/usage", listSubsiteUsage)
	owner.GET("/usage/stats", summarizeSubsiteUsage)
	owner.GET("/usage/dashboard/:dimension", breakdownSubsiteUsage)
	owner.POST("/usage/export", exportSubsiteUsage)
}

func subsiteUsageFilter(c *gin.Context) (model.SubsiteUsageFilter, bool) {
	f := model.SubsiteUsageFilter{End: time.Now().Unix(), Model: c.Query("model_name"), Group: c.Query("group"), RequestID: c.Query("request_id")}
	f.Start = f.End - 7*86400
	for key, target := range map[string]*int64{"start_timestamp": &f.Start, "end_timestamp": &f.End} {
		if raw := c.Query(key); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				subsiteResult(c, nil, model.ErrSubsiteInvalid)
				return f, false
			}
			*target = n
		}
	}
	for key, target := range map[string]*int{"user_id": &f.UserID, "token_id": &f.TokenID} {
		if raw := c.Query(key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				subsiteResult(c, nil, model.ErrSubsiteInvalid)
				return f, false
			}
			*target = n
		}
	}
	if !f.Valid() {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return f, false
	}
	return f, true
}
func listSubsiteUsage(c *gin.Context) {
	f, ok := subsiteUsageFilter(c)
	if !ok {
		return
	}
	page, size, offset := contentPage(c)
	rows, total, err := model.ListSubsiteUsage(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), f, offset, size)
	subsiteResult(c, gin.H{"items": rows, "total": total, "page": page, "page_size": size}, err)
}
func summarizeSubsiteUsage(c *gin.Context) {
	f, ok := subsiteUsageFilter(c)
	if !ok {
		return
	}
	row, err := model.GetSubsiteUsageSummary(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), f)
	subsiteResult(c, row, err)
}
func breakdownSubsiteUsage(c *gin.Context) {
	f, ok := subsiteUsageFilter(c)
	if !ok {
		return
	}
	dimension := c.Param("dimension")
	if dimension == "user-breakdown" {
		dimension = "users"
	}
	rows, err := model.GetSubsiteUsageBreakdown(c.Request.Context(), managedSubsite(c).ID, c.GetInt("subsite_actor_id"), f, dimension)
	subsiteResult(c, rows, err)
}

func subsiteCSVCell(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}

func exportSubsiteUsage(c *gin.Context) {
	var f model.SubsiteUsageFilter
	if !subsiteBind(c, &f) {
		return
	}
	if !f.Valid() {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return
	}
	site := managedSubsite(c)
	if !requireSubsiteProof(c, site.ID, "usage_export", 0, 0, f) {
		return
	}
	rows, total, err := model.ListSubsiteUsage(c.Request.Context(), site.ID, c.GetInt("subsite_actor_id"), f, 0, 10001)
	if err != nil {
		subsiteResult(c, nil, err)
		return
	}
	if total > 10000 {
		commonExportLimit(c)
		return
	}
	var output bytes.Buffer
	output.WriteString("\xef\xbb\xbf")
	writer := csv.NewWriter(&output)
	_ = writer.Write([]string{"Timestamp (UTC)", "User ID", "Username", "Model", "Group", "Key name", "Quota", "Input tokens", "Output tokens", "Seconds", "Streaming", "Request ID"})
	for _, row := range rows {
		_ = writer.Write([]string{time.Unix(row.CreatedAt, 0).UTC().Format(time.RFC3339), strconv.Itoa(row.UserID), subsiteCSVCell(row.Username), subsiteCSVCell(row.Model), subsiteCSVCell(row.Group), subsiteCSVCell(row.TokenName), strconv.Itoa(row.Quota), strconv.Itoa(row.PromptTokens), strconv.Itoa(row.CompletionTokens), strconv.Itoa(row.UseTime), strconv.FormatBool(row.IsStream), subsiteCSVCell(row.RequestID)})
	}
	writer.Flush()
	if writer.Error() != nil {
		subsiteResult(c, nil, writer.Error())
		return
	}
	c.Header("Content-Disposition", `attachment; filename="subsite-usage.csv"`)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, "text/csv; charset=utf-8", output.Bytes())
}
func commonExportLimit(c *gin.Context) {
	c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Export contains more than 10,000 rows. Narrow the filters and try again."})
}
