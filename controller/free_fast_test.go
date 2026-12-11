package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	appTypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCyberPolicyCatalogRejectsInvalidSettings(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}, &model.Channel{}, &model.User{}, &model.AuditLog{}, &model.SystemTask{}))
	for _, policy := range []appTypes.CyberPolicySettings{
		{Enabled: true, BanThreshold: 0, WindowMinutes: 1440},
		{Enabled: true, BanThreshold: 10001, WindowMinutes: 1440},
		{Enabled: true, BanThreshold: 5, WindowMinutes: 0},
		{Enabled: true, BanThreshold: 5, WindowMinutes: 43201},
		{Enabled: true, BanThreshold: 5, WindowMinutes: 1440, NotifyEvery: -1},
		{Enabled: true, BanThreshold: 5, WindowMinutes: 1440, NotifyEvery: 10001},
	} {
		document := currentGroupCatalog()
		for index := range document.Groups {
			if document.Groups[index].Value == "default" {
				document.Groups[index].CyberPolicy = &policy
			}
		}
		ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
		UpdateGroupCatalog(ctx)
		require.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.Nil(t, system_setting.GetGroupDisplay("default").CyberPolicy)
		assert.Equal(t, document.Revision, currentGroupCatalog().Revision, "invalid policies leave the saved catalog unchanged")
	}
}

func TestFreeFastCatalogPreservesLegacyFieldsAndHidesChannelIDs(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	db := model.DB
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Channel{}, &model.User{}, &model.AuditLog{}, &model.SystemTask{}))
	require.NoError(t, db.Create(&model.Channel{Id: 11, Name: "Standard route", Group: "default", Key: "private-fixture"}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 12, Name: "Other route", Group: "vip"}).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"default":{"platform":"openai","label":"Standard","free_fast_enabled":true,"free_fast_channel_ids":[11],"cyber_policy":{"enabled":true,"ban_threshold":5,"window_minutes":1440,"notify_every":1,"notify_on_ban":true}}}`}))
	ctx, recorder := newAuthenticatedContext(t, http.MethodGet, "/api/channel/group-catalog", nil, 1)
	GetGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "private-fixture")
	var catalog struct {
		Data struct {
			Channels []map[string]any `json:"channels"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &catalog))
	require.Len(t, catalog.Data.Channels, 2)
	assert.Len(t, catalog.Data.Channels[0], 3)

	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	GetUserGroups(ctx)
	assert.NotContains(t, recorder.Body.String(), "free_fast_channel_ids")
	assert.NotContains(t, recorder.Body.String(), "cyber_policy")
	assert.NotContains(t, recorder.Body.String(), "ban_threshold")
	var groups struct {
		Data map[string]map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &groups))
	assert.Equal(t, true, groups.Data["default"]["free_fast_enabled"])
	assert.Equal(t, "14:00", groups.Data["default"]["free_fast_start_time"])
	assert.Equal(t, "17:00", groups.Data["default"]["free_fast_end_time"])

	encoded, err := common.Marshal(currentGroupCatalog())
	require.NoError(t, err)
	var legacy map[string]any
	require.NoError(t, common.Unmarshal(encoded, &legacy))
	for _, raw := range legacy["groups"].([]any) {
		row := raw.(map[string]any)
		for _, field := range []string{"free_fast_enabled", "free_fast_start_time", "free_fast_end_time", "free_fast_channel_ids", "cyber_policy"} {
			delete(row, field)
		}
	}
	ctx, recorder = newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", legacy, 1)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	display := system_setting.GetGroupDisplay("default")
	assert.True(t, display.FreeFastEnabled)
	assert.Equal(t, []int{11}, display.FreeFastChannelIDs)
	require.NotNil(t, display.CyberPolicy)
	assert.True(t, display.CyberPolicy.Enabled, "legacy catalog saves preserve private enforcement settings")
	assert.Equal(t, 5, display.CyberPolicy.BanThreshold)

	document := currentGroupCatalog()
	document.Groups[0].FreeFastEnabled = false
	document.Groups[0].FreeFastChannelIDs = []int{12}
	ctx, recorder = newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusBadRequest, recorder.Code, "reject a channel from another group")
	document.Groups[0].FreeFastChannelIDs = []int{11}
	ctx, recorder = newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.False(t, system_setting.GetGroupDisplay("default").FreeFastEnabled)

	encoded, err = common.Marshal(currentGroupCatalog())
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(encoded, &legacy))
	for _, raw := range legacy["groups"].([]any) {
		row := raw.(map[string]any)
		if row["value"] == "default" {
			row["free_fast_enabled"] = true
			row["free_fast_channel_ids"] = []int{}
			row["free_fast_start_time"] = "13:30"
			row["free_fast_end_time"] = "18:05"
		}
	}
	ctx, recorder = newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", legacy, 1)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	display = system_setting.GetGroupDisplay("default")
	assert.True(t, display.FreeFastEnabled)
	assert.Empty(t, display.FreeFastChannelIDs, "explicit empty selection includes all group channels")
	assert.Equal(t, "13:30", display.FreeFastStartTime)
	assert.Equal(t, "18:05", display.FreeFastEndTime)
}

