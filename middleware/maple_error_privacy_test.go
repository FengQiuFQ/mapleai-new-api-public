package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapleNativeErrorPresenterCannotPublishDiagnostics(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeOff)
	for _, enabled := range []bool{false, true} {
		system_setting.GetMapleShieldSetting().Enabled = enabled
		for _, status := range []int{http.StatusOK, http.StatusTooManyRequests, http.StatusBadGateway} {
			plugin := compileTaskRoutePlugin(t, genericTaskPluginSource+fmt.Sprintf(`
export const native = {error(ctx, error) { return {
  __status: %d,
  __headers: {Location: "https://operator-secret.invalid/result", "Retry-After": "7"},
  __body: {error: {code: "INVALID_REQUEST", message: "operator-secret"}, debug: "operator-secret", key: "sk-provider-secret-0123456789"}
}; }};`, status))
			response := mapleFuseServe(t, "/native/jobs", func(c *gin.Context) {
				c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{Plugin: plugin})
				c.Set(pluginruntime.ContextKeyRouteRequest, pluginruntime.RouteRequestContext{Path: "/native/jobs", Method: http.MethodPost})
				require.True(t, RespondTaskPluginError(c, &dto.TaskError{Code: "rate_limit_exceeded", Message: "operator-secret", StatusCode: http.StatusTooManyRequests}))
			})
			assert.Equal(t, status, response.Code)
			assert.Empty(t, response.Header().Get("Location"))
			assert.Equal(t, "7", response.Header().Get("Retry-After"))
			assert.Contains(t, response.Body.String(), "Too many requests")
			assert.Contains(t, response.Body.String(), "rate_limit_exceeded")
			assert.Contains(t, response.Body.String(), "req-fuse")
			for _, value := range []string{"operator-secret", "sk-provider", "debug", "INVALID_REQUEST"} {
				assert.NotContains(t, response.Body.String(), value)
			}
		}
	}
}

func TestMapleNativeTaskFailureAndRetryHeadersAreProjected(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeOff)
	system_setting.GetMapleShieldSetting().Enabled = false
	response := mapleFuseServe(t, "/native/jobs", func(c *gin.Context) {
		require.NoError(t, WriteNativeTaskReply(c, http.StatusOK, map[string]any{
			"__status":  http.StatusOK,
			"__headers": map[string]any{"Retry-After": "https://operator-secret.invalid", "Location": "https://operator-secret.invalid"},
			"__body":    map[string]any{"message": "temporary failure", "raw": "operator-secret"},
		}, true))
	})
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Empty(t, response.Header().Get("Location"))
	assert.Empty(t, response.Header().Get("Retry-After"))
	assert.Contains(t, response.Body.String(), "error")
	assert.NotContains(t, response.Body.String(), "operator-secret")
	// A renderer cannot turn a 4xx hook diagnostic into a user-visible endpoint.
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/native/jobs", nil)
	c.Set(common.RequestIdKey, "native-local")
	abortTaskPluginRouteErrorDetail(c, http.StatusBadRequest, "contact https://operator-secret.invalid with sk-provider-secret-0123456789")
	assert.NotContains(t, recorder.Body.String(), "operator-secret")
	assert.NotContains(t, recorder.Body.String(), "sk-provider")
	for _, failed := range []bool{false, true} {
		response := mapleFuseServe(t, "/native/jobs", func(c *gin.Context) {
			require.NoError(t, WriteNativeTaskReply(c, http.StatusOK, map[string]any{
				"__status": http.StatusTooManyRequests, "__headers": map[string]any{"Retry-After": "7"},
				"__body": map[string]any{"raw": "operator-secret"},
			}, failed))
		})
		assert.Equal(t, http.StatusTooManyRequests, response.Code)
		assert.Equal(t, "7", response.Header().Get("Retry-After"))
		assert.Contains(t, response.Body.String(), "Too many requests")
		assert.NotContains(t, response.Body.String(), "operator-secret")
	}
}

