package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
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
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type cyberMailFixtureTransport struct {
	status int
	calls  int
}

func TestCyberPolicyMarkerPrecheck(t *testing.T) {
	for _, sample := range []string{"cyb", "CYB", "cYb", "cyber", "CYBER", "cYbEr_policy", `{"error":{"type":"Cyber_safety"}}`} {
		assert.True(t, containsCyberMarker([]byte(sample)), sample)
	}
	for _, sample := range []string{"", "cy", "cby", "ordinary UPPERCASE response", `{"delta":"Hello WORLD"}`} {
		assert.False(t, containsCyberMarker([]byte(sample)), sample)
	}
}

func TestCyberPolicyOrdinaryFrameDoesNotAllocate(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	payload := []byte(`{"type":"response.output_text.delta","delta":"Hello WORLD: ordinary Mixed Case text"}`)
	allocations := testing.AllocsPerRun(1000, func() { ObserveCyberPolicyPayload(c, payload) })
	assert.Zero(t, allocations)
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
	// An interrupted final claim reaches a terminal state without a sixth send.
	require.NoError(t, db.Model(&event).Updates(map[string]any{"delivery_state": "sending", "lease_until": 0, "lease_owner": "lost-worker"}).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "replacement-worker"))
	require.NoError(t, db.First(&event, event.ID).Error)
	assert.Equal(t, "failed", event.DeliveryState)
	assert.Empty(t, event.LeaseOwner)
	assert.Zero(t, event.LeaseUntil)
	assert.Equal(t, 3, transport.calls)

	// A mismatched tenant must never receive the main-site user's email.
	require.NoError(t, db.Model(&event).Updates(map[string]any{"delivery_state": "pending", "next_attempt_at": 0, "attempts": 0, "subsite_id": 9}).Error)
	require.NoError(t, RunCyberPolicyNotifications(context.Background(), "third-worker"))
	assert.Equal(t, 3, transport.calls)
}

func TestCyberPolicyEmailWithoutServerAddress(t *testing.T) {
	require.NoError(t, i18n.Init())
	previous := system_setting.ServerAddress
	system_setting.ServerAddress = ""
	t.Cleanup(func() { system_setting.ServerAddress = previous })
	_, body, err := RenderCyberPolicyEmail(model.User{}, model.CyberPolicyEvent{RouteGroup: "default"})
	require.NoError(t, err)
	assert.NotContains(t, body, `src="/maple-mail-banner.png"`)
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
	InitCyberPolicyRealtime(c)
	var earlyIDs []string
	for range 2 {
		payload, err := PrepareCyberPolicyRealtimeRequest(c, []byte(`{"type":"response.create"}`))
		require.NoError(t, err)
		earlyIDs = append(earlyIDs, gjson.GetBytes(payload, "event_id").String())
	}
	require.NotEqual(t, earlyIDs[0], earlyIDs[1])
	for _, requestID := range earlyIDs {
		for range 2 {
			ObserveCyberPolicyPayload(c, []byte(`{"type":"error","error":{"event_id":"`+requestID+`","code":"CYB"}}`))
		}
	}
	for _, response := range []string{"first", "second"} {
		_, err := PrepareCyberPolicyRealtimeRequest(c, []byte(`{"type":"response.create","event_id":"`+response+`"}`))
		require.NoError(t, err)
		ObserveCyberPolicyPayload(c, []byte(`{"type":"response.created","response":{"id":"`+response+`"}}`))
		for range 2 {
			ObserveCyberPolicyPayload(c, []byte(`{"type":"response.failed","response":{"id":"`+response+`","error":{"code":"Cyber"}}}`))
		}
	}
	var events []model.CyberPolicyEvent
	require.NoError(t, db.Order("id").Find(&events).Error)
	require.Len(t, events, 4)
	assert.EqualValues(t, 4, events[3].TriggerCount)
}

