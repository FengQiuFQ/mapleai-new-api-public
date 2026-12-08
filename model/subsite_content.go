package model

// Subsite content workflows adapted from kiss-kedaya/sub2api, fixed commit
// 77003c18e57a67d0236a7d418f176df52feb1c98 (LGPL-3.0-or-later).
// Reference: subsite_console.go and ticket_attachment.go. The GORM persistence,
// transactional authorization, revisions and bounded pagination are MapleAI adaptations.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
	"gorm.io/gorm"
)

const (
	SubsiteTicketMaxAttachmentBytes    = 5 << 20
	SubsiteTicketMaxAttachments        = 4
	SubsiteTicketMaxPendingAttachments = 30
)

type SubsiteAnnouncement struct {
	ID         int                          `json:"id"`
	SubsiteID  int                          `json:"subsite_id" gorm:"index;not null"`
	Revision   int64                        `json:"revision" gorm:"not null"`
	Title      string                       `json:"title" gorm:"type:varchar(200);not null"`
	Content    string                       `json:"content" gorm:"type:text;not null"`
	Status     string                       `json:"status" gorm:"type:varchar(16);index;not null"`
	NotifyMode string                       `json:"notify_mode" gorm:"type:varchar(16);not null"`
	Targeting  SubsiteAnnouncementTargeting `json:"targeting" gorm:"serializer:json;type:text"`
	StartsAt   *time.Time                   `json:"starts_at,omitempty"`
	EndsAt     *time.Time                   `json:"ends_at,omitempty"`
	CreatedAt  time.Time                    `json:"created_at"`
	UpdatedAt  time.Time                    `json:"updated_at"`
}

type SubsiteSupportTicket struct {
	ID            int       `json:"id"`
	SubsiteID     int       `json:"subsite_id" gorm:"index;not null"`
	OwnerUserID   int       `json:"owner_user_id" gorm:"index;uniqueIndex:ux_subsite_ticket_owner_day,priority:1;not null"`
	CreatedDay    string    `json:"-" gorm:"type:varchar(10);uniqueIndex:ux_subsite_ticket_owner_day,priority:2;not null"`
	Revision      int64     `json:"revision" gorm:"not null"`
	Subject       string    `json:"subject" gorm:"type:varchar(200);not null"`
	Priority      string    `json:"priority" gorm:"type:varchar(16);not null"`
	Status        string    `json:"status" gorm:"type:varchar(16);index;not null"`
	LastMessageAt time.Time `json:"last_message_at" gorm:"index"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SubsiteTicketMessage struct {
	ID          int                       `json:"id"`
	TicketID    int                       `json:"ticket_id" gorm:"index;not null"`
	SubsiteID   int                       `json:"subsite_id" gorm:"index;not null"`
	AuthorID    int                       `json:"author_id" gorm:"not null"`
	AuthorRole  string                    `json:"author_role" gorm:"type:varchar(16);not null"`
	Content     string                    `json:"content" gorm:"type:text;not null"`
	Attachments []SubsiteTicketAttachment `json:"attachments" gorm:"-"`
	CreatedAt   time.Time                 `json:"created_at"`
}

type SubsiteTicketAttachment struct {
	ID          int       `json:"id"`
	SubsiteID   int       `json:"-" gorm:"index;not null"`
	UploaderID  int       `json:"-" gorm:"index;not null"`
	TicketID    int       `json:"ticket_id" gorm:"index;not null;default:0"`
	MessageID   int       `json:"message_id" gorm:"index;not null;default:0"`
	FileName    string    `json:"file_name" gorm:"type:varchar(120);not null"`
	ContentType string    `json:"content_type" gorm:"type:varchar(32);not null"`
	SizeBytes   int       `json:"size_bytes"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	SHA256      string    `json:"-" gorm:"type:varchar(64);not null"`
	Data        []byte    `json:"-"`
	CreatedAt   time.Time `json:"created_at" gorm:"index"`
}

type SubsiteTicketDetail struct {
	Ticket   SubsiteSupportTicket   `json:"ticket"`
	Messages []SubsiteTicketMessage `json:"messages"`
	HasMore  bool                   `json:"has_more"`
}

