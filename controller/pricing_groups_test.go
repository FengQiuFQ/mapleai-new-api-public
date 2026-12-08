package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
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
