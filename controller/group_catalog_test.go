package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(original)}))
	})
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
	require.Len(t, response.Data, 2)
	require.Equal(t, "Standard", response.Data["default"].Label)
	require.Equal(t, "Standard access\nPlain text details", response.Data["default"].Desc)
	require.Equal(t, "VIP", response.Data["vip"].Desc)
	require.True(t, response.Data["default"].Hidden)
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
