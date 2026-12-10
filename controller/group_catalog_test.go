package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func preserveGroupCatalog(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	originalOptions := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalOptions
		common.OptionMapRWMutex.Unlock()
	})
	settings := config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting)
	original, err := common.Marshal(settings.Entries)
	require.NoError(t, err)
	originalHidden, err := common.Marshal(settings.AutoHidden)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(original), "group_catalog.auto_hidden": string(originalHidden)}))
	})
}

func TestGroupVisibilityHysteresisAndPublicDiscovery(t *testing.T) {
	setupSecurityEnrollmentTest(t)
	db := model.DB
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"default":{"platform":"openai","label":"Standard"},"vip":{"platform":"openai","label":"Other"}}`, "group_catalog.auto_hidden": `{}`}))
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.SubsiteGroupConfig{}, &model.GroupNotificationHealthMetric{}, &model.SystemTask{}, &model.ServiceStatusMetric{}, &model.ServiceStatusFlushReceipt{}))
	require.NoError(t, db.Create(&[]model.Channel{{Id: 11, Group: "default", Name: "Route A"}, {Id: 12, Group: "vip", Name: "Route B"}}).Error)
	require.NoError(t, db.Create(&[]model.Ability{{Group: "default", Model: "shared-model", ChannelId: 11, Enabled: true}, {Group: "vip", Model: "shared-model", ChannelId: 12, Enabled: true}}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)
	ctx := context.Background()
	anchor := time.Date(2026, 12, 9, 6, 0, 0, 0, time.UTC).Unix()
	for elapsed := int64(0); elapsed <= 600; elapsed += 30 {
		now := anchor + elapsed
		require.NoError(t, model.UpsertGroupNotificationHealthMetric(ctx, &model.GroupNotificationHealthMetric{GroupName: "default", MinuteTs: now - now%60, SourceID: "visibility-test", RequestCount: 5}))
		require.NoError(t, service.RefreshGroupVisibility(ctx, now))
		assert.Equal(t, elapsed < 600, service.IsGroupPubliclyVisible("default"))
		assert.True(t, service.IsGroupPubliclyVisible("vip"), "no traffic does not imply unavailability")
	}
	assert.True(t, service.IsUserSelectableGroup("", "default"), "discovery does not revoke existing API keys")
	assert.False(t, service.IsGroupPubliclyVisible("default"))
	assert.True(t, service.IsGroupPubliclyVisibleForTenant(99, "default"), "main-site failure does not hide another tenant")
	var stored model.Option
	require.NoError(t, db.Where(map[string]any{"key": "group_catalog.auto_hidden"}).First(&stored).Error)
	assert.Contains(t, stored.Value, `"0:default":true`)
	assert.False(t, system_setting.GetGroupDisplay("default").Hidden, "automatic visibility does not overwrite manual configuration")

	for _, handler := range []gin.HandlerFunc{GetUserGroups, GetPricing, GetMapleServiceStatus} {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/discovery", nil)
		handler(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var response map[string]common.RawMessage
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
		if _, pricing := response["usable_group"]; pricing {
			var groups map[string]string
			require.NoError(t, common.Unmarshal(response["usable_group"], &groups))
			assert.NotContains(t, groups, "default")
		} else if string(response["data"])[0] == '{' {
			var data map[string]common.RawMessage
			require.NoError(t, common.Unmarshal(response["data"], &data))
			if _, status := data["groups"]; status {
				var report perfmetrics.ServiceStatus
				require.NoError(t, common.Unmarshal(response["data"], &report))
				for _, group := range report.Groups {
					assert.NotEqual(t, "default", group.Group)
				}
			} else {
				assert.NotContains(t, data, "default")
			}
		}
	}

	require.NoError(t, db.Where("group_name = ?", "default").Delete(&model.GroupNotificationHealthMetric{}).Error)
	require.NoError(t, service.RefreshGroupVisibility(ctx, anchor+630))
	assert.False(t, service.IsGroupPubliclyVisible("default"), "unknown evidence does not undo persisted hiding")
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.auto_hidden": stored.Value, "group_catalog.entries": `{"default":{"hidden":true}}`}))
	for elapsed := int64(0); elapsed <= 120; elapsed += 30 {
		now := anchor + 660 + elapsed
		require.NoError(t, model.UpsertGroupNotificationHealthMetric(ctx, &model.GroupNotificationHealthMetric{GroupName: "default", MinuteTs: now - now%60, SourceID: "visibility-recovery", RequestCount: 5, SuccessCount: 5}))
		require.NoError(t, service.RefreshGroupVisibility(ctx, now))
		assert.Equal(t, elapsed < 120, system_setting.IsGroupAutomaticallyHidden("0:default"))
		assert.False(t, service.IsGroupPubliclyVisible("default"), "recovery preserves an administrator's manual hide")
	}
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{}`}))
	assert.True(t, service.IsGroupPubliclyVisible("default"))
}

