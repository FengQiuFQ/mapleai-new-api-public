package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPricingGroupExpressionsRespectViewerGroups(t *testing.T) {
	shared := []model.Pricing{{ModelName: "shared-model", EnableGroup: []string{"public", "private"},
		GroupBillingExpr: map[string]string{"public": `tier("base", p * 2)`, "private": `tier("base", p * 1)`}}}
	filtered := filterPricingByUsableGroups(shared, map[string]string{"public": "Public"})
	require.Len(t, filtered, 1)
	require.Equal(t, map[string]string{"public": `tier("base", p * 2)`}, filtered[0].GroupBillingExpr)
	require.Len(t, shared[0].GroupBillingExpr, 2)
}

func TestUserGroupsExposeConfiguredPlatformWithoutChangingRouting(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":0.2,"private":3}`))
	original, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Platforms)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.platforms": string(original)}))
	})
	platforms := `{"default":"anthropic","vip":"openai","private":"gemini"}`
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.platforms": platforms}))
	saved := ""
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		if key == "group_catalog.platforms" {
			saved = value
		}
		return nil
	}))
	require.JSONEq(t, platforms, saved)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	GetUserGroups(ctx)
	var response struct {
		Success bool `json:"success"`
		Data    map[string]struct {
			Platform string  `json:"platform"`
			Ratio    float64 `json:"ratio"`
			Desc     string  `json:"desc"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Len(t, response.Data, 2)
	require.Equal(t, "anthropic", response.Data["default"].Platform)
	require.Equal(t, "openai", response.Data["vip"].Platform)
	require.Equal(t, 0.2, response.Data["vip"].Ratio)
	require.Equal(t, "VIP", response.Data["vip"].Desc)
	require.NotContains(t, response.Data, "private")
}

func TestPricingHidesCatalogGroupsWithoutChangingExistingKeyAccess(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	original := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"group_catalog.auto_hidden":    original["group_catalog.auto_hidden"],
			"perf_metrics_setting.enabled": original["perf_metrics_setting.enabled"],
		}))
	})
	require.NoError(t, db.Create(&[]model.Ability{
		{Model: "shared-model", Group: "default", ChannelId: 1, Enabled: true},
		{Model: "shared-model", Group: "vip", ChannelId: 2, Enabled: true},
		{Model: "hidden-only", Group: "vip", ChannelId: 2, Enabled: true},
	}).Error)
	model.InvalidatePricingCache()
	t.Cleanup(model.InvalidatePricingCache)

	for _, test := range []struct {
		name       string
		entries    string
		autoHidden string
	}{
		{"manual", `{"default":{"label":"Standard"},"vip":{"label":"Standard","hidden":true}}`, `{}`},
		{"automatic", `{"default":{"label":"Standard"},"vip":{"label":"Standard"}}`, `{"0:vip":true}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"group_catalog.entries":        test.entries,
				"group_catalog.auto_hidden":    test.autoHidden,
				"perf_metrics_setting.enabled": "true",
			}))
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
			GetPricing(ctx)
			require.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success     bool               `json:"success"`
				Data        []model.Pricing    `json:"data"`
				GroupRatio  map[string]float64 `json:"group_ratio"`
				UsableGroup map[string]string  `json:"usable_group"`
				AutoGroups  []string           `json:"auto_groups"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			require.Len(t, response.Data, 1)
			assert.Equal(t, "shared-model", response.Data[0].ModelName)
			assert.Equal(t, []string{"default"}, response.Data[0].EnableGroup)
			assert.Equal(t, map[string]float64{"default": 1}, response.GroupRatio)
			assert.Equal(t, map[string]string{"default": "Default"}, response.UsableGroup)
			assert.Equal(t, []string{"default"}, response.AutoGroups)

			// Hiding a catalog entry only changes discovery, not an existing key's route.
			assert.True(t, service.IsUserSelectableGroup("", "vip"))
			assert.Equal(t, []string{"default", "vip"}, service.GetUserAutoGroup(""))
			assert.ElementsMatch(t, []string{"default", "vip"}, pricingByModelName(model.GetPricing())["shared-model"].EnableGroup)
			recorder = httptest.NewRecorder()
			ctx, _ = gin.CreateTestContext(recorder)
			GetUserGroups(ctx)
			var keyGroups struct {
				Data map[string]common.RawMessage `json:"data"`
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &keyGroups))
			assert.NotContains(t, keyGroups.Data, "vip")
		})
	}
}
