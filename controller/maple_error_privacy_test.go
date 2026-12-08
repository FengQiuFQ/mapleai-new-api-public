package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPluginProtocolErrorsUsePublicProtocolEnvelope(t *testing.T) {
	for _, path := range []string{"/v1/responses", "/v1/messages", "/v1beta/models/model:generateContent"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, path, nil)
			c.Set(common.RequestIdKey, "protocol-local")
			respondPluginProtocolError(c, http.StatusBadRequest, "invalid_request", "failure at https://operator-secret.invalid with sk-provider-secret-0123456789")
			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Contains(t, recorder.Body.String(), "protocol-local")
			for _, secret := range []string{"operator-secret", "sk-provider", "new_api_error"} {
				assert.NotContains(t, recorder.Body.String(), secret)
			}
			if path == "/v1/messages" {
				assert.Contains(t, recorder.Body.String(), `"type":"error"`)
			}
		})
	}
}

func TestResponsesWebSocketErrorDropsNestedProviderDiagnostics(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		message := `{"type":"error","status":429,"error":{"code":"rate_limit_exceeded","type":"rate_limit_error","message":"retry later","cause":{"key":"sk-provider-secret-0123456789"}},"debug":{"operator":"operator-secret","url":"https://relay-a.test/real-path"}}`
		assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(message)))
	})
	// Privacy and accounting do not need a sample in the shared model-square collector.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"perf_metrics_setting.enabled": "false"}))
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
	event := readResponsesWSTestEvent(t, fixture.client)
	data, err := common.Marshal(event)
	require.NoError(t, err)
	for _, secret := range []string{"operator-secret", "relay-a.test", "real-path", "sk-provider-secret", "cause", "debug"} {
		assert.NotContains(t, string(data), secret)
	}
	assert.Equal(t, float64(http.StatusTooManyRequests), event["status"])
	assert.Contains(t, string(data), "responses-ws-billing")
	fixture.closeAndWait(t)
	waitResponsesWSPrivacyRefund(t, fixture)
	assertResponsesWSAccounting(t, fixture, nil)
}

func TestResponsesWebSocketRejectsProviderClaimToLocalError(t *testing.T) {
	fixture := newResponsesWSBillingTest(t, `tier("request", fixed(0.002))`, func(ws *websocket.Conn, _ *http.Request) {
		if _, _, err := ws.ReadMessage(); !assert.NoError(t, err) {
			return
		}
		assert.NoError(t, ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","status":400,"error":{"code":"INVALID_REQUEST","message":"group balance is 73 credits"}}`)))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"perf_metrics_setting.enabled": "false"}))
	require.NoError(t, fixture.client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"ws-billing","input":"hi"}`)))
	event := readResponsesWSTestEvent(t, fixture.client)
	assert.Equal(t, float64(http.StatusServiceUnavailable), event["status"])
	assert.Equal(t, "UPSTREAM_UNAVAILABLE", event["error"].(map[string]any)["code"])
	assert.NotContains(t, event["error"].(map[string]any)["message"], "73 credits")
	fixture.closeAndWait(t)
	waitResponsesWSPrivacyRefund(t, fixture)
	assertResponsesWSAccounting(t, fixture, nil)
}

func waitResponsesWSPrivacyRefund(t *testing.T, fixture *responsesWSBillingTest) {
	t.Helper()
	// BillingSession.Refund owns a background transaction after the socket worker
	// has returned. Observe its committed balances before releasing this database.
	require.Eventually(t, func() bool {
		var token model.Token
		var user model.User
		return model.DB.First(&token, fixture.token.Id).Error == nil &&
			model.DB.First(&user, fixture.user.Id).Error == nil &&
			token.RemainQuota == 3000 && token.UsedQuota == 0 &&
			user.Quota == 100000 && user.UsedQuota == 0
	}, 3*time.Second, time.Millisecond)
}

func TestFailedTaskPollingDropsProviderDiagnosticsWithShieldOff(t *testing.T) {
	task := setupGenericTaskTest(t)
	previous := *system_setting.GetMapleShieldSetting()
	system_setting.GetMapleShieldSetting().Enabled = false
	t.Cleanup(func() { *system_setting.GetMapleShieldSetting() = previous })
	task.Status = model.TaskStatusFailure
	task.FailReason = "request failed at https://operator.invalid/path?key=sk-private-0123456789"
	task.Data = []byte(`{"error":{"cause":"operator-secret"},"headers":{"Authorization":"operator-secret"}}`)
	task.PrivateData.ResultURL = "https://operator.invalid/result"
	require.NoError(t, model.DB.Save(task).Error)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("id", task.UserId) })
	router.GET("/v1/tasks/:key", GetTask)
	router.GET("/v1/video/tasks/:task_id", func(c *gin.Context) {
		require.Nil(t, relay.RelayTaskFetch(c, relayconstant.RelayModeVideoFetchByID))
	})
	for _, path := range []string{"/v1/tasks/" + task.TaskID, "/v1/video/tasks/" + task.TaskID} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Contains(t, recorder.Body.String(), task.TaskID)
		assert.Contains(t, recorder.Body.String(), string(model.TaskStatusFailure))
		for _, secret := range []string{"operator.invalid", "operator-secret", "sk-private", "Authorization", "cause"} {
			assert.NotContains(t, recorder.Body.String(), secret, "path=%s", path)
		}
	}
}