func TestGroupVisibilityFiltersModelAndAutoDiscovery(t *testing.T) {
	user, identity := setupAppClientTest(t)
	// Initialize the production reserved-column quoting for all test dialects.
	previousMaster, previousLogDB := common.IsMasterNode, model.LOG_DB
	t.Cleanup(func() { common.IsMasterNode, model.LOG_DB = previousMaster, previousLogDB })
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{}`, "group_catalog.auto_hidden": `{"0:default":true}`}))
	previousRatios := ratio_setting.ModelRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"visibility-hidden-only":1,"visibility-visible-only":1}`))
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatios)) })
	require.NoError(t, model.DB.Create(&model.Channel{Id: 81, Status: common.ChannelStatusEnabled, Type: 1, Name: "Discovery fixture", Group: "default,vip", Models: "visibility-hidden-only,visibility-visible-only"}).Error)
	require.NoError(t, model.DB.Create(&[]model.Ability{
		{Group: "default", Model: "visibility-hidden-only", ChannelId: 81, Enabled: true},
		{Group: "vip", Model: "visibility-visible-only", ChannelId: 81, Enabled: true},
	}).Error)
	model.InvalidatePricingCache()
	listModels := func(c *gin.Context) {
		snapshot := []string{"default", "vip"}
		common.SetContextKey(c, constant.ContextKeyUserGroup, user.Group)
		common.SetContextKey(c, constant.ContextKeyTokenGroup, c.Query("group"))
		common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, snapshot)
		ListModels(c, constant.ChannelTypeOpenAI)
		assert.Equal(t, snapshot, service.GetRequestAutoGroups(c, user.Group), "discovery must preserve the token routing snapshot")
	}
	for _, test := range []struct {
		name    string
		path    string
		handler gin.HandlerFunc
		visible bool
	}{
		{"app auto", "/api/app/models?group=auto", GetAppClientModels, true},
		{"app hidden", "/api/app/models?group=default", GetAppClientModels, false},
		{"user all", "/api/user/models", GetUserModels, true},
		{"user auto", "/api/user/models?group=auto", GetUserModels, true},
		{"user hidden", "/api/user/models?group=default", GetUserModels, false},
		{"key auto", "/v1/models?group=auto", listModels, true},
		{"key hidden", "/v1/models?group=default", listModels, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := securityEnrollmentRequest(http.MethodGet, test.path, "", "", identity, test.handler)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			assert.NotContains(t, response.Body.String(), "visibility-hidden-only")
			assert.Equal(t, test.visible, strings.Contains(response.Body.String(), "visibility-visible-only"), response.Body.String())
		})
	}
	response := securityEnrollmentRequest(http.MethodGet, "/api/token/auto-groups", "", "", identity, GetTokenAutoGroups)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result struct {
		Data struct {
			Groups []string `json:"groups"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.Equal(t, []string{"vip"}, result.Data.Groups)
	assert.True(t, service.IsUserSelectableGroup(user.Group, "default"), "hidden groups remain authorized for established keys")
	assert.Equal(t, []string{"default", "vip"}, service.GetUserAutoGroup(user.Group))
}

func TestGroupDisplayMetadataKeepsRoutingAndAllowedGroups(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"default":{"platform":"openai","label":"Standard","description":"Standard access\nPlain text details","order":20,"hidden":true},"vip":{"platform":"anthropic","label":"Priority","order":10}}`}))
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetUserGroups(ctx)
	var response struct {
		Data map[string]struct {
			Platform string  `json:"platform"`
			Label    string  `json:"label"`
			Desc     string  `json:"desc"`
			Order    int     `json:"order"`
			Hidden   bool    `json:"hidden"`
			Ratio    float64 `json:"ratio"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Len(t, response.Data, 1)
	require.NotContains(t, response.Data, "default", "manually hidden groups are omitted from discovery")
	require.Equal(t, "Standard", system_setting.GetGroupDisplay("default").Label)
	require.Equal(t, "Standard access\nPlain text details", *system_setting.GetGroupDisplay("default").Description)
	require.Equal(t, "VIP", response.Data["vip"].Desc)
	require.True(t, system_setting.GetGroupDisplay("default").Hidden)
	require.Equal(t, "anthropic", response.Data["vip"].Platform)
	require.Equal(t, 10, response.Data["vip"].Order)
	require.Equal(t, 1.0, response.Data["vip"].Ratio)
}

func TestGroupCatalogSaveRejectsStaleInvalidAndIncompleteDocuments(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	for _, scenario := range []string{"stale", "unknown", "duplicate", "platform", "blank", "order", "incomplete", "description-control"} {
		t.Run(scenario, func(t *testing.T) {
			document := currentGroupCatalog()
			want := http.StatusBadRequest
			switch scenario {
			case "stale":
				document.Revision = "old"
				want = http.StatusConflict
			case "unknown":
				document.Groups[0].Value = "unknown"
			case "duplicate":
				document.Groups[1].Value = document.Groups[0].Value
			case "platform":
				document.Groups[0].Platform = "invalid"
			case "blank":
				document.Groups[0].Label = "  "
			case "order":
				document.Groups[0].Order = -1
			case "incomplete":
				document.Groups = document.Groups[:1]
			case "description-control":
				description := "invalid\x00description"
				document.Groups[0].Description = &description
			}
			ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
			UpdateGroupCatalog(ctx)
			require.Equal(t, want, recorder.Code)
		})
	}
}

func TestGroupCatalogSavePersistsDisplayWithoutChangingPrices(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	db := setupTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	beforePrices := ratio_setting.GroupRatio2JSONString()
	beforeUsable := setting.UserUsableGroups2JSONString()
	document := currentGroupCatalog()
	document.Groups[0].Label = "Public display"
	description := "Public details\nWith another line"
	document.Groups[0].Description = &description
	document.Groups[0].Platform = "openai"
	document.Groups[0].Order = 12
	document.Groups[0].Hidden = true
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var stored model.Option
	require.NoError(t, db.Where("key = ?", "group_catalog.entries").First(&stored).Error)
	require.Contains(t, stored.Value, "Public display")
	require.Equal(t, "Public display", system_setting.GetGroupDisplay(document.Groups[0].Value).Label)
	require.Equal(t, &description, system_setting.GetGroupDisplay(document.Groups[0].Value).Description)
	// Existing API keys read the current public projection, not the internal
	// physical channel name or a label captured when the key was created.
	key := &model.Token{Group: document.Groups[0].Value}
	public := buildMaskedTokenResponse(key).GroupDisplay
	require.Equal(t, "Public display", public.Label)
	require.Equal(t, description, public.Description)
	require.Equal(t, document.Groups[0].Value, key.Group)
	require.NotEqual(t, document.Revision, currentGroupCatalog().Revision)
	require.JSONEq(t, beforePrices, ratio_setting.GroupRatio2JSONString())
	require.JSONEq(t, beforeUsable, setting.UserUsableGroups2JSONString())

	// Reading the persisted option again keeps the same public description.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": stored.Value}))
	require.Equal(t, &description, system_setting.GetGroupDisplay(document.Groups[0].Value).Description)
}

func TestGroupDisplayDescriptionOverridesPreserveAvailabilityAndExplicitClear(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"private":2}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","auto":"Automatic routing"}`))
	beforeUsable := service.GetUserUsableGroups("")
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"default":{"description":""},"private":{"description":"Private details"},"auto":{"description":"Automatic details"}}`}))

	var response struct {
		Data map[string]struct {
			Desc string `json:"desc"`
		} `json:"data"`
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetUserGroups(ctx)
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Empty(t, response.Data["default"].Desc)
	require.Equal(t, "Automatic details", response.Data["auto"].Desc)
	require.NotContains(t, response.Data, "private")
	require.Equal(t, beforeUsable, service.GetUserUsableGroups(""))
	for _, row := range currentGroupCatalog().Groups {
		if row.Value == "private" {
			require.False(t, row.Selectable)
			require.Equal(t, "Private details", *row.Description)
		}
	}
}

func TestGroupCatalogOlderPayloadPreservesIndependentMediaPrices(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	db := setupTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"default":{"platform":"openai","label":"GPT","image_rate_independent":true,"image_rate_multiplier":0,"video_rate_independent":true,"video_rate_multiplier":0.75}}`}))
	encoded, err := common.Marshal(currentGroupCatalog())
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, common.Unmarshal(encoded, &document))
	for _, raw := range document["groups"].([]any) {
		row := raw.(map[string]any)
		for _, field := range []string{"image_rate_independent", "image_rate_multiplier", "video_rate_independent", "video_rate_multiplier"} {
			delete(row, field)
		}
		row["label"] = "Updated label"
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	display := system_setting.GetGroupDisplay("default")
	assert.True(t, display.ImageRateIndependent)
	require.NotNil(t, display.ImageRateMultiplier)
	assert.Zero(t, *display.ImageRateMultiplier)
	assert.True(t, display.VideoRateIndependent)
	require.NotNil(t, display.VideoRateMultiplier)
	assert.Equal(t, 0.75, *display.VideoRateMultiplier)
}