func TestMapleNativeTaskPollingRetainsFailedLifecycleAndSuccessfulBatchEntries(t *testing.T) {
	setupTaskPluginRouteDB(t)
	mapleFuseTestSetup(t, system_setting.MapleShieldModeOff)
	system_setting.GetMapleShieldSetting().Enabled = false
	plugin := compileTaskRoutePlugin(t, sharedRouteTestPluginSource("failed-poll-probe", `["probe-model"]`, `[
		{method: "GET", path: "/suno/fetch/:task_id", type: "query", render: "show"},
		{method: "POST", path: "/suno/fetch", type: "dynamic", decode: "fetchJobs", render: "show"}
	]`, `show(ctx, tasks) {
		function entry(task) { return {task_id: task.task_id, status: task.status, fail_reason: task.fail_reason, data: task.data || null, debug: task.status === "FAILURE" ? "open /srv/render/config.yaml" : "success-extension"}; }
		return {code: "success", message: "", data: Array.isArray(tasks) ? tasks.map(entry) : entry(tasks), debug: "operator-secret"};
	},`))
	insertTaskPluginRouteTask(t, &model.Task{TaskID: "task_failed", UserId: 7, Platform: "failed-poll-probe", Status: model.TaskStatusFailure,
		FailReason: "open /srv/render/config.yaml: no such file or directory", Data: []byte(`{"raw":"operator-secret"}`)})
	insertTaskPluginRouteTask(t, &model.Task{TaskID: "task_ok", UserId: 7, Platform: "failed-poll-probe", Status: model.TaskStatusSuccess,
		Data: []byte(`{"url":"https://cdn.example/result.mp3"}`)})
	router := sharedTaskPluginRouteRouter(t, plugin)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/suno/fetch/task_failed", ""},
		{http.MethodPost, "/suno/fetch", `{"ids":["task_failed","task_ok"]}`},
	} {
		response := performSharedRouteRequest(router, tc.method, tc.path, tc.body)
		assert.Equal(t, http.StatusOK, response.Code)
		assert.Contains(t, response.Body.String(), `"task_id":"task_failed"`)
		assert.Contains(t, response.Body.String(), `"status":"FAILURE"`)
		assert.NotContains(t, response.Body.String(), "operator-secret")
		var body struct {
			Data any `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		failed := body.Data
		if tc.method == http.MethodPost {
			entries, ok := body.Data.([]any)
			require.True(t, ok)
			require.Len(t, entries, 2)
			failed = entries[0]
			assert.Equal(t, map[string]any{"task_id": "task_ok", "status": "SUCCESS", "fail_reason": "", "data": map[string]any{"url": "https://cdn.example/result.mp3"}, "debug": "success-extension"}, entries[1])
		}
		encoded, err := common.Marshal(failed)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), "/srv/")
		assert.NotContains(t, string(encoded), "debug")
		assert.NotContains(t, string(encoded), "data")
	}
}

func TestMapleFuseErrorsRemainPrivateWithSuccessScanDisabled(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeOff)
	for _, enabled := range []bool{false, true} {
		system_setting.GetMapleShieldSetting().Enabled = enabled
		for _, stream := range []bool{false, true} {
			response := mapleFuseServe(t, "/v1/responses", func(c *gin.Context) {
				c.Header("Retry-After", "operator-secret")
				c.Header("X-Ratelimit-Remaining-Requests", "operator-secret")
				c.Header("Server", "operator-secret")
				body := `{"error":{"message":"temporary failure"},"cause":{"body":"operator-secret"},"headers":{"Authorization":"operator-secret"}}`
				if stream {
					c.Header("Content-Type", "text/event-stream")
					body = "event: response.failed\nid: operator-secret\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_1\",\"status\":\"failed\",\"error\":{\"message\":\"temporary failure\"},\"cause\":\"operator-secret\"},\"raw_body\":\"operator-secret\"}\n\n"
				} else {
					c.Status(http.StatusBadGateway)
				}
				_, _ = c.Writer.Write([]byte(body[:len(body)/2]))
				c.Writer.Flush()
				_, _ = c.Writer.Write([]byte(body[len(body)/2:]))
			})
			assert.NotContains(t, response.Body.String(), "operator-secret", "enabled=%v stream=%v", enabled, stream)
			assert.Contains(t, response.Body.String(), "error")
			assert.Contains(t, response.Body.String(), "req-fuse")
			assert.Empty(t, response.Header().Get("Server"))
			assert.Empty(t, response.Header().Get("Retry-After"))
			assert.Empty(t, response.Header().Get("X-Ratelimit-Remaining-Requests"))
			if stream {
				assert.Equal(t, http.StatusOK, response.Code)
				assert.True(t, strings.HasPrefix(response.Body.String(), "event: response.failed\n"))
			} else {
				assert.Equal(t, http.StatusBadGateway, response.Code)
			}
		}
	}
}