func SubsiteContentMigrationModels() []any {
	return []any{&SubsiteAnnouncement{}, &SubsiteAnnouncementRead{}, &SubsiteSupportTicket{}, &SubsiteTicketMessage{}, &SubsiteTicketAttachment{}}
}

func subsitePlainContent(value string, limit int, allowEmpty bool) (string, error) {
	if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return "", ErrSubsiteInvalid
	}
	value = strings.TrimSpace(value)
	if (!allowEmpty && value == "") || utf8.RuneCountInString(value) > limit {
		return "", ErrSubsiteInvalid
	}
	return value, nil
}

func validAnnouncement(row *SubsiteAnnouncement) error {
	var err error
	if row.Title, err = subsitePlainContent(row.Title, 200, false); err != nil {
		return err
	}
	if row.Content, err = subsitePlainContent(row.Content, 10000, false); err != nil {
		return err
	}
	if !slices.Contains([]string{"draft", "active", "archived"}, row.Status) || !slices.Contains([]string{"silent", "popup"}, row.NotifyMode) {
		return ErrSubsiteInvalid
	}
	if row.StartsAt != nil && row.EndsAt != nil && !row.StartsAt.Before(*row.EndsAt) {
		return ErrSubsiteInvalid
	}
	if err := row.Targeting.normalize(); err != nil {
		return err
	}
	return nil
}

func ListSubsiteAnnouncements(ctx context.Context, siteID, actorID, offset, limit int, status, search string) ([]SubsiteAnnouncement, int64, error) {
	rows := []SubsiteAnnouncement{}
	var total int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, false); err != nil {
			return err
		}
		query := tx.Model(&SubsiteAnnouncement{}).Where("subsite_id = ?", siteID)
		if status != "" {
			query = query.Where("status = ?", status)
		}
		if search != "" {
			query = query.Where("title LIKE ?", "%"+search+"%")
		}
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order("id desc").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&rows).Error
	})
	return rows, total, err
}

func SaveSubsiteAnnouncement(ctx context.Context, siteID, actorID, id int, revision int64, input SubsiteAnnouncement) (*SubsiteAnnouncement, error) {
	if err := validAnnouncement(&input); err != nil {
		return nil, err
	}
	var row SubsiteAnnouncement
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		if err := validateSubsiteAnnouncementGroups(tx, siteID, input.Targeting); err != nil {
			return err
		}
		if id == 0 {
			row = SubsiteAnnouncement{SubsiteID: siteID, Revision: 1, Title: input.Title, Content: input.Content, Status: input.Status, NotifyMode: input.NotifyMode, Targeting: input.Targeting, StartsAt: input.StartsAt, EndsAt: input.EndsAt}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		} else {
			if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", id, siteID).First(&row).Error; err != nil {
				return err
			}
			if revision != row.Revision {
				return ErrSubsiteConflict
			}
			row.Title, row.Content, row.Status, row.NotifyMode = input.Title, input.Content, input.Status, input.NotifyMode
			row.StartsAt, row.EndsAt, row.Revision = input.StartsAt, input.EndsAt, row.Revision+1
			row.Targeting = input.Targeting
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.announcement.save", "announcement", fmt.Sprint(row.ID), "Announcement saved")
	})
	return &row, err
}

type SubsiteContentVersion struct {
	ID       int   `json:"id"`
	Revision int64 `json:"revision"`
}

func contentVersionsValid(items []SubsiteContentVersion) bool {
	if len(items) < 1 || len(items) > 100 {
		return false
	}
	seen := map[int]bool{}
	for _, item := range items {
		if item.ID <= 0 || item.Revision <= 0 || seen[item.ID] {
			return false
		}
		seen[item.ID] = true
	}
	return true
}

func BatchSubsiteAnnouncements(ctx context.Context, siteID, actorID int, items []SubsiteContentVersion, operation string) error {
	if !contentVersionsValid(items) || !slices.Contains([]string{"draft", "active", "archived", "delete"}, operation) {
		return ErrSubsiteInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, false, true); err != nil {
			return err
		}
		for _, item := range items {
			var row SubsiteAnnouncement
			if err := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", item.ID, siteID).First(&row).Error; err != nil {
				return err
			}
			if row.Revision != item.Revision {
				return ErrSubsiteConflict
			}
			if operation == "delete" {
				if err := tx.Where("subsite_id = ? AND announcement_id = ?", siteID, row.ID).Delete(&SubsiteAnnouncementRead{}).Error; err != nil {
					return err
				}
				if err := tx.Delete(&row).Error; err != nil {
					return err
				}
			} else {
				if err := tx.Model(&row).Updates(map[string]any{"status": operation, "revision": row.Revision + 1}).Error; err != nil {
					return err
				}
			}
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.announcement.batch", "subsite", fmt.Sprint(siteID), operation)
	})
}

