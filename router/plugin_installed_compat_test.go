package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInstalledConsolePluginCannotShadowPageButKeepsVendorRoute(t *testing.T) {
	for _, key := range []string{"connect", "referral", "service-status"} {
		t.Run(key, func(t *testing.T) {
			plugin, err := jsplugin.CompileInstalledPlugin(routerPluginSource(key, "1.0.0", `[
				{method: "POST", path: "/vendor/jobs", type: "submit"}
			]`), jsplugin.Options{Key: key})
			require.NoError(t, err)
			outer := newOuterPluginTestEngine()
			outer.GET("/"+key, func(c *gin.Context) { c.String(http.StatusOK, "console") })
			registry := jsplugin.NewRegistry()
			require.NoError(t, registry.ReplaceOverrides([]*jsplugin.LoadedPlugin{plugin}))
			handlers := testPluginRouteHandlers(func(c *gin.Context, _ *jsplugin.RoutingGeneration, binding jsplugin.RouteBinding) {
				c.String(http.StatusOK, binding.Plugin.Meta.Key)
			})
			require.NoError(t, registry.SetGenerationPreparer(newPluginGenerationBuilder(outer.Routes(), nil, handlers).prepare))
			outer.NoRoute((&pluginRouteDispatcher{registry: registry}).dispatch,
				func(c *gin.Context) { c.String(http.StatusOK, "console-fallback") })
			assert.Equal(t, "console", performPluginRequest(outer, http.MethodGet, "/"+key).Body.String())
			assert.Equal(t, "console-fallback", performPluginRequest(outer, http.MethodPost, "/"+key+"/vendor/jobs").Body.String())
			assert.Equal(t, key, performPluginRequest(outer, http.MethodPost, "/vendor/jobs").Body.String())
			loaded, ok := registry.Get(key)
			require.True(t, ok)
			assert.Same(t, plugin, loaded)
			require.Empty(t, registry.RoutingErrors())
			require.Len(t, registry.Generation().SkippedRoutes(), 1)
			assert.Equal(t, "reserved_namespace", registry.Generation().SkippedRoutes()[0].Reason)
		})
	}
}

func TestInstalledPluginConsoleRouteKeepsOnlySafePinnedCopy(t *testing.T) {
	plugin, err := jsplugin.CompileInstalledPlugin(routerPluginSource("legacy-page", "1.0.0", `[
		{method: "POST", path: "/connect/jobs", type: "submit"}
	]`), jsplugin.Options{Key: "legacy-page"})
	require.NoError(t, err)
	outer, registry := newPluginRouterTest(t, []*jsplugin.LoadedPlugin{plugin}, nil)
	outer.NoRoute((&pluginRouteDispatcher{registry: registry}).dispatch,
		func(c *gin.Context) { c.String(http.StatusOK, "console-fallback") })
	assert.Equal(t, "console-fallback", performPluginRequest(outer, http.MethodPost, "/connect/jobs").Body.String())
	assert.Equal(t, "legacy-page", performPluginRequest(outer, http.MethodPost, "/legacy-page/connect/jobs").Body.String())
	require.Len(t, registry.Generation().SkippedRoutes(), 1)
	assert.Equal(t, "/connect/jobs", registry.Generation().SkippedRoutes()[0].Route.Path)
}

func TestInstalledPluginHistoricalNativeVideoQueryKeepsRenderer(t *testing.T) {
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Task{}))
	require.NoError(t, model.DB.Create(&model.Channel{Id: 19, Type: constant.ChannelTypeTaskPlugin, Key: "fixture", Status: common.ChannelStatusEnabled, Name: "legacy", Models: "legacy-video", Group: "default"}).Error)
	require.NoError(t, model.DB.Create(&model.User{Id: 93, Username: "legacy-fetch-user", Status: common.UserStatusEnabled, Group: "default", Quota: 100}).Error)
	require.NoError(t, model.DB.Create(&model.Token{UserId: 93, Key: "legacyfetch", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}).Error)
	plugin, err := jsplugin.CompileInstalledPlugin(`
export const meta = {apiVersion:1,key:"legacy-page",name:"Legacy",version:"1.0.0",author:{name:"Test"},models:["legacy-video"],fetchMode:"per_task",protocols:["openai_video"],routes:[
  {method:"POST",path:"/connect/jobs",type:"submit",decode:"decode",render:"status"},
  {method:"GET",path:"/v1/videos/:task_id",type:"query",render:"status"}
]};
export const native = {decode:function(ctx){return {kind:"submit",model:"legacy-video",requestBody:ctx.body.value};},status:function(ctx,task){return {format:"legacy-native",id:task.task_id};}};
export const protocols = {openai_video:{decodeRequest:function(ctx){return {kind:"submit",model:ctx.model,requestBody:ctx.body.value};},render:function(){return {object:"video"};}}};
export function buildSubmitRequest(){return {}} export function parseSubmitResponse(){return {}}
export function buildQueryRequest(){return {}} export function parseTaskResult(){return {}}
export function listArtifacts(){return []} export function buildContentRequest(){return {}}
`, jsplugin.Options{Key: "legacy-page"})
	require.NoError(t, err)
	for taskID, requestPath := range map[string]string{
		"task_historical_native": "/connect/jobs",
		"task_historical_pinned": "/legacy-page/connect/jobs",
		"task_standard_video":    "/v1/videos",
	} {
		task := &model.Task{
			TaskID: taskID, Platform: constant.TaskPlatform("legacy-page"), UserId: 93, ChannelId: 19,
			Group: "default", Status: model.TaskStatusSuccess, Progress: "100%",
			Properties: model.Properties{OriginModelName: "legacy-video"},
			PrivateData: model.TaskPrivateData{Execution: &model.TaskExecutionSnapshot{
				RequestPath: requestPath, TaskPlugin: &model.TaskPluginSnapshot{Key: "legacy-page"},
			}},
		}
		require.NoError(t, model.DB.Create(task).Error)
	}
	engine := gin.New()
	SetVideoRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	registry := jsplugin.NewRegistry()
	require.NoError(t, registry.ReplaceOverrides([]*jsplugin.LoadedPlugin{plugin}))
	require.NoError(t, registry.SetGenerationPreparer(newPluginGenerationBuilder(engine.Routes(), nil, productionPluginRouteHandlers).prepare))
	previousRegistry := defaultPluginDispatcher.registry
	previousDefaultRegistry := jsplugin.DefaultRegistry
	defaultPluginDispatcher.registry = registry
	jsplugin.DefaultRegistry = registry
	t.Cleanup(func() {
		defaultPluginDispatcher.registry = previousRegistry
		jsplugin.DefaultRegistry = previousDefaultRegistry
	})
	for _, taskID := range []string{"task_historical_native", "task_historical_pinned", "task_standard_video"} {
		request := httptest.NewRequest(http.MethodGet, "/v1/videos/"+taskID, nil)
		request.Header.Set("Authorization", "Bearer sk-legacyfetch")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var response map[string]any
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		if taskID == "task_standard_video" {
			assert.Equal(t, "video", response["object"])
			assert.NotContains(t, response, "format")
		} else {
			assert.Equal(t, "legacy-native", response["format"], taskID)
			assert.Equal(t, taskID, response["id"])
		}
	}
}
