package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubsitePublicContentRoutesEligibilityReadAndTenantIsolation(t *testing.T) {
	fixture := setupSubsiteChannelsTest(t)
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteContentMigrationModels()...))
	t.Cleanup(func() {
		for _, entity := range model.SubsiteContentMigrationModels() {
			assert.NoError(t, model.DB.Migrator().DropTable(entity))
		}
	})
	user := model.User{Username: "public-content-user", AffCode: "public-content-user", SubsiteID: fixture.sites[0].ID, Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Quota: 100}
	require.NoError(t, model.DB.Create(&user).Error)
	t.Cleanup(func() { assert.NoError(t, model.DB.Unscoped().Delete(&user).Error) })
	ctx := t.Context()
	create := func(siteIndex int, title string, target model.SubsiteAnnouncementTargeting) *model.SubsiteAnnouncement {
		row, err := model.SaveSubsiteAnnouncement(ctx, fixture.sites[siteIndex].ID, fixture.owners[siteIndex].Id, 0, 0, model.SubsiteAnnouncement{Title: title, Content: "plain <b>body</b>", Status: "active", NotifyMode: "popup", Targeting: target})
		require.NoError(t, err)
		return row
	}
	global := create(0, "Everyone", model.SubsiteAnnouncementTargeting{})
	target := model.SubsiteAnnouncementTargeting{AnyOf: []model.SubsiteAnnouncementConditionGroup{{AllOf: []model.SubsiteAnnouncementCondition{{Type: "balance", Operator: "gte", Value: 100}}}}}
	for i := range 6 {
		create(0, fmt.Sprintf("Targeted %d", i), target)
	}
	ineligible := create(0, "Too rich", model.SubsiteAnnouncementTargeting{AnyOf: []model.SubsiteAnnouncementConditionGroup{{AllOf: []model.SubsiteAnnouncementCondition{{Type: "balance", Operator: "gt", Value: 100}}}}})
	foreign := create(1, "Other tenant", model.SubsiteAnnouncementTargeting{})
	tenant := &service.SubsiteTenant{ID: fixture.sites[0].ID, Status: model.SubsiteActive, SiteName: "Tenant brand", Domain: "tenant.example", FooterText: "<b>Tenant footer</b>"}
	actorID := user.Id
	engine := gin.New()
	userRoutes := engine.Group("/api/user", func(c *gin.Context) {
		c.Set("id", actorID)
		if tenant != nil {
			c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
		}
	})
	RegisterSubsitePublicContentRoutes(userRoutes)
	ownerRoutes := engine.Group("/api/subsite-admin", func(c *gin.Context) {
		c.Set("subsite_actor_id", fixture.owners[0].Id)
		c.Set("managed_subsite", &fixture.sites[0])
	})
	adminRoutes := engine.Group("/api/admin/subsites")
	RegisterSubsiteContentRoutes(ownerRoutes, adminRoutes)
	call := func(method, path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(method, "/api/user/subsite-announcements"+path, nil))
		return recorder
	}
	popups := call(http.MethodGet, "/popups")
	require.Equal(t, http.StatusOK, popups.Code, popups.Body.String())
	var popupResponse struct {
		Data []model.SubsiteUserAnnouncement `json:"data"`
	}
	require.NoError(t, json.Unmarshal(popups.Body.Bytes(), &popupResponse))
	require.Len(t, popupResponse.Data, 5)
	firstID := popupResponse.Data[0].ID
	assert.NotContains(t, popups.Body.String(), "targeting")
	assert.NotContains(t, popups.Body.String(), "Too rich")
	assert.NotContains(t, popups.Body.String(), "Other tenant")
	assert.Equal(t, "no-store", popups.Header().Get("Cache-Control"))
	summary := call(http.MethodGet, "/summary")
	assert.Contains(t, summary.Body.String(), `"total":7`)
	assert.Contains(t, summary.Body.String(), `"unread":7`)
	list := call(http.MethodGet, "?p=2&page_size=3")
	assert.Contains(t, list.Body.String(), `"total":7`)
	assert.Contains(t, list.Body.String(), `"page":2`)
	assert.Contains(t, list.Body.String(), `"page_size":3`)
	read := call(http.MethodPost, fmt.Sprintf("/%d/read", firstID))
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	repeated := call(http.MethodPost, fmt.Sprintf("/%d/read", firstID))
	require.Equal(t, http.StatusOK, repeated.Code, repeated.Body.String())
	assert.JSONEq(t, read.Body.String(), repeated.Body.String())
	reportRequest := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/subsite-admin/announcements/%d/read-status?search=%d", firstID, user.Id), nil)
	report := httptest.NewRecorder()
	engine.ServeHTTP(report, reportRequest)
	require.Equal(t, http.StatusOK, report.Code, report.Body.String())
	assert.Contains(t, report.Body.String(), `"eligible":true`)
	assert.Contains(t, report.Body.String(), `"read_at":"`)
	assert.NotContains(t, report.Body.String(), fixture.owners[0].Username)
	summary = call(http.MethodGet, "/summary")
	assert.Contains(t, summary.Body.String(), `"unread":6`)
	detail := call(http.MethodGet, fmt.Sprintf("/item/%d", firstID))
	assert.Contains(t, detail.Body.String(), `"read_at":"`)
	for _, id := range []int{ineligible.ID, foreign.ID} {
		assert.Equal(t, http.StatusNotFound, call(http.MethodGet, fmt.Sprintf("/item/%d", id)).Code)
		assert.Equal(t, http.StatusNotFound, call(http.MethodPost, fmt.Sprintf("/%d/read", id)).Code)
	}
	// The public status projection remains unconditional even if an accidental
	// authenticated context is supplied. Targeted text has no public shortcut.
	statusRecorder := httptest.NewRecorder()
	statusContext, _ := gin.CreateTestContext(statusRecorder)
	statusContext.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil).WithContext(service.WithSubsiteTenant(ctx, tenant))
	statusContext.Set("id", user.Id)
	data := gin.H{}
	require.True(t, applySubsiteAnnouncements(statusContext, data))
	encoded, err := json.Marshal(data)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "Everyone")
	assert.NotContains(t, string(encoded), "Targeted")
	// Exercise the production status handler, not just its projection helper.
	GetStatus(statusContext)
	require.Equal(t, http.StatusOK, statusRecorder.Code, statusRecorder.Body.String())
	var statusResponse struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(statusRecorder.Body.Bytes(), &statusResponse))
	require.True(t, statusResponse.Success, statusRecorder.Body.String())
	assert.Equal(t, "Tenant brand", statusResponse.Data["system_name"])
	assert.Equal(t, "https://tenant.example", statusResponse.Data["server_address"])
	assert.Equal(t, "https://tenant.example", statusResponse.Data["api_address"])
	assert.Equal(t, "&lt;b&gt;Tenant footer&lt;/b&gt;", statusResponse.Data["footer_html"])
	assert.Contains(t, statusRecorder.Body.String(), "Everyone")
	assert.NotContains(t, statusRecorder.Body.String(), "Targeted")
	tenant = &service.SubsiteTenant{ID: fixture.sites[1].ID, Status: model.SubsiteActive}
	assert.Equal(t, http.StatusForbidden, call(http.MethodGet, "/popups").Code)
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, fmt.Sprintf("/%d/read", foreign.ID)).Code)
	tenant = nil
	main := call(http.MethodGet, "/popups")
	assert.Equal(t, http.StatusOK, main.Code)
	assert.Contains(t, main.Body.String(), `"data":[]`)
	assert.Equal(t, http.StatusNotFound, call(http.MethodGet, fmt.Sprintf("/item/%d", global.ID)).Code)
	tenant = &service.SubsiteTenant{ID: fixture.sites[0].ID, Status: model.SubsiteActive}
	actorID = fixture.owners[0].Id
	assert.Equal(t, http.StatusForbidden, call(http.MethodGet, "/summary").Code)
	actorID = user.Id
	require.NoError(t, model.DB.Model(&user).Update("quota", 99).Error)
	assert.Equal(t, http.StatusNotFound, call(http.MethodPost, fmt.Sprintf("/%d/read", firstID)).Code)
	require.NoError(t, model.DB.Model(&user).Update("status", common.UserStatusDisabled).Error)
	assert.Equal(t, http.StatusForbidden, call(http.MethodGet, "").Code)
	require.NoError(t, model.DB.Model(&user).Update("status", common.UserStatusEnabled).Error)
	require.NoError(t, model.DB.Model(&fixture.sites[0]).Update("status", model.SubsiteSuspended).Error)
	assert.Equal(t, http.StatusConflict, call(http.MethodGet, "/popups").Code)
	var count int64
	require.NoError(t, model.DB.Model(&model.SubsiteAnnouncementRead{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}