func ListVisibleSubsiteAnnouncements(ctx context.Context, siteID int, now time.Time) ([]SubsiteAnnouncement, error) {
	rows := []SubsiteAnnouncement{}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var site Subsite
		if err := tx.Where("id = ? AND status = ?", siteID, SubsiteActive).First(&site).Error; err != nil {
			return ErrSubsiteInactive
		}
		if err := tx.Where("subsite_id = ? AND status = ?", siteID, "active").Where("starts_at IS NULL OR starts_at <= ?", now).Where("ends_at IS NULL OR ends_at > ?", now).Order("id desc").Find(&rows).Error; err != nil {
			return err
		}
		// This projection is public. Targeted announcements are evaluated only
		// by the authenticated user-aware workflow, never a public status page.
		rows = slices.DeleteFunc(rows, func(row SubsiteAnnouncement) bool { return len(row.Targeting.AnyOf) != 0 })
		if len(rows) > 100 {
			rows = rows[:100]
		}
		return nil
	})
	return rows, err
}

func ListSubsiteTickets(ctx context.Context, siteID, actorID int, platform bool, offset, limit int, status string) ([]SubsiteSupportTicket, int64, error) {
	rows := []SubsiteSupportTicket{}
	var total int64
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, false); err != nil {
			return err
		}
		query := tx.Model(&SubsiteSupportTicket{}).Where("subsite_id = ?", siteID)
		if !platform {
			query = query.Where("owner_user_id = ?", actorID)
		}
		if status != "" {
			query = query.Where("status = ?", status)
		}
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order("updated_at desc").Order("id desc").Offset(max(offset, 0)).Limit(min(max(limit, 1), 100)).Find(&rows).Error
	})
	return rows, total, err
}

func GetSubsiteTicket(ctx context.Context, siteID, actorID, ticketID, before int, platform bool) (*SubsiteTicketDetail, error) {
	result := SubsiteTicketDetail{Messages: []SubsiteTicketMessage{}}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, false); err != nil {
			return err
		}
		queryTicket := tx.Where("id = ? AND subsite_id = ?", ticketID, siteID)
		if !platform {
			queryTicket = queryTicket.Where("owner_user_id = ?", actorID)
		}
		if err := queryTicket.First(&result.Ticket).Error; err != nil {
			return err
		}
		query := tx.Where("ticket_id = ? AND subsite_id = ?", ticketID, siteID)
		if before > 0 {
			query = query.Where("id < ?", before)
		}
		if err := query.Order("id desc").Limit(51).Find(&result.Messages).Error; err != nil {
			return err
		}
		if len(result.Messages) > 50 {
			result.HasMore = true
			result.Messages = result.Messages[:50]
		}
		slices.Reverse(result.Messages)
		for i := range result.Messages {
			result.Messages[i].Attachments = []SubsiteTicketAttachment{}
			if err := tx.Omit("data").Where("subsite_id = ? AND ticket_id = ? AND message_id = ?", siteID, ticketID, result.Messages[i].ID).Order("id").Find(&result.Messages[i].Attachments).Error; err != nil {
				return err
			}
		}
		return nil
	})
	return &result, err
}

func normalizeTicketMessage(content string, attachmentIDs []int) (string, error) {
	if len(attachmentIDs) > SubsiteTicketMaxAttachments {
		return "", ErrSubsiteInvalid
	}
	seen := map[int]bool{}
	for _, id := range attachmentIDs {
		if id <= 0 || seen[id] {
			return "", ErrSubsiteInvalid
		}
		seen[id] = true
	}
	clean, err := subsitePlainContent(content, 4000, len(attachmentIDs) > 0)
	if err != nil {
		return "", err
	}
	if clean == "" {
		clean = "[图片]"
	}
	return clean, nil
}