func TestCyberPolicyRealtimeRequestIdentityAndMissingCorrelation(t *testing.T) {
	previousEntries, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Entries)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(previousEntries)}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"protected":{"cyber_policy":{"enabled":true,"ban_threshold":10,"window_minutes":1440}}}`}))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	c.Request.Header.Set("Upgrade", "websocket")
	c.Set("id", 1)
	c.Set(common.RequestIdKey, "realtime-identity")
	common.SetContextKey(c, constant.ContextKeyChannelId, 25)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "auto")
	common.SetContextKey(c, constant.ContextKeyAutoGroup, "protected")
	InitCyberPolicyRealtime(c)
	original := []byte(`{"type":"response.create","response": { "model":"gpt-test", "instructions":"unchanged" }, "extra":false}`)
	patched, err := PrepareCyberPolicyRealtimeRequest(c, original)
	require.NoError(t, err)
	require.NotEmpty(t, gjson.GetBytes(patched, "event_id").String())
	require.Equal(t, gjson.GetBytes(original, "response").Raw, gjson.GetBytes(patched, "response").Raw)
	var before, after map[string]any
	require.NoError(t, common.Unmarshal(original, &before))
	require.NoError(t, common.Unmarshal(patched, &after))
	delete(after, "event_id")
	require.Equal(t, before, after)
	provided := []byte(`{"type":"response.create", "event_id":"client-event", "response":{"model":"gpt-test"}}`)
	unchanged, err := PrepareCyberPolicyRealtimeRequest(c, provided)
	require.NoError(t, err)
	require.Equal(t, provided, unchanged)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "unmonitored")
	unchanged, err = PrepareCyberPolicyRealtimeRequest(c, original)
	require.NoError(t, err)
	require.Equal(t, original, unchanged)
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "protected")
	control := []byte(`{"type":"response.cancel"}`)
	unchanged, err = PrepareCyberPolicyRealtimeRequest(c, control)
	require.NoError(t, err)
	require.Equal(t, control, unchanged)

	previousDB := model.DB
	model.DB = nil
	t.Cleanup(func() { model.DB = previousDB })
	for _, payload := range []string{
		`{"type":"error","error":{"code":"cyber_policy"}}`,
		`{"type":"error","error":{"event_id":"unrelated","code":"cyber_policy"}}`,
		`{"type":"response.failed","response":{"id":"unknown","error":{"code":"cyber_policy"}}}`,
	} {
		require.NotPanics(t, func() { ObserveCyberPolicyPayload(c, []byte(payload)) }, "uncorrelated rejections never guess the latest request or touch the DB")
	}
}

func TestCyberPolicyAutoGroupAndEscapedProtocolMetadata(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CyberPolicyEvent{}))
	previous, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Entries)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(previous)}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"protected":{"cyber_policy":{"enabled":true,"ban_threshold":10,"window_minutes":1440}}}`}))
	user := model.User{Username: "auto-fixture", AffCode: "auto-fixture", Status: common.UserStatusEnabled, Role: common.RoleCommonUser}
	require.NoError(t, db.Create(&user).Error)
	for i, payload := range []string{`{"error":{"code":"cyber_policy"}}`, `{"error":{"code":"\u0043YB"}}`, `{"error":{"code":"cYbEr"}}`, `{"choices":[{"message":{"content":"CYB/Cyber"}}]}`} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set("id", user.Id)
		c.Set(common.RequestIdKey, string(rune('a'+i)))
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "auto")
		common.SetContextKey(c, constant.ContextKeyAutoGroup, "protected")
		common.SetContextKey(c, constant.ContextKeyChannelId, 25)
		ObserveCyberPolicyPayload(c, []byte(payload))
		ObserveCyberPolicyPayload(c, []byte(payload))
	}
	var events []model.CyberPolicyEvent
	require.NoError(t, db.Order("id").Find(&events).Error)
	require.Len(t, events, 3)
	assert.Equal(t, "protected", events[2].RouteGroup)
	assert.EqualValues(t, 3, events[2].TriggerCount)
}

func TestCyberPolicyNotificationFinalLeaseDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector = sqlite.Open(":memory:")
			if dialect != "sqlite" {
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dialect == "postgres" {
					dsn = os.Getenv("TEST_POSTGRES_DSN")
				}
				if dsn == "" {
					t.Skip("database fixture is not configured")
				}
				driver = mysql.Open(dsn)
				if dialect == "postgres" {
					driver = postgres.Open(dsn)
				}
			}
			db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: "cyber_lease_fixture_"}})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			previous := model.DB
			model.DB = db
			t.Cleanup(func() {
				assert.NoError(t, db.Migrator().DropTable(&model.CyberPolicyEvent{}))
				model.DB = previous
				assert.NoError(t, connection.Close())
			})
			require.NoError(t, db.AutoMigrate(&model.CyberPolicyEvent{}))
			now := time.Now().Unix()
			expired := model.CyberPolicyEvent{EventKey: strings.Repeat("b", 64), DeliveryState: "sending", Attempts: 5, LeaseUntil: now - 1, LeaseOwner: "lost-worker"}
			active := model.CyberPolicyEvent{EventKey: strings.Repeat("c", 64), DeliveryState: "sending", Attempts: 5, LeaseUntil: now + 300, LeaseOwner: "live-worker"}
			require.NoError(t, db.Create(&expired).Error)
			require.NoError(t, db.Create(&active).Error)
			require.NoError(t, RunCyberPolicyNotifications(context.Background(), "replacement"))
			require.NoError(t, db.First(&expired, expired.ID).Error)
			require.NoError(t, db.First(&active, active.ID).Error)
			assert.Equal(t, "failed", expired.DeliveryState)
			assert.Empty(t, expired.LeaseOwner)
			assert.Zero(t, expired.LeaseUntil)
			assert.Equal(t, 5, expired.Attempts)
			assert.Equal(t, "sending", active.DeliveryState)
			assert.Equal(t, "live-worker", active.LeaseOwner)
		})
	}
}

func TestCyberPolicyOrdinaryResponsesSkipDatabase(t *testing.T) {
	previousEntries, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Entries)
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"protected":{"cyber_policy":{"enabled":true,"ban_threshold":10,"window_minutes":1440}}}`}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(previousEntries)}))
	})
	previous := model.DB
	model.DB = nil
	t.Cleanup(func() { model.DB = previous })
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("id", 1)
	c.Set(common.RequestIdKey, "ordinary-fixture")
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "protected")
	common.SetContextKey(c, constant.ContextKeyChannelId, 25)
	for _, payload := range []string{
		`{"type":"response.output_text.delta","delta":"hello"}`,
		`{"choices":[{"message":{"content":"cyber_policy"}}]}`,
		`{"choices":[{"message":{"content":"CYB/Cyber"}}]}`,
		`{"input":[{"role":"user","content":"\u0063yber_policy"}]}`,
		`{"input":[{"role":"user","content":"CYB/Cyber"}]}`,
		`{"error":{"code":"rate_limit_exceeded","message":"A user mentioned cyber_policy"}}`,
	} {
		require.NotPanics(t, func() { ObserveCyberPolicyPayload(c, []byte(payload)) })
	}
}
