package model

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func contentTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{A: 255})
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, img))
	return out.Bytes()
}

func TestSubsiteContentDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := subsiteIdentityDatabase(t, dialect)
			require.NoError(t, db.AutoMigrate(&User{}, &Subsite{}, &SubsiteAuditLog{}))
			for range 2 {
				require.NoError(t, db.AutoMigrate(SubsiteContentMigrationModels()...))
			}
			owner := User{Username: "content-owner", AffCode: "content-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			other := User{Username: "content-other", AffCode: "content-other", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
			admin := User{Username: "content-admin", AffCode: "content-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
			tenantAdmin := User{Username: "content-tenant", AffCode: "content-tenant", SubsiteID: 99, Role: common.RoleAdminUser, Status: common.UserStatusEnabled}
			for _, u := range []*User{&owner, &other, &admin, &tenantAdmin} {
				require.NoError(t, db.Create(u).Error)
			}
			site := Subsite{OwnerUserID: owner.Id, SiteName: "Content fixture", Status: SubsiteActive, Revision: 1}
			otherSite := Subsite{OwnerUserID: other.Id, SiteName: "Other fixture", Status: SubsiteActive, Revision: 1}
			for _, s := range []*Subsite{&site, &otherSite} {
				require.NoError(t, db.Create(s).Error)
			}
			ctx := t.Context()
			now := time.Now().UTC()
			announcement, err := SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, 0, 0, SubsiteAnnouncement{Title: "Release", Content: "Plain content <b>is text</b>", Status: "draft", NotifyMode: "popup"})
			require.NoError(t, err)
			visible, err := ListVisibleSubsiteAnnouncements(ctx, site.ID, now)
			require.NoError(t, err)
			assert.Empty(t, visible)
			_, err = SaveSubsiteAnnouncement(ctx, site.ID, other.Id, announcement.ID, 1, *announcement)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			announcement.Status = "active"
			announcement, err = SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, announcement.ID, 1, *announcement)
			require.NoError(t, err)
			assert.EqualValues(t, 2, announcement.Revision)
			_, err = SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, announcement.ID, 1, *announcement)
			assert.ErrorIs(t, err, ErrSubsiteConflict)
			visible, err = ListVisibleSubsiteAnnouncements(ctx, site.ID, now)
			require.NoError(t, err)
			require.Len(t, visible, 1)
			assert.Equal(t, "Plain content <b>is text</b>", visible[0].Content)
			future := now.Add(time.Hour)
			past := now.Add(-time.Hour)
			_, err = SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, 0, 0, SubsiteAnnouncement{Title: "Future", Content: "Future", Status: "active", NotifyMode: "silent", StartsAt: &future})
			require.NoError(t, err)
			_, err = SaveSubsiteAnnouncement(ctx, site.ID, owner.Id, 0, 0, SubsiteAnnouncement{Title: "Expired", Content: "Expired", Status: "active", NotifyMode: "silent", EndsAt: &past})
			require.NoError(t, err)
			visible, err = ListVisibleSubsiteAnnouncements(ctx, site.ID, now)
			require.NoError(t, err)
			require.Len(t, visible, 1)
			err = BatchSubsiteAnnouncements(ctx, site.ID, owner.Id, []SubsiteContentVersion{{ID: announcement.ID, Revision: 2}, {ID: 999999, Revision: 1}}, "archived")
			require.Error(t, err)
			var unchanged SubsiteAnnouncement
			require.NoError(t, db.First(&unchanged, announcement.ID).Error)
			assert.Equal(t, "active", unchanged.Status)
			assert.EqualValues(t, 2, unchanged.Revision)
			err = BatchSubsiteAnnouncements(ctx, site.ID, owner.Id, []SubsiteContentVersion{{ID: announcement.ID, Revision: 2}}, "archived")
			require.NoError(t, err)

			raw := contentTestPNG(t)
			attachment, err := UploadSubsiteTicketAttachment(ctx, site.ID, owner.Id, false, `..\<fixture>.png`, raw)
			require.NoError(t, err)
			assert.Nil(t, attachment.Data)
			assert.Equal(t, "fixture.png", attachment.FileName)
			assert.Equal(t, "image/png", attachment.ContentType)
			otherAttachment, err := UploadSubsiteTicketAttachment(ctx, otherSite.ID, other.Id, false, "other.png", raw)
			require.NoError(t, err)
			_, err = CreateSubsiteTicket(ctx, site.ID, owner.Id, "Cross attachment", "", "normal", []int{otherAttachment.ID})
			assert.ErrorIs(t, err, ErrSubsiteConflict)
			var count int64
			require.NoError(t, db.Model(&SubsiteSupportTicket{}).Count(&count).Error)
			assert.Zero(t, count)
			ticket, err := CreateSubsiteTicket(ctx, site.ID, owner.Id, "Need help", "", "high", []int{attachment.ID})
			require.NoError(t, err)
			assert.Equal(t, "open", ticket.Status)
			_, err = CreateSubsiteTicket(ctx, site.ID, owner.Id, "Second same day", "text", "normal", nil)
			assert.ErrorIs(t, err, ErrSubsiteConflict)
			detail, err := GetSubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, 0, false)
			require.NoError(t, err)
			require.Len(t, detail.Messages, 1)
			require.Len(t, detail.Messages[0].Attachments, 1)
			assert.Equal(t, "[图片]", detail.Messages[0].Content)
			_, err = ReplySubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, false, 1, "reuse", []int{attachment.ID})
			assert.ErrorIs(t, err, ErrSubsiteConflict)
			detail, err = GetSubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, 0, false)
			require.NoError(t, err)
			assert.Len(t, detail.Messages, 1)
			assert.EqualValues(t, 1, detail.Ticket.Revision)
			_, err = GetSubsiteTicket(ctx, site.ID, other.Id, ticket.ID, 0, false)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			_, err = GetSubsiteTicket(ctx, site.ID, tenantAdmin.Id, ticket.ID, 0, true)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			_, err = ReplySubsiteTicket(ctx, site.ID, admin.Id, ticket.ID, true, 1, "Platform response", nil)
			require.NoError(t, err)
			detail, err = GetSubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, 0, false)
			require.NoError(t, err)
			assert.Equal(t, "waiting_user", detail.Ticket.Status)
			require.Len(t, detail.Messages, 2)
			assert.Equal(t, "platform", detail.Messages[1].AuthorRole)
			_, err = ReplySubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, false, 1, "stale", nil)
			assert.ErrorIs(t, err, ErrSubsiteConflict)
			_, err = ReplySubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, false, 2, "Owner response", nil)
			require.NoError(t, err)
			err = BatchSubsiteTicketStatus(ctx, site.ID, owner.Id, false, []SubsiteContentVersion{{ID: ticket.ID, Revision: 3}}, "closed")
			require.NoError(t, err)
			_, err = ReplySubsiteTicket(ctx, site.ID, admin.Id, ticket.ID, true, 4, "late reply", nil)
			assert.ErrorIs(t, err, ErrSubsiteConflict)
			loaded, err := GetSubsiteTicketAttachment(ctx, site.ID, admin.Id, ticket.ID, attachment.ID, true)
			require.NoError(t, err)
			assert.Equal(t, raw, loaded.Data)
			_, err = GetSubsiteTicketAttachment(ctx, otherSite.ID, other.Id, ticket.ID, attachment.ID, false)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			err = DeletePendingSubsiteTicketAttachment(ctx, site.ID, owner.Id, attachment.ID, false)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			encoded, err := json.Marshal(loaded)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), "Data")
			assert.NotContains(t, string(encoded), "data")
			stale, err := UploadSubsiteTicketAttachment(ctx, site.ID, owner.Id, false, "old.png", raw)
			require.NoError(t, err)
			require.NoError(t, db.Model(stale).Update("created_at", now.Add(-25*time.Hour)).Error)
			require.NoError(t, CleanupPendingSubsiteTicketAttachments(ctx, now))
			err = db.First(&SubsiteTicketAttachment{}, stale.ID).Error
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			require.NoError(t, db.First(&SubsiteTicketAttachment{}, attachment.ID).Error)
			err = DeletePendingSubsiteTicketAttachment(ctx, otherSite.ID, other.Id, otherAttachment.ID, false)
			require.NoError(t, err)
			require.NoError(t, db.Model(&site).Update("status", SubsiteSuspended).Error)
			_, err = ListVisibleSubsiteAnnouncements(ctx, site.ID, now)
			assert.ErrorIs(t, err, ErrSubsiteInactive)
			_, err = UploadSubsiteTicketAttachment(ctx, site.ID, owner.Id, false, "denied.png", raw)
			assert.ErrorIs(t, err, ErrSubsiteInactive)
			require.NoError(t, db.Model(&site).Updates(map[string]any{"status": SubsiteActive, "owner_user_id": admin.Id}).Error)
			_, err = GetSubsiteTicket(ctx, site.ID, owner.Id, ticket.ID, 0, false)
			assert.ErrorIs(t, err, ErrSubsiteForbidden)
			_, err = GetSubsiteTicket(ctx, site.ID, admin.Id, ticket.ID, 0, false)
			assert.ErrorIs(t, err, gorm.ErrRecordNotFound, "new owners do not inherit prior owners' private platform correspondence")
			_, err = GetSubsiteTicket(ctx, site.ID, admin.Id, ticket.ID, 0, true)
			require.NoError(t, err)
		})
	}
}