func bindSubsiteTicketAttachments(tx *gorm.DB, siteID, actorID int, ticket *SubsiteSupportTicket, message *SubsiteTicketMessage, ids []int) error {
	for _, id := range ids {
		result := tx.Model(&SubsiteTicketAttachment{}).Where("id = ? AND subsite_id = ? AND uploader_id = ? AND ticket_id = 0 AND message_id = 0 AND created_at > ?", id, siteID, actorID, time.Now().UTC().Add(-24*time.Hour)).Updates(map[string]any{"ticket_id": ticket.ID, "message_id": message.ID})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrSubsiteConflict
		}
	}
	return nil
}

func CreateSubsiteTicket(ctx context.Context, siteID, actorID int, subject, content, priority string, ids []int) (*SubsiteSupportTicket, error) {
	var err error
	if subject, err = subsitePlainContent(subject, 200, false); err != nil {
		return nil, err
	}
	if content, err = normalizeTicketMessage(content, ids); err != nil {
		return nil, err
	}
	if priority == "" {
		priority = "normal"
	}
	if !slices.Contains([]string{"normal", "high", "urgent"}, priority) {
		return nil, ErrSubsiteInvalid
	}
	var row SubsiteSupportTicket
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		site, err := requireSubsiteActor(tx, siteID, actorID, false, true)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		day := now.In(time.FixedZone("Asia/Shanghai", 8*60*60)).Format("2006-01-02")
		var count int64
		if err := tx.Model(&SubsiteSupportTicket{}).Where("owner_user_id = ? AND created_day = ?", actorID, day).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrSubsiteConflict
		}
		row = SubsiteSupportTicket{SubsiteID: siteID, OwnerUserID: site.OwnerUserID, CreatedDay: day, Revision: 1, Subject: subject, Priority: priority, Status: "open", LastMessageAt: now}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		message := SubsiteTicketMessage{TicketID: row.ID, SubsiteID: siteID, AuthorID: actorID, AuthorRole: "owner", Content: content}
		if err := tx.Create(&message).Error; err != nil {
			return err
		}
		if err := bindSubsiteTicketAttachments(tx, siteID, actorID, &row, &message, ids); err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.ticket.create", "ticket", fmt.Sprint(row.ID), "Support ticket created")
	})
	return &row, err
}

func ReplySubsiteTicket(ctx context.Context, siteID, actorID, ticketID int, platform bool, revision int64, content string, ids []int) (*SubsiteTicketMessage, error) {
	content, err := normalizeTicketMessage(content, ids)
	if err != nil {
		return nil, err
	}
	var message SubsiteTicketMessage
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, true); err != nil {
			return err
		}
		var ticket SubsiteSupportTicket
		queryTicket := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", ticketID, siteID)
		if !platform {
			queryTicket = queryTicket.Where("owner_user_id = ?", actorID)
		}
		if err := queryTicket.First(&ticket).Error; err != nil {
			return err
		}
		if ticket.Revision != revision || ticket.Status == "closed" {
			return ErrSubsiteConflict
		}
		role := "owner"
		status := "open"
		if platform {
			role = "platform"
			status = "waiting_user"
		}
		message = SubsiteTicketMessage{TicketID: ticket.ID, SubsiteID: siteID, AuthorID: actorID, AuthorRole: role, Content: content}
		if err := tx.Create(&message).Error; err != nil {
			return err
		}
		if err := bindSubsiteTicketAttachments(tx, siteID, actorID, &ticket, &message, ids); err != nil {
			return err
		}
		message.Attachments = []SubsiteTicketAttachment{}
		if err := tx.Omit("data").Where("subsite_id = ? AND ticket_id = ? AND message_id = ?", siteID, ticket.ID, message.ID).Order("id").Find(&message.Attachments).Error; err != nil {
			return err
		}
		if err := tx.Model(&ticket).Updates(map[string]any{"revision": ticket.Revision + 1, "status": status, "last_message_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.ticket.reply", "ticket", fmt.Sprint(ticket.ID), "Support reply added")
	})
	return &message, err
}

