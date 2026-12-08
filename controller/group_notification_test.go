package controller

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func setupGroupNotificationController(t *testing.T) *model.User {
	t.Helper()
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	user := setupTokenAutoGroupsControllerTest(t)
	user.Email = "local-fixture@example.test"
	require.NoError(t, model.DB.Model(user).Update("email", user.Email).Error)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.PerfMetric{}, &model.GroupNotificationPreference{}, &model.GroupNotificationSubscription{}, &model.GroupNotificationEvent{}, &model.GroupNotificationDelivery{}))
	return user
}

func TestGroupNotificationAPIIsOwnerScopedAndPreservesFalsePreferences(t *testing.T) {
	user := setupGroupNotificationController(t)
	require.NoError(t, model.SetGroupNotificationSubscription(context.Background(), user.Id+1, "vip", true, 100))
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/group-notifications/subscriptions", map[string]any{"group": "default"}, user.Id)
	SubscribeGroupNotification(ctx)
	require.True(t, decodeAPIResponse(t, recorder).Success)
	var sub model.GroupNotificationSubscription
	require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&sub).Error)
	require.True(t, sub.Initialized, "subscription captures baseline immediately")
	ctx, recorder = newAuthenticatedContext(t, http.MethodPut, "/api/group-notifications/preferences", map[string]any{"price_changes": false}, user.Id)
	UpdateGroupNotificationPreferences(ctx)
	require.True(t, decodeAPIResponse(t, recorder).Success)
	ctx, recorder = newAuthenticatedContext(t, http.MethodGet, "/api/group-notifications", nil, user.Id)
	GetGroupNotifications(ctx)
	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success)
	var data struct {
		Subscriptions []struct{ Group string }
		Preferences   model.GroupNotificationPreference
		Channels      map[string]bool
	}
	require.NoError(t, common.Unmarshal(response.Data, &data))
	require.Len(t, data.Subscriptions, 1)
	require.Equal(t, "default", data.Subscriptions[0].Group)
	require.False(t, data.Preferences.PriceChanges)
	require.True(t, data.Preferences.Availability)
	require.True(t, data.Channels["email"])
	require.NotContains(t, string(response.Data), user.Email)
}

func TestGroupNotificationHiddenGroupRejectsNewWatchButAllowsUnsubscribe(t *testing.T) {
	user := setupGroupNotificationController(t)
	catalog := config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting)
	previous := catalog.Entries
	catalog.Entries = map[string]system_setting.GroupDisplay{"vip": {Label: "Public VIP", Hidden: true}}
	t.Cleanup(func() { catalog.Entries = previous })
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/group-notifications/subscriptions", map[string]any{"group": "vip"}, user.Id)
	SubscribeGroupNotification(ctx)
	require.Equal(t, http.StatusForbidden, recorder.Code)
	require.NoError(t, model.SetGroupNotificationSubscription(context.Background(), user.Id, "vip", true, 100))
	ctx, recorder = newAuthenticatedContext(t, http.MethodDelete, "/api/group-notifications/subscriptions?group="+url.QueryEscape("vip"), nil, user.Id)
	UnsubscribeGroupNotification(ctx)
	require.True(t, decodeAPIResponse(t, recorder).Success)
	var sub model.GroupNotificationSubscription
	require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&sub).Error)
	require.False(t, sub.Active)
}

func TestGroupNotificationRequiresConfiguredBarkDestination(t *testing.T) {
	user := setupGroupNotificationController(t)
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/group-notifications/preferences", map[string]any{"bark": true}, user.Id)
	UpdateGroupNotificationPreferences(ctx)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}