func TestGroupCatalogRatioUpdatesBillingAndDiscovery(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	db := setupTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	document := currentGroupCatalog()
	encoded, err := common.Marshal(document)
	require.NoError(t, err)
	var request map[string]any
	require.NoError(t, common.Unmarshal(encoded, &request))
	for _, raw := range request["groups"].([]any) {
		row := raw.(map[string]any)
		if row["value"] == "default" {
			row["ratio"] = 0.15
			row["label"] = "Standard billing"
		}
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", request, 1)
	ctx.Set("role", common.RoleRootUser)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, 0.15, service.GetUserGroupRatio("", "default"))
	require.Equal(t, 1.0, ratio_setting.GetGroupRatio("vip"))
	var stored model.Option
	require.NoError(t, db.Where(map[string]any{"key": "GroupRatio"}).First(&stored).Error)
	require.JSONEq(t, `{"default":0.15,"vip":1}`, stored.Value)
	stored = model.Option{}
	require.NoError(t, db.Where(map[string]any{"key": "group_catalog.entries"}).First(&stored).Error)
	require.NotContains(t, stored.Value, `"ratio"`, "billing retains one source of truth")
	require.Equal(t, "Standard billing", system_setting.GetGroupDisplay("default").Label)
	recorder = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(recorder)
	GetUserGroups(ctx)
	var response struct {
		Data map[string]struct {
			Ratio float64 `json:"ratio"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.Equal(t, 0.15, response.Data["default"].Ratio)
}

func TestGroupCatalogRatioRejectsInvalidAndUnprivilegedChanges(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	for _, scenario := range []string{"negative", "null", "overflow", "auto", "administrator"} {
		t.Run(scenario, func(t *testing.T) {
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","auto":"Automatic"}`))
			encoded, err := common.Marshal(currentGroupCatalog())
			require.NoError(t, err)
			var document map[string]any
			require.NoError(t, common.Unmarshal(encoded, &document))
			rows := document["groups"].([]any)
			row := rows[1].(map[string]any) // default; names are sorted after auto.
			row["ratio"] = 0.15
			want, role := http.StatusBadRequest, common.RoleRootUser
			switch scenario {
			case "negative":
				row["ratio"] = -0.1
			case "null":
				row["ratio"] = nil
			case "overflow":
				row["ratio"] = common.RawMessage(`1e999`)
			case "auto":
				rows[0].(map[string]any)["ratio"] = 1
			case "administrator":
				want, role = http.StatusForbidden, common.RoleAdminUser
			}
			ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
			ctx.Set("role", role)
			UpdateGroupCatalog(ctx)
			require.Equal(t, want, recorder.Code, recorder.Body.String())
			require.Equal(t, 1.0, ratio_setting.GetGroupRatio("default"))
		})
	}
}

