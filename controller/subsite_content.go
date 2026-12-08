package controller

// Adapted console contracts from kiss-kedaya/sub2api fixed reference
// 77003c18e57a67d0236a7d418f176df52feb1c98 (LGPL-3.0-or-later).

import (
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// The caller installs interactive main-site owner/platform middleware. Every
// persistence operation rechecks current database ownership and actor status.
func RegisterSubsiteContentRoutes(owner, admin *gin.RouterGroup) {
	owner.GET("/announcements", listSubsiteAnnouncements)
	owner.POST("/announcements", saveSubsiteAnnouncement)
	owner.PUT("/announcements/:announcement_id", saveSubsiteAnnouncement)
	owner.DELETE("/announcements/:announcement_id", deleteSubsiteAnnouncement)
	owner.POST("/announcements/batch", batchSubsiteAnnouncements)
	owner.GET("/announcements/:announcement_id/read-status", listSubsiteAnnouncementReadStatus)
	registerSubsiteTicketRoutes(owner, "", false)
	registerSubsiteTicketRoutes(admin, "/:id", true)
}

func registerSubsiteTicketRoutes(group *gin.RouterGroup, prefix string, platform bool) {
	group.GET(prefix+"/tickets", listSubsiteTickets(platform))
	if !platform {
		group.POST(prefix+"/tickets", createSubsiteTicket)
	}
	group.GET(prefix+"/tickets/:ticket_id", getSubsiteTicket(platform))
	group.POST(prefix+"/tickets/:ticket_id/replies", replySubsiteTicket(platform))
	group.PUT(prefix+"/tickets/:ticket_id/status", statusSubsiteTicket(platform))
	group.POST(prefix+"/tickets/batch-status", batchStatusSubsiteTickets(platform))
	group.POST(prefix+"/tickets/attachments", uploadSubsiteTicketAttachment(platform))
	group.DELETE(prefix+"/tickets/attachments/:attachment_id", deleteSubsiteTicketAttachment(platform))
	group.GET(prefix+"/tickets/:ticket_id/attachments/:attachment_id", getSubsiteTicketAttachment(platform))
}

func contentSite(c *gin.Context, platform bool) (int, int) {
	actor := c.GetInt("subsite_actor_id")
	if platform {
		return subsiteID(c, "id"), actor
	}
	return managedSubsite(c).ID, actor
}

func contentPage(c *gin.Context) (int, int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	page = max(1, min(page, 1000000))
	size = max(1, min(size, 100))
	return page, size, (page - 1) * size
}

func contentBind(c *gin.Context, input any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if c.ShouldBindJSON(input) != nil {
		subsiteResult(c, nil, model.ErrSubsiteInvalid)
		return false
	}
	return true
}

func listSubsiteAnnouncements(c *gin.Context) {
	site, actor := contentSite(c, false)
	page, size, offset := contentPage(c)
	items, total, err := model.ListSubsiteAnnouncements(c.Request.Context(), site, actor, offset, size, c.Query("status"), c.Query("search"))
	subsiteResult(c, gin.H{"items": items, "total": total, "page": page, "page_size": size}, err)
}

func saveSubsiteAnnouncement(c *gin.Context) {
	site, actor := contentSite(c, false)
	var input model.SubsiteAnnouncement
	if !contentBind(c, &input) {
		return
	}
	id := 0
	if c.Param("announcement_id") != "" {
		id = subsiteID(c, "announcement_id")
		if id == 0 {
			return
		}
	}
	row, err := model.SaveSubsiteAnnouncement(c.Request.Context(), site, actor, id, input.Revision, input)
	subsiteResult(c, row, err)
}

func listSubsiteAnnouncementReadStatus(c *gin.Context) {
	site, actor := contentSite(c, false)
	id := subsiteID(c, "announcement_id")
	if id == 0 {
		return
	}
	page, size, offset := contentPage(c)
	rows, total, err := model.ListSubsiteAnnouncementReadStatus(c.Request.Context(), site, actor, id, offset, size, c.Query("search"), time.Now().UTC())
	subsiteResult(c, gin.H{"items": rows, "total": total, "page": page, "page_size": size}, err)
}

func deleteSubsiteAnnouncement(c *gin.Context) {
	site, actor := contentSite(c, false)
	id := subsiteID(c, "announcement_id")
	if id == 0 {
		return
	}
	var input struct {
		Revision int64 `json:"revision"`
	}
	if !contentBind(c, &input) {
		return
	}
	err := model.BatchSubsiteAnnouncements(c.Request.Context(), site, actor, []model.SubsiteContentVersion{{ID: id, Revision: input.Revision}}, "delete")
	subsiteResult(c, nil, err)
}

func batchSubsiteAnnouncements(c *gin.Context) {
	site, actor := contentSite(c, false)
	var input struct {
		Items     []model.SubsiteContentVersion `json:"items"`
		Operation string                        `json:"operation"`
	}
	if !contentBind(c, &input) {
		return
	}
	subsiteResult(c, nil, model.BatchSubsiteAnnouncements(c.Request.Context(), site, actor, input.Items, input.Operation))
}

func listSubsiteTickets(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		page, size, offset := contentPage(c)
		items, total, err := model.ListSubsiteTickets(c.Request.Context(), site, actor, platform, offset, size, c.Query("status"))
		subsiteResult(c, gin.H{"items": items, "total": total, "page": page, "page_size": size}, err)
	}
}

