package controller

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

type groupCatalogRow struct {
	Value string `json:"value"`
	system_setting.GroupDisplay
	Selectable         bool   `json:"selectable"`
	DefaultDescription string `json:"default_description,omitempty"`
	mediaFields        map[string]bool
}

func (row *groupCatalogRow) UnmarshalJSON(data []byte) error {
	type plain groupCatalogRow
	var value plain
	if err := common.Unmarshal(data, &value); err != nil {
		return err
	}
	var fields map[string]common.RawMessage
	if err := common.Unmarshal(data, &fields); err != nil {
		return err
	}
	value.mediaFields = make(map[string]bool)
	for _, key := range []string{"image_rate_independent", "image_rate_multiplier", "video_rate_independent", "video_rate_multiplier"} {
		if raw, ok := fields[key]; ok {
			if (key == "image_rate_independent" || key == "video_rate_independent") && string(raw) == "null" {
				return fmt.Errorf("media independent flag must be boolean")
			}
			value.mediaFields[key] = true
		}
	}
	*row = groupCatalogRow(value)
	return nil
}

type groupCatalogDocument struct {
	Revision string            `json:"revision"`
	Groups   []groupCatalogRow `json:"groups"`
}

var groupCatalogWriteMutex sync.Mutex

func currentGroupCatalog() groupCatalogDocument {
	names := make([]string, 0)
	for name := range ratio_setting.GetGroupRatioCopy() {
		names = append(names, name)
	}
	usable := setting.GetUserUsableGroupsCopy()
	if _, ok := usable["auto"]; ok && !slices.Contains(names, "auto") {
		names = append(names, "auto")
	}
	slices.Sort(names)
	rows := make([]groupCatalogRow, 0, len(names))
	for _, name := range names {
		description, selectable := usable[name]
		display := system_setting.GetGroupDisplay(name)
		if display.Platform == "" {
			display.Platform = "other"
		}
		rows = append(rows, groupCatalogRow{Value: name, GroupDisplay: display, Selectable: selectable, DefaultDescription: description})
	}
	encoded, _ := common.Marshal(rows)
	return groupCatalogDocument{Revision: fmt.Sprintf("%x", sha256.Sum256(encoded)), Groups: rows}
}

func GetGroupCatalog(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": currentGroupCatalog()})
}

func UpdateGroupCatalog(c *gin.Context) {
	var request groupCatalogDocument
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid group display settings"})
		return
	}
	groupCatalogWriteMutex.Lock()
	defer groupCatalogWriteMutex.Unlock()
	current := currentGroupCatalog()
	if request.Revision != current.Revision {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "Group display settings changed. Reload before saving."})
		return
	}
	known := make(map[string]bool, len(current.Groups))
	previous := make(map[string]system_setting.GroupDisplay, len(current.Groups))
	for _, row := range current.Groups {
		known[row.Value] = true
		previous[row.Value] = row.GroupDisplay
	}
	entries := make(map[string]system_setting.GroupDisplay, len(request.Groups))
	platforms := []string{"anthropic", "openai", "gemini", "deepseek", "zhipu", "kimi", "qwen", "minimax", "grok", "other"}
	valid := len(request.Groups) == len(current.Groups)
	for _, row := range request.Groups {
		old := previous[row.Value]
		if !row.mediaFields["image_rate_independent"] {
			row.ImageRateIndependent = old.ImageRateIndependent
		}
		if !row.mediaFields["image_rate_multiplier"] {
			row.ImageRateMultiplier = old.ImageRateMultiplier
		}
		if !row.mediaFields["video_rate_independent"] {
			row.VideoRateIndependent = old.VideoRateIndependent
		}
		if !row.mediaFields["video_rate_multiplier"] {
			row.VideoRateMultiplier = old.VideoRateMultiplier
		}
		row.Label = strings.TrimSpace(row.Label)
		_, duplicate := entries[row.Value]
		if !known[row.Value] || duplicate || !slices.Contains(platforms, row.Platform) || row.Order < 0 || row.Order > 100000 ||
			row.Label == "" || utf8.RuneCountInString(row.Label) > 80 || strings.ContainsFunc(row.Label, unicode.IsControl) {
			valid = false
			break
		}
		if _, leaks := service.MapleDetectLeak([]byte(row.Label), false); leaks {
			valid = false
			break
		}
		if row.Description != nil {
			if strings.ContainsFunc(*row.Description, func(r rune) bool {
				return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
			}) {
				valid = false
				break
			}
			if _, leaks := service.MapleDetectLeak([]byte(*row.Description), false); leaks {
				valid = false
				break
			}
		}
		if err := system_setting.ValidateGroupDisplayRates(row.GroupDisplay); err != nil {
			valid = false
			break
		}
		entries[row.Value] = row.GroupDisplay
	}
	if !valid {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid group display settings"})
		return
	}
	encoded, err := common.Marshal(entries)
	if err == nil {
		err = model.UpdateOptionsBulk(map[string]string{"group_catalog.entries": string(encoded)})
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "Could not save group display settings"})
		return
	}
	model.RecordAuditLog(c, model.AuditLog{Category: model.AuditCategoryOperation, Action: "group_catalog.update", Success: true,
		Content: "Group display settings updated"})
	c.JSON(http.StatusOK, gin.H{"success": true, "data": currentGroupCatalog()})
}
