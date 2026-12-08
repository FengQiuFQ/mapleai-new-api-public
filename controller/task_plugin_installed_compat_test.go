package controller

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSyncInstalledConsolePluginRestoresFromDatabaseWithoutIncumbent(t *testing.T) {
	setupTaskPluginControllerTest(t)
	previousRegistry := jsplugin.DefaultRegistry
	jsplugin.DefaultRegistry = jsplugin.NewRegistry()
	t.Cleanup(func() { jsplugin.DefaultRegistry = previousRegistry })
	for _, key := range []string{"connect", "referral", "service-status"} {
		source := taskPluginControllerModelSource(key, "1.0.0", "legacy-"+key)
		require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
			Key: key, APIVersion: 1, Version: "1.0.0", Source: model.LongText(source),
			SourceHash: fmt.Sprintf("%x", sha256.Sum256([]byte(source))), Enabled: true,
		}))
		cleanupTaskPluginControllerRuntime(t, key)
	}
	require.NoError(t, SyncTaskPluginsOnceContext(context.Background()))
	for _, key := range []string{"connect", "referral", "service-status"} {
		plugin, found := jsplugin.DefaultRegistry.Get(key)
		require.True(t, found, "fresh-process sync must retain %s", key)
		assert.Equal(t, "1.0.0", plugin.Meta.Version)
		byModel, found := jsplugin.DefaultRegistry.Generation().GetByModel("legacy-" + key)
		require.True(t, found)
		assert.Same(t, plugin, byModel)
	}
	assert.Empty(t, jsplugin.DefaultRegistry.RoutingErrors())
}

func TestInstalledConsolePluginKeepsManagementLifecycle(t *testing.T) {
	setupTaskPluginControllerTest(t)
	previousRegistry := jsplugin.DefaultRegistry
	jsplugin.DefaultRegistry = jsplugin.NewRegistry()
	t.Cleanup(func() { jsplugin.DefaultRegistry = previousRegistry })
	const key = "connect"
	cleanupTaskPluginControllerRuntime(t, key)
	for _, version := range []string{"1.0.0", "2.0.0"} {
		source := taskPluginControllerModelSource(key, version, "legacy-connect")
		require.NoError(t, model.SaveTaskPlugin(&model.TaskPlugin{
			Key: key, APIVersion: 1, Version: version, Source: model.LongText(source),
			SourceHash: fmt.Sprintf("%x", sha256.Sum256([]byte(source))), Enabled: false,
		}))
	}
	item := listTaskPluginItem(t, key)
	assert.Equal(t, []string{"legacy-connect"}, item.Meta.Models)
	for _, request := range []struct {
		method, path, body string
		handler            gin.HandlerFunc
	}{
		{http.MethodGet, "/api/plugin/task/connect", "", GetTaskPlugin},
		{http.MethodPost, "/api/plugin/task/connect/dryrun", `{"hook":"buildSubmitRequest","args":[]}`, DryRunTaskPlugin},
		{http.MethodPost, "/api/plugin/task/connect/status", `{"enabled":true}`, SetTaskPluginStatus},
		{http.MethodPost, "/api/plugin/task/connect/activate", `{"version":"1.0.0"}`, ActivateTaskPlugin},
	} {
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Params = gin.Params{{Key: "key", Value: key}}
		context.Request = httptest.NewRequest(request.method, request.path, strings.NewReader(request.body))
		context.Request.Header.Set("Content-Type", "application/json")
		request.handler(context)
		assert.Contains(t, recorder.Body.String(), `"success":true`, request.path)
	}
	loaded, found := jsplugin.DefaultRegistry.Get(key)
	require.True(t, found)
	assert.Equal(t, "1.0.0", loaded.Meta.Version)
}

func TestInstalledConsoleCompatibilityDoesNotPermitNewUploads(t *testing.T) {
	setupTaskPluginControllerTest(t)
	for _, key := range []string{"connect", "referral", "service-status"} {
		source := taskPluginControllerModelSource(key, "1.0.0", "legacy-"+key)
		body, err := common.Marshal(map[string]string{"source": source})
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(recorder)
		context.Request = httptest.NewRequest(http.MethodPost, "/api/plugin/task", strings.NewReader(string(body)))
		context.Request.Header.Set("Content-Type", "application/json")
		UploadTaskPlugin(context)
		assert.Contains(t, recorder.Body.String(), `"success":false`)
		assert.Contains(t, recorder.Body.String(), "reserved path segment")
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.TaskPlugin{}).Count(&count).Error)
	assert.Zero(t, count)
}