func TestSubsiteTicketImageAndContentValidation(t *testing.T) {
	for _, raw := range [][]byte{nil, []byte(`<html>not an image</html>`), []byte("GIF89a<html>"), make([]byte, SubsiteTicketMaxAttachmentBytes+1)} {
		_, _, _, err := validateSubsiteTicketImage(raw)
		assert.ErrorIs(t, err, ErrSubsiteInvalid)
	}
	_, err := normalizeTicketMessage("", nil)
	assert.ErrorIs(t, err, ErrSubsiteInvalid)
	_, err = normalizeTicketMessage("text", []int{1, 1})
	assert.ErrorIs(t, err, ErrSubsiteInvalid)
	_, err = normalizeTicketMessage("text", []int{1, 2, 3, 4, 5})
	assert.ErrorIs(t, err, ErrSubsiteInvalid)
	_, err = normalizeTicketMessage("\x00", nil)
	assert.ErrorIs(t, err, ErrSubsiteInvalid)
	start := time.Now()
	end := start.Add(-time.Hour)
	assert.ErrorIs(t, validAnnouncement(&SubsiteAnnouncement{Title: "Title", Content: "Content", Status: "active", NotifyMode: "popup", StartsAt: &start, EndsAt: &end}), ErrSubsiteInvalid)
}