func getSubsiteTicket(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		ticket := subsiteID(c, "ticket_id")
		if ticket == 0 {
			return
		}
		before, _ := strconv.Atoi(c.Query("before"))
		if before < 0 {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
		row, err := model.GetSubsiteTicket(c.Request.Context(), site, actor, ticket, before, platform)
		subsiteResult(c, row, err)
	}
}

func createSubsiteTicket(c *gin.Context) {
	site, actor := contentSite(c, false)
	var input struct {
		Subject       string `json:"subject"`
		Content       string `json:"content"`
		Priority      string `json:"priority"`
		AttachmentIDs []int  `json:"attachment_ids"`
	}
	if !contentBind(c, &input) {
		return
	}
	row, err := model.CreateSubsiteTicket(c.Request.Context(), site, actor, input.Subject, input.Content, input.Priority, input.AttachmentIDs)
	subsiteResult(c, row, err)
}

func replySubsiteTicket(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		ticket := subsiteID(c, "ticket_id")
		if ticket == 0 {
			return
		}
		var input struct {
			Revision      int64  `json:"revision"`
			Content       string `json:"content"`
			AttachmentIDs []int  `json:"attachment_ids"`
		}
		if !contentBind(c, &input) {
			return
		}
		row, err := model.ReplySubsiteTicket(c.Request.Context(), site, actor, ticket, platform, input.Revision, input.Content, input.AttachmentIDs)
		subsiteResult(c, row, err)
	}
}

func statusSubsiteTicket(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		ticket := subsiteID(c, "ticket_id")
		if ticket == 0 {
			return
		}
		var input struct {
			Revision int64  `json:"revision"`
			Status   string `json:"status"`
		}
		if !contentBind(c, &input) {
			return
		}
		subsiteResult(c, nil, model.BatchSubsiteTicketStatus(c.Request.Context(), site, actor, platform, []model.SubsiteContentVersion{{ID: ticket, Revision: input.Revision}}, input.Status))
	}
}

func batchStatusSubsiteTickets(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		var input struct {
			Items  []model.SubsiteContentVersion `json:"items"`
			Status string                        `json:"status"`
		}
		if !contentBind(c, &input) {
			return
		}
		subsiteResult(c, nil, model.BatchSubsiteTicketStatus(c.Request.Context(), site, actor, platform, input.Items, input.Status))
	}
}

func uploadSubsiteTicketAttachment(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, model.SubsiteTicketMaxAttachmentBytes+(64<<10))
		if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
		defer c.Request.MultipartForm.RemoveAll()
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, model.SubsiteTicketMaxAttachmentBytes+1))
		if err != nil {
			subsiteResult(c, nil, model.ErrSubsiteInvalid)
			return
		}
		row, err := model.UploadSubsiteTicketAttachment(c.Request.Context(), site, actor, platform, header.Filename, raw)
		subsiteResult(c, row, err)
	}
}

func deleteSubsiteTicketAttachment(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		id := subsiteID(c, "attachment_id")
		if id == 0 {
			return
		}
		subsiteResult(c, nil, model.DeletePendingSubsiteTicketAttachment(c.Request.Context(), site, actor, id, platform))
	}
}

func getSubsiteTicketAttachment(platform bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		site, actor := contentSite(c, platform)
		if site == 0 {
			return
		}
		ticket := subsiteID(c, "ticket_id")
		if ticket == 0 {
			return
		}
		id := subsiteID(c, "attachment_id")
		if id == 0 {
			return
		}
		row, err := model.GetSubsiteTicketAttachment(c.Request.Context(), site, actor, ticket, id, platform)
		if err != nil {
			subsiteResult(c, nil, err)
			return
		}
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
		c.Header("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": row.FileName}))
		c.Data(http.StatusOK, row.ContentType, row.Data)
	}
}
