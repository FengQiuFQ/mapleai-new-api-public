package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsiteContentRoutesOwnerPlatformAndImageHeaders(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteContentMigrationModels()...))
	t.Cleanup(func() {
		for _, entity := range model.SubsiteContentMigrationModels() {
			assert.NoError(t, model.DB.Migrator().DropTable(entity))
		}
	})
	actorID := fixture.owners[0].Id
	engine := gin.New()
	owner := engine.Group("/api/subsite-admin", func(c *gin.Context) { c.Set("subsite_actor_id", actorID); c.Set("managed_subsite", &fixture.sites[0]) })
	admin := engine.Group("/api/admin/subsites", func(c *gin.Context) { c.Set("subsite_actor_id", fixture.rootID) })
	RegisterSubsiteContentRoutes(owner, admin)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		return recorder
	}
	created := call(http.MethodPost, "/api/subsite-admin/announcements", `{"title":"Release","content":"Message","status":"draft","notify_mode":"popup"}`)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var response struct {
		Success bool                      `json:"success"`
		Data    model.SubsiteAnnouncement `json:"data"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &response))
	require.True(t, response.Success)
	announcement := response.Data
	update := fmt.Sprintf(`{"revision":%d,"title":"Release","content":"Message","status":"active","notify_mode":"popup"}`, announcement.Revision)
	updated := call(http.MethodPut, fmt.Sprintf("/api/subsite-admin/announcements/%d", announcement.ID), update)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	stale := call(http.MethodPut, fmt.Sprintf("/api/subsite-admin/announcements/%d", announcement.ID), update)
	assert.Equal(t, http.StatusConflict, stale.Code, stale.Body.String())
	list := call(http.MethodGet, "/api/subsite-admin/announcements?p=1&page_size=1", "")
	assert.Contains(t, list.Body.String(), `"total":1`)
	assert.Contains(t, list.Body.String(), `"page_size":1`)
	actorID = fixture.owners[1].Id
	denied := call(http.MethodGet, "/api/subsite-admin/announcements", "")
	assert.Equal(t, http.StatusForbidden, denied.Code, denied.Body.String())
	actorID = fixture.owners[0].Id

	var pngData bytes.Buffer
	require.NoError(t, png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	var multipartData bytes.Buffer
	writer := multipart.NewWriter(&multipartData)
	part, err := writer.CreateFormFile("file", "fixture.png")
	require.NoError(t, err)
	_, err = part.Write(pngData.Bytes())
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	uploadRequest := httptest.NewRequest(http.MethodPost, "/api/subsite-admin/tickets/attachments", &multipartData)
	uploadRequest.Header.Set("Content-Type", writer.FormDataContentType())
	upload := httptest.NewRecorder()
	engine.ServeHTTP(upload, uploadRequest)
	require.Equal(t, http.StatusOK, upload.Code, upload.Body.String())
	var attachmentResponse struct {
		Success bool                          `json:"success"`
		Data    model.SubsiteTicketAttachment `json:"data"`
	}
	require.NoError(t, json.Unmarshal(upload.Body.Bytes(), &attachmentResponse))
	require.True(t, attachmentResponse.Success)
	assert.NotContains(t, upload.Body.String(), `"data":[]`)
	ticketCreated := call(http.MethodPost, "/api/subsite-admin/tickets", fmt.Sprintf(`{"subject":"Help","content":"","priority":"normal","attachment_ids":[%d]}`, attachmentResponse.Data.ID))
	require.Equal(t, http.StatusOK, ticketCreated.Code, ticketCreated.Body.String())
	var ticketResponse struct {
		Success bool                       `json:"success"`
		Data    model.SubsiteSupportTicket `json:"data"`
	}
	require.NoError(t, json.Unmarshal(ticketCreated.Body.Bytes(), &ticketResponse))
	require.True(t, ticketResponse.Success)
	ticket := ticketResponse.Data
	platformPath := fmt.Sprintf("/api/admin/subsites/%d/tickets/%d/replies", fixture.sites[0].ID, ticket.ID)
	reply := call(http.MethodPost, platformPath, `{"revision":1,"content":"Platform reply"}`)
	require.Equal(t, http.StatusOK, reply.Code, reply.Body.String())
	detail := call(http.MethodGet, fmt.Sprintf("/api/subsite-admin/tickets/%d", ticket.ID), "")
	assert.Contains(t, detail.Body.String(), `"author_role":"platform"`)
	assert.Contains(t, detail.Body.String(), `"status":"waiting_user"`)
	imageResponse := call(http.MethodGet, fmt.Sprintf("/api/subsite-admin/tickets/%d/attachments/%d", ticket.ID, attachmentResponse.Data.ID), "")
	require.Equal(t, http.StatusOK, imageResponse.Code, imageResponse.Body.String())
	assert.Equal(t, "image/png", imageResponse.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", imageResponse.Header().Get("X-Content-Type-Options"))
	assert.Contains(t, imageResponse.Header().Get("Content-Security-Policy"), "sandbox")
	assert.Contains(t, imageResponse.Header().Get("Cache-Control"), "no-store")
	assert.Equal(t, pngData.Bytes(), imageResponse.Body.Bytes())
	// Even when a cached controller context points to the old owner, database
	// actor state must govern the next read and write.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", actorID).Update("status", common.UserStatusDisabled).Error)
	denied = call(http.MethodGet, fmt.Sprintf("/api/subsite-admin/tickets/%d", ticket.ID), "")
	assert.Equal(t, http.StatusForbidden, denied.Code, denied.Body.String())
}
