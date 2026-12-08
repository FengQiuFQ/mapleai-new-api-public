package controller

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func subsiteGroupControllerFixture(t *testing.T) ([2]model.User, [2]model.Subsite) {
	t.Helper()
	user := setupGroupNotificationController(t)
	require.NoError(t, model.DB.AutoMigrate(model.SubsiteMigrationModels()...))
	sites := [2]model.Subsite{}
	for i := range sites {
		sites[i] = model.Subsite{OwnerUserID: user.Id + 1000 + i, Status: model.SubsiteActive, SiteName: fmt.Sprintf("Group site %d", i), MaxMarkupRatio: 10, Revision: 1}
		require.NoError(t, model.DB.Create(&sites[i]).Error)
	}
	users := [2]model.User{}
	for i := range users {
		users[i] = model.User{Username: fmt.Sprintf("group-site-user-%d", i), AffCode: fmt.Sprintf("group-site-%d", i), Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, SubsiteID: sites[i].ID}
		require.NoError(t, model.DB.Create(&users[i]).Error)
		require.NoError(t, model.PublishUserAuthCache(users[i].Id))
		_, err := service.CreateLoginSession(users[i].Id, "password", "127.0.0.1", "group-site-fixture")
		require.NoError(t, err)
	}
	for _, route := range []string{"default", "vip", "second-only"} {
		require.NoError(t, model.DB.Create(&model.SubsiteDistribution{Route: route, Enabled: true, MinRateMultiplier: 1}).Error)
	}
	for i, site := range sites {
		require.NoError(t, model.DB.Create(&model.SubsiteGroupConfig{SubsiteID: site.ID, Route: "default", Enabled: true, DisplayName: fmt.Sprintf("Tenant %d", i), Description: fmt.Sprintf("Tenant details %d", i), RateMultiplier: float64(i + 2), SortOrder: i + 7}).Error)
	}
	require.NoError(t, model.DB.Create(&model.SubsiteGroupConfig{SubsiteID: sites[0].ID, Route: "vip", Enabled: true, DisplayName: "Restricted", RateMultiplier: 2}).Error)
	require.NoError(t, model.DB.Create(&model.SubsiteGroupConfig{SubsiteID: sites[1].ID, Route: "second-only", Enabled: true, DisplayName: "Other tenant", RateMultiplier: 2}).Error)
	require.NoError(t, model.DB.Create(&model.SubsiteUserPolicy{UserID: users[0].Id, SubsiteID: sites[0].ID, RestrictGroups: true, AllowedRoutes: `["default"]`}).Error)
	require.NoError(t, model.DB.Create(&model.SubsiteUserGroupRate{SubsiteID: sites[0].ID, UserID: users[0].Id, Route: "default", RateMultiplier: 4}).Error)
	return users, sites
}

func setGroupControllerTenant(c *gin.Context, site model.Subsite) {
	c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), &service.SubsiteTenant{ID: site.ID, Status: site.Status}))
	c.Set("user_subsite_id", site.ID)
}

func TestSubsiteGroupCatalogAndTokenCreationUseCurrentTenant(t *testing.T) {
	users, sites := subsiteGroupControllerFixture(t)
	for i, user := range users {
		c, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/user/self/groups", nil, user.Id)
		setGroupControllerTenant(c, sites[i])
		GetUserGroups(c)
		response := decodeAPIResponse(t, recorder)
		require.True(t, response.Success, response.Message)
		var groups map[string]struct {
			Label string
			Desc  string
			Ratio float64
			Order int
		}
		require.NoError(t, common.Unmarshal(response.Data, &groups))
		require.Equal(t, fmt.Sprintf("Tenant %d", i), groups["default"].Label)
		require.Equal(t, fmt.Sprintf("Tenant details %d", i), groups["default"].Desc)
		require.Equal(t, i+7, groups["default"].Order)
		if i == 0 {
			require.Len(t, groups, 1)
			require.Equal(t, 4.0, groups["default"].Ratio)
		} else {
			require.Len(t, groups, 2)
			require.Equal(t, 3.0, groups["default"].Ratio)
		}
	}
	for _, route := range []string{"default", "vip", "second-only"} {
		request := baseAutoTokenRequest("tenant-create-" + route)
		request["group"] = route
		c, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", request, users[0].Id)
		setGroupControllerTenant(c, sites[0])
		AddToken(c)
		response := decodeAPIResponse(t, recorder)
		require.Equal(t, route == "default", response.Success, response.Message)
	}
	var created []model.Token
	require.NoError(t, model.DB.Where("user_id = ?", users[0].Id).Find(&created).Error)
	require.Len(t, created, 1)
	require.Equal(t, sites[0].ID, created[0].SubsiteID)
	require.Equal(t, "default", created[0].Group)
}

func TestSubsiteGroupNotificationsRejectForeignScopeAndRestrictedRoutes(t *testing.T) {
	users, sites := subsiteGroupControllerFixture(t)
	for _, route := range []string{"default", "vip", "second-only"} {
		c, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/group-notifications/subscriptions", map[string]any{"group": route}, users[0].Id)
		setGroupControllerTenant(c, sites[0])
		SubscribeGroupNotification(c)
		require.Equal(t, route == "default", decodeAPIResponse(t, recorder).Success)
		if route != "default" {
			require.Equal(t, http.StatusForbidden, recorder.Code)
		}
	}
	for _, handler := range []gin.HandlerFunc{GetGroupNotifications, SubscribeGroupNotification, UpdateGroupNotificationPreferences, UnsubscribeGroupNotification} {
		c, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/group-notifications", nil, users[1].Id)
		setGroupControllerTenant(c, sites[0])
		handler(c)
		require.Equal(t, http.StatusForbidden, recorder.Code)
	}
	c, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/group-notifications", nil, users[0].Id)
	GetGroupNotifications(c)
	require.Equal(t, http.StatusForbidden, recorder.Code, "a tenant user's session is not a main-site identity")
}