func BatchSubsiteTicketStatus(ctx context.Context, siteID, actorID int, platform bool, items []SubsiteContentVersion, status string) error {
	if !contentVersionsValid(items) || !slices.Contains([]string{"open", "in_progress", "waiting_user", "resolved", "closed"}, status) {
		return ErrSubsiteInvalid
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, true); err != nil {
			return err
		}
		for _, item := range items {
			var ticket SubsiteSupportTicket
			queryTicket := lockForUpdate(tx).Where("id = ? AND subsite_id = ?", item.ID, siteID)
			if !platform {
				queryTicket = queryTicket.Where("owner_user_id = ?", actorID)
			}
			if err := queryTicket.First(&ticket).Error; err != nil {
				return err
			}
			if ticket.Revision != item.Revision {
				return ErrSubsiteConflict
			}
			if err := tx.Model(&ticket).Updates(map[string]any{"status": status, "revision": ticket.Revision + 1}).Error; err != nil {
				return err
			}
		}
		return recordSubsiteAudit(tx, siteID, actorID, "subsite.ticket.status", "subsite", fmt.Sprint(siteID), status)
	})
}

func validateSubsiteTicketImage(raw []byte) (string, int, int, error) {
	if len(raw) == 0 || len(raw) > SubsiteTicketMaxAttachmentBytes {
		return "", 0, 0, ErrSubsiteInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", 0, 0, ErrSubsiteInvalid
	}
	mime := map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}[format]
	if mime == "" || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 25_000_000 {
		return "", 0, 0, ErrSubsiteInvalid
	}
	img, decoded, err := image.Decode(bytes.NewReader(raw))
	if err != nil || img == nil || decoded != format || img.Bounds().Empty() {
		return "", 0, 0, ErrSubsiteInvalid
	}
	return mime, cfg.Width, cfg.Height, nil
}

func UploadSubsiteTicketAttachment(ctx context.Context, siteID, actorID int, platform bool, name string, raw []byte) (*SubsiteTicketAttachment, error) {
	mime, width, height, err := validateSubsiteTicketImage(raw)
	if err != nil {
		return nil, err
	}
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune("\"'<>/\\", r) {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "image"
	}
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[:120])
	}
	sum := sha256.Sum256(raw)
	row := SubsiteTicketAttachment{SubsiteID: siteID, UploaderID: actorID, FileName: name, ContentType: mime, SizeBytes: len(raw), Width: width, Height: height, SHA256: hex.EncodeToString(sum[:]), Data: raw}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, true); err != nil {
			return err
		}
		if err := tx.Where("subsite_id = ? AND message_id = 0 AND created_at < ?", siteID, time.Now().UTC().Add(-24*time.Hour)).Delete(&SubsiteTicketAttachment{}).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&SubsiteTicketAttachment{}).Where("subsite_id = ? AND uploader_id = ? AND message_id = 0", siteID, actorID).Count(&count).Error; err != nil {
			return err
		}
		if count >= SubsiteTicketMaxPendingAttachments {
			return ErrSubsiteConflict
		}
		return tx.Create(&row).Error
	})
	row.Data = nil
	return &row, err
}

func GetSubsiteTicketAttachment(ctx context.Context, siteID, actorID, ticketID, attachmentID int, platform bool) (*SubsiteTicketAttachment, error) {
	var row SubsiteTicketAttachment
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, false); err != nil {
			return err
		}
		var ticket SubsiteSupportTicket
		queryTicket := tx.Where("id = ? AND subsite_id = ?", ticketID, siteID)
		if !platform {
			queryTicket = queryTicket.Where("owner_user_id = ?", actorID)
		}
		if err := queryTicket.First(&ticket).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND subsite_id = ? AND ticket_id = ? AND message_id > 0", attachmentID, siteID, ticket.ID).First(&row).Error
	})
	return &row, err
}

func DeletePendingSubsiteTicketAttachment(ctx context.Context, siteID, actorID, attachmentID int, platform bool) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := requireSubsiteActor(tx, siteID, actorID, platform, true); err != nil {
			return err
		}
		result := tx.Where("id = ? AND subsite_id = ? AND uploader_id = ? AND ticket_id = 0 AND message_id = 0", attachmentID, siteID, actorID).Delete(&SubsiteTicketAttachment{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return nil
	})
}

func CleanupPendingSubsiteTicketAttachments(ctx context.Context, now time.Time) error {
	return DB.WithContext(ctx).Where("message_id = 0 AND created_at < ?", now.Add(-24*time.Hour)).Delete(&SubsiteTicketAttachment{}).Error
}
