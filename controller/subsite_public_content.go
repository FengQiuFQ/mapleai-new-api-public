package controller

import (
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// The caller supplies the existing interactive UserAuth group. Scope always
// comes from trusted ingress and is rechecked against the persisted user.
func RegisterSubsitePublicContentRoutes(user *gin.RouterGroup) {
	group := user.Group("/subsite-announcements")
	group.GET("", listSubsiteUserAnnouncements)
	group.GET("/summary", summarySubsiteUserAnnouncements)
	group.GET("/popups", popupSubsiteUserAnnouncements)
	group.GET("/item/:announcement_id", getSubsiteUserAnnouncement)
	group.POST("/:announcement_id/read", readSubsiteUserAnnouncement)
}

func subsiteUserAnnouncementRows(c *gin.Context) ([]model.SubsiteUserAnnouncement, error) {
	if tenant, ok := service.SubsiteTenantFromContext(c.Request.Context()); ok {
		return model.ListSubsiteUserAnnouncements(c.Request.Context(), tenant.ID, c.GetInt("id"), time.Now().UTC())
	}
	return []model.SubsiteUserAnnouncement{}, nil
}

func listSubsiteUserAnnouncements(c *gin.Context) {
	rows, err := subsiteUserAnnouncementRows(c)
	page, size, offset := contentPage(c)
	total := len(rows)
	start := min(offset, total)
	end := min(start+size, total)
	subsiteResult(c, gin.H{"items": rows[start:end], "total": total, "page": page, "page_size": size}, err)
}

func summarySubsiteUserAnnouncements(c *gin.Context) {
	rows, err := subsiteUserAnnouncementRows(c)
	summary := model.SubsiteAnnouncementSummary{Total: len(rows)}
	for _, row := range rows {
		if row.ReadAt == nil {
			summary.Unread++
		}
	}
	subsiteResult(c, summary, err)
}

func popupSubsiteUserAnnouncements(c *gin.Context) {
	rows, err := subsiteUserAnnouncementRows(c)
	popups := make([]model.SubsiteUserAnnouncement, 0, 5)
	for _, row := range rows {
		if row.NotifyMode == "popup" && row.ReadAt == nil {
			popups = append(popups, row)
			if len(popups) == 5 {
				break
			}
		}
	}
	subsiteResult(c, popups, err)
}

func getSubsiteUserAnnouncement(c *gin.Context) {
	id := subsiteID(c, "announcement_id")
	if id == 0 {
		return
	}
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok {
		subsiteResult(c, nil, gorm.ErrRecordNotFound)
		return
	}
	row, err := model.GetSubsiteUserAnnouncement(c.Request.Context(), tenant.ID, c.GetInt("id"), id, time.Now().UTC())
	subsiteResult(c, row, err)
}

func readSubsiteUserAnnouncement(c *gin.Context) {
	id := subsiteID(c, "announcement_id")
	if id == 0 {
		return
	}
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok {
		subsiteResult(c, nil, gorm.ErrRecordNotFound)
		return
	}
	row, err := model.MarkSubsiteAnnouncementRead(c.Request.Context(), tenant.ID, c.GetInt("id"), id, time.Now().UTC())
	subsiteResult(c, row, err)
}

func applySubsiteAnnouncements(c *gin.Context, data gin.H) bool {
	tenant, ok := service.SubsiteTenantFromContext(c.Request.Context())
	if !ok {
		return true
	}
	rows, err := model.ListVisibleSubsiteAnnouncements(c.Request.Context(), tenant.ID, time.Now().UTC())
	if err != nil {
		subsiteResult(c, nil, err)
		return false
	}
	items := make([]any, 0, len(rows))
	if tenant.ShowMainAnnouncements {
		if existing, ok := data["announcements"].([]map[string]interface{}); ok {
			for _, row := range existing {
				items = append(items, row)
			}
		}
		if existing, ok := data["announcements"].([]gin.H); ok {
			for _, row := range existing {
				items = append(items, row)
			}
		}
	}
	for _, row := range rows {
		items = append(items, gin.H{"id": row.ID, "title": row.Title, "content": row.Content, "publishDate": row.UpdatedAt.UTC().Format(time.RFC3339), "type": "default", "plain_text": true, "notify_mode": row.NotifyMode, "revision": row.Revision, "scope": "subsite"})
	}
	data["announcements"] = items
	data["announcements_enabled"] = true
	return true
}