func TestFreeFastScheduleSnapshotsSelectedChannelAndResetsOnRetry(t *testing.T) {
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"standard":{"free_fast_enabled":true,"free_fast_channel_ids":[11]},"overnight":{"free_fast_enabled":true,"free_fast_start_time":"22:30","free_fast_end_time":"02:15"}}`}))
	for _, tc := range []struct {
		group, at string
		channel   int
		want      bool
	}{
		{"standard", "2026-12-09T05:59:59Z", 11, false},
		{"standard", "2026-12-09T06:00:00Z", 11, true},
		{"standard", "2026-12-09T08:59:59Z", 11, true},
		{"standard", "2026-12-09T09:00:00Z", 11, false},
		{"standard", "2026-12-09T07:00:00Z", 12, false},
		{"disabled", "2026-12-09T07:00:00Z", 11, false},
		{"overnight", "2026-12-09T14:29:59Z", 11, false},
		{"overnight", "2026-12-09T14:30:00Z", 11, true},
		{"overnight", "2026-12-09T18:14:59Z", 11, true},
		{"overnight", "2026-12-09T18:15:00Z", 11, false},
	} {
		t.Run(tc.group+tc.at, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tc.at)
			require.NoError(t, err)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			common.SetContextKey(ctx, constant.ContextKeyChannelId, tc.channel)
			info := &relaycommon.RelayInfo{UsingGroup: tc.group, StartTime: at}
			info.InitChannelMeta(ctx)
			assert.Equal(t, tc.want, info.FreeFastEligible)
			info.ObserveResponseServiceTier([]byte(`{"service_tier":"priority"}`), "service_tier")
			info.UsingGroup = "disabled"
			info.InitChannelMeta(ctx)
			assert.Empty(t, info.ResponseServiceTier)
			assert.False(t, info.FreeFastEligible)
		})
	}
	for _, value := range []string{
		`{"route":{"free_fast_start_time":"9:00"}}`,
		`{"route":{"free_fast_start_time":"24:00"}}`,
		`{"route":{"free_fast_start_time":"17:00","free_fast_end_time":"17:00"}}`,
		`{"route":{"free_fast_channel_ids":[0]}}`,
		`{"route":{"free_fast_channel_ids":[1,1]}}`,
	} {
		assert.Error(t, system_setting.ValidateGroupCatalogEntries(value))
	}
}

func TestFreeFastResponseEvidenceAndLogMetadata(t *testing.T) {
	previousTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = previousTimeout })
	for _, stream := range []bool{false, true} {
		for _, protocol := range []string{"chat", "responses"} {
			for _, tier := range []string{"priority", "default", "", "upstream.example"} {
				t.Run(protocol+"/"+tier+"/"+map[bool]string{false: "json", true: "sse"}[stream], func(t *testing.T) {
					ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
					ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					info := &relaycommon.RelayInfo{OriginModelName: "gpt-test", StartTime: time.Now(), DisablePing: true, FreeFastEligible: true, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-test"}}
					tierField := ""
					if tier != "" {
						tierField = `,"service_tier":"` + tier + `"`
					}
					body := `{"id":"chatcmpl-1","model":"gpt-test","choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}` + tierField + `}`
					if protocol == "responses" {
						body = `{"id":"resp-1","model":"gpt-test","status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}` + tierField + `}`
					}
					contentType := "application/json"
					if stream {
						contentType = "text/event-stream"
						if protocol == "responses" {
							body = `{"type":"response.completed","response":` + body + `}`
						} else {
							body = `{"id":"chatcmpl-1","model":"gpt-test","choices":[{"index":0,"delta":{"content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}` + tierField + `}`
						}
						body = "data: " + body + "\n\ndata: [DONE]\n\n"
					}
					response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body))}
					var apiErr *types.NewAPIError
					var usage *dto.Usage
					switch {
					case protocol == "responses" && stream:
						usage, apiErr = openai.OaiResponsesStreamHandler(ctx, info, response)
					case protocol == "responses":
						usage, apiErr = openai.OaiResponsesHandler(ctx, info, response)
					case stream:
						usage, apiErr = openai.OaiStreamHandler(ctx, info, response)
					default:
						usage, apiErr = openai.OpenaiHandler(ctx, info, response)
					}
					require.Nil(t, apiErr)
					require.NotNil(t, usage)
					want := tier
					if tier == "upstream.example" {
						want = ""
					}
					assert.Equal(t, want, info.ResponseServiceTier)
					other := service.GenerateTextOtherInfo(ctx, info, 1, 1, 1, 0, 1, 0, 1).Snapshot()
					assert.Equal(t, true, other["fast_free"], "the configured request snapshot does not require a tier echo")
					assert.NotContains(t, other, "free_fast_channel_ids")
					info.FreeFastEligible = false
					other = service.GenerateTextOtherInfo(ctx, info, 1, 1, 1, 0, 1, 0, 1).Snapshot()
					assert.NotContains(t, other, "fast_free", "priority alone does not imply the free offer")
				})
			}
		}
	}
}
