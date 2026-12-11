package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cyberMailFixtureTransport struct {
	status int
	calls  int
}

func (transport *cyberMailFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.calls++
	return &http.Response{StatusCode: transport.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"fixture"}`)), Request: request}, nil
}

func TestCyberPolicyNotificationsLeaseRetryAndTenantBinding(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CyberPolicyEvent{}))
	require.NoError(t, i18n.Init())
	common.OptionMapRWMutex.Lock()
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{"EmailProvider": "resend", "ResendApiKey": "fixture", "ResendFrom": "MapleAI <notices@example.com>"}
	common.OptionMapRWMutex.Unlock()
	previousTransport := http.DefaultTransport
	transport := &cyberMailFixtureTransport{status: http.StatusAccepted}
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = previousTransport
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
	})
	user := model.User{Username: "mail-fixture", AffCode: "mail-fixture", Email: "member@example.com"}
	require.NoError(t, db.Create(&user).Error)
	event := model.CyberPolicyEvent{EventKey: strings.Repeat("a", 64), UserID: user.Id, RouteGroup: "default", CreatedAt: time.Now().Unix(), DeliveryState: "pending", TriggerCount: 1, BanThreshold: 5, WindowMinutes: 1440}
	require.NoError(t, db.Create(&event).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "first-worker"))
	require.NoError(t, db.First(&event, event.ID).Error)
	assert.Equal(t, "sent", event.DeliveryState)
	assert.Equal(t, 1, event.Attempts)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "second-worker"))
	assert.Equal(t, 1, transport.calls, "delivered events are not sent twice")

	transport.status = http.StatusServiceUnavailable
	require.NoError(t, db.Model(&event).Updates(map[string]any{"delivery_state": "pending", "attempts": 0, "next_attempt_at": 0}).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "first-worker"))
	require.NoError(t, db.First(&event, event.ID).Error)
	assert.Equal(t, "pending", event.DeliveryState)
	assert.Equal(t, 1, event.Attempts)
	assert.Greater(t, event.NextAttemptAt, time.Now().Unix())
	require.NoError(t, db.Model(&event).Updates(map[string]any{"delivery_state": "sending", "next_attempt_at": 0, "lease_until": time.Now().Unix() + 300, "lease_owner": "first-worker"}).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "second-worker"))
	assert.Equal(t, 2, transport.calls, "an active lease prevents duplicate delivery")

	require.NoError(t, db.Model(&event).Updates(map[string]any{"lease_until": 0, "attempts": 4}).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "second-worker"))
	require.NoError(t, db.First(&event, event.ID).Error)
	assert.Equal(t, "failed", event.DeliveryState)
	assert.Equal(t, 5, event.Attempts)
	assert.Empty(t, event.LeaseOwner)

	// A mismatched tenant must never receive the main-site user's email.
	require.NoError(t, db.Model(&event).Updates(map[string]any{"delivery_state": "pending", "next_attempt_at": 0, "attempts": 0, "subsite_id": 9}).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "third-worker"))
	assert.Equal(t, 3, transport.calls)
}

func TestCyberPolicyWebSocketResponseDeduplication(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CyberPolicyEvent{}))
	previousEntries, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Entries)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(previousEntries)}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"protected":{"cyber_policy":{"enabled":true,"ban_threshold":5,"window_minutes":1440}}}`}))
	user := model.User{Username: "ws-fixture", AffCode: "ws-fixture", Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	require.NoError(t, db.Create(&user).Error)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	c.Request.Header.Set("Upgrade", "websocket")
	c.Set("id", user.Id)
	c.Set("group", "protected")
	c.Set(common.RequestIdKey, "connection-fixture")
	common.SetContextKey(c, constant.ContextKeyChannelId, 25)
	for _, response := range []string{"first", "second"} {
		ObserveCyberPolicyPayload(c, []byte(`{"type":"response.created","response":{"id":"`+response+`"}}`))
		for range 2 {
			ObserveCyberPolicyPayload(c, []byte(`{"type":"response.failed","response":{"error":{"code":"cyber_policy"}}}`))
		}
	}
	var events []model.CyberPolicyEvent
	require.NoError(t, db.Order("id").Find(&events).Error)
	require.Len(t, events, 2)
	assert.EqualValues(t, 2, events[1].TriggerCount)
}