func TestGroupCatalogRatioChangeInvalidatesOldRevision(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	document := currentGroupCatalog()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.15,"vip":1}`))
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
	ctx.Set("role", common.RoleRootUser)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusConflict, recorder.Code)
	require.Equal(t, 0.15, ratio_setting.GetGroupRatio("default"))
}

func TestGroupCatalogRatioPreservesLegacyPayloadAndUserOverrides(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	db := setupTokenControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	previousOverrides := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousOverrides)) })
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip":{"default":0.7}}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.15,"vip":2}`))
	encoded, err := common.Marshal(currentGroupCatalog())
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, common.Unmarshal(encoded, &document))
	for _, raw := range document["groups"].([]any) {
		row := raw.(map[string]any)
		delete(row, "ratio")
		row["label"] = "Updated display"
	}
	ctx, recorder := newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", document, 1)
	ctx.Set("role", common.RoleAdminUser)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, 0.15, service.GetUserGroupRatio("default", "default"))
	require.Equal(t, 0.7, service.GetUserGroupRatio("vip", "default"))
	require.Equal(t, 2.0, ratio_setting.GetGroupRatio("vip"))
	draft := currentGroupCatalog()
	for i := range draft.Groups {
		if draft.Groups[i].Value == "default" {
			draft.Groups[i].Ratio = new(0.0)
		}
	}
	ctx, recorder = newAuthenticatedContext(t, http.MethodPut, "/api/channel/group-catalog", draft, 1)
	ctx.Set("role", common.RoleRootUser)
	UpdateGroupCatalog(ctx)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Zero(t, ratio_setting.GetGroupRatio("default"))
	require.Equal(t, 0.7, service.GetUserGroupRatio("vip", "default"))
}
