package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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

func TestKeyGroupDiscountIsAccountScoped(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	old := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(old)) })
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.15,"vip":0.24}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"@user:41":{"default":0.13,"vip":0.3}}`))
	require.NoError(t, db.Create(&[]model.User{
		{Id: 41, Username: "rate-owner", Group: "default", AffCode: "own41"},
		{Id: 42, Username: "rate-peer", Group: "default", AffCode: "oth42"},
	}).Error)
	for _, id := range []int{41, 42, 0} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", id)
		GetUserGroups(c)
		var res struct {
			Data map[string]struct {
				Ratio    float64  `json:"ratio"`
				Original *float64 `json:"original_ratio"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &res))
		assert.Equal(t, 0.24, res.Data["vip"].Ratio)
		assert.Nil(t, res.Data["vip"].Original)
		if id == 41 {
			assert.Equal(t, 0.13, res.Data["default"].Ratio)
			require.NotNil(t, res.Data["default"].Original)
			assert.Equal(t, 0.15, *res.Data["default"].Original)
		} else {
			assert.Equal(t, 0.15, res.Data["default"].Ratio)
			assert.Nil(t, res.Data["default"].Original)
		}
		assert.NotContains(t, w.Body.String(), "@user:")
	}
}

func TestKeyOriginalRateIncludesRoutingOverride(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	old := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(old)) })
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"vip":2},"@user:41":{"vip":1.5}}`))
	require.NoError(t, db.Create(&model.User{Id: 41, Username: "rate-owner", Group: "default", AffCode: "own41"}).Error)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("id", 41)
	GetUserGroups(c)
	require.Contains(t, w.Body.String(), `"original_ratio":2`)
	require.Contains(t, w.Body.String(), `"ratio":1.5`)
}

func TestPersonalRatesDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env + " to run this database")
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
			old := ratio_setting.GroupGroupRatio2JSONString()
			t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(old)) })
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.15,"vip":0.24,"private":1}`))
			require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip":{"default":0.12},"@user:42":{"vip":0.2}}`))
			require.NoError(t, db.Create(&[]model.User{
				{Id: 41, Username: "managed", Role: common.RoleCommonUser, Group: "default", DisplayName: "Existing", Remark: "notes", Quota: 1200, AuthVersion: 3, AffCode: "own41"},
				{Id: 43, Username: "tenant", Role: common.RoleCommonUser, Group: "default", SubsiteID: 7, AffCode: "sub43"},
			}).Error)
			admin := service.AuthIdentity{UserID: 9}
			get := func(query string) string {
				t.Helper()
				w := adminUserRequest(http.MethodGet, "/api/user/41"+query, "", "", admin, common.RoleAdminUser, gin.Params{{Key: "id", Value: "41"}}, GetUser)
				var res struct {
					Pricing struct {
						Revision string               `json:"revision"`
						Groups   []personalRateOption `json:"groups"`
						Rates    map[string]float64   `json:"rates"`
					} `json:"personal_pricing"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &res))
				require.NotEmpty(t, res.Pricing.Revision, w.Body.String())
				require.Len(t, res.Pricing.Groups, 2)
				require.Equal(t, "default", res.Pricing.Groups[0].Group)
				require.Equal(t, 0.15, res.Pricing.Groups[0].Base)
				if query != "" {
					require.Equal(t, 0.12, res.Pricing.Groups[0].Ratio)
				}
				require.Equal(t, ratio_setting.AccountRates(41), res.Pricing.Rates)
				return res.Pricing.Revision
			}
			put := func(id int, rev, rates, profile string, status int) {
				t.Helper()
				body := fmt.Sprintf(`{"id":%d,%s"personal_pricing":{"revision":%q,"rates":%s}}`, id, profile, rev, rates)
				w := adminUserRequest(http.MethodPut, "/api/user/", body, "", admin, common.RoleAdminUser, nil, UpdateUser)
				require.Equal(t, status, w.Code, w.Body.String())
				if status == 200 {
					require.Contains(t, w.Body.String(), `"success":true`)
				}
			}
			rev := get("")
			require.Equal(t, rev, get("?routing_group=vip"))
			put(43, rev, `[]`, "", 403)
			for _, invalid := range []string{`null`, `[{"group":"auto","ratio":0.1}]`, `[{"group":"private","ratio":0.1}]`, `[{"group":"vip","ratio":0}]`, `[{"group":"vip","ratio":0.24}]`, `[{"group":"vip","ratio":0.22},{"group":"vip","ratio":0.19}]`} {
				put(41, rev, invalid, `"username":"managed","display_name":"changed","group":"default",`, 400)
			}
			put(41, rev, `[{"group":"default","ratio":0.13},{"group":"vip","ratio":0.22}]`, "", 200)
			put(41, rev, `[]`, "", 409)
			stored, err := model.GetUserById(41, false)
			require.NoError(t, err)
			require.Equal(t, "Existing", stored.DisplayName)
			require.Equal(t, "notes", stored.Remark)
			require.Equal(t, 1200, stored.Quota)
			require.EqualValues(t, 3, stored.AuthVersion)
			require.Equal(t, 0.13, service.ResolveAccountGroupRatio(41, 0, "default", "default").GroupRatio)
			require.Equal(t, 0.12, service.ResolveAccountGroupRatio(41, 0, "vip", "default").GroupRatio)
			require.Equal(t, 0.15, service.ResolveAccountGroupRatio(41, 7, "default", "default").GroupRatio)
			require.JSONEq(t, `{"vip":{"default":0.12}}`, ratio_setting.GroupOverridesForSettings())
			require.Error(t, model.UpdateOption("GroupGroupRatio", `{"@user:41":{"vip":0.11}}`))
			require.NoError(t, model.UpdateOption("GroupGroupRatio", `{"vip":{"default":0.11}}`))
			require.NoError(t, model.UpdateOptionsBulk(map[string]string{"GroupGroupRatio": `{"vip":{"default":0.12}}`, "GroupRatio": `{"default":0.15,"vip":0.24,"private":1}`}))
			require.Equal(t, 0.22, ratio_setting.AccountRates(41)["vip"])
			rev = get("")
			put(41, rev, `[{"group":"default","ratio":0.13},{"group":"vip","ratio":0.21}]`, `"username":"managed","display_name":"saved","group":"vip",`, 200)
			stored, err = model.GetUserById(41, false)
			require.NoError(t, err)
			require.Equal(t, "vip", stored.Group)
			require.Equal(t, "saved", stored.DisplayName)
			require.Equal(t, 0.21, ratio_setting.AccountRates(41)["vip"])
			put(41, get(""), `[]`, "", 200)
			require.Empty(t, ratio_setting.AccountRates(41))
			require.Equal(t, 0.2, ratio_setting.AccountRates(42)["vip"])
			require.Equal(t, 0.12, service.ResolveAccountGroupRatio(41, 0, "vip", "default").GroupRatio)
			const path = "/api/user/pricing-groups"
			catalog := func() string {
				w := adminUserRequest(http.MethodGet, path, "", "", admin, common.RoleAdminUser, nil, GetUserPricingGroups)
				require.NotContains(t, w.Body.String(), `"members"`)
				var result struct {
					Data struct {
						Revision string `json:"revision"`
					} `json:"data"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
				require.NotEmpty(t, result.Data.Revision)
				return result.Data.Revision
			}
			change := func(action, revision, rates string) *httptest.ResponseRecorder {
				return adminUserRequest(http.MethodPut, path, fmt.Sprintf(`{"name":"客户组","action":%q,"revision":%q,"rates":%s}`, action, revision, rates), "", admin, common.RoleAdminUser, nil, UpdateUserPricingGroup)
			}
			assign := func(name string) {
				t.Helper()
				body := fmt.Sprintf(`{"id":41,"personal_pricing":{"revision":%q,"membership":%q,"rates":[{"group":"vip","ratio":0.19}]}}`, get(""), name)
				w := adminUserRequest(http.MethodPut, "/api/user/", body, "", admin, common.RoleAdminUser, nil, UpdateUser)
				require.Contains(t, w.Body.String(), `"success":true`)
			}
			require.Equal(t, 403, adminUserRequest(http.MethodGet, path, "", "", admin, common.RoleCommonUser, nil, GetUserPricingGroups).Code)
			require.Error(t, model.UpdateOption("UserPricingGroups", `{}`))
			v := catalog()
			require.Equal(t, 400, change("create", v, `[{"group":"auto","ratio":0.1}]`).Code)
			require.Contains(t, change("create", v, `[{"group":"default","ratio":0.11},{"group":"vip","ratio":0.21}]`).Body.String(), `"success":true`)
			require.Equal(t, 409, change("update", v, `[]`).Code)
			assign("客户组")
			require.NoError(t, model.LoadOptionsFromDatabase())
			require.NoError(t, model.LoadOptionsFromDatabase())
			stored, err = model.GetUserById(41, false)
			require.NoError(t, err)
			require.Equal(t, "vip", stored.Group)
			require.EqualValues(t, 4, stored.AuthVersion)
			require.False(t, service.IsUserSelectableGroup(stored.Group, "客户组"))
			require.Equal(t, 0.11, service.ResolveAccountGroupRatio(41, 0, "vip", "default").GroupRatio)
			require.Equal(t, 0.19, service.ResolveAccountGroupRatio(41, 0, "vip", "vip").GroupRatio)
			require.Equal(t, 0.12, service.ResolveAccountGroupRatio(41, 3, "vip", "default").GroupRatio)
			require.Equal(t, 0.12, service.ResolveAccountGroupRatio(44, 0, "vip", "default").GroupRatio)
			pricingResponse := adminUserRequest(http.MethodGet, "/api/pricing", "", "", service.AuthIdentity{UserID: 41}, common.RoleCommonUser, nil, func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUserGroup, "vip")
				GetPricing(c)
			})
			var prices struct {
				Groups map[string]float64 `json:"group_ratio"`
			}
			require.NoError(t, common.Unmarshal(pricingResponse.Body.Bytes(), &prices))
			require.Equal(t, 0.11, prices.Groups["default"])
			require.Equal(t, 0.19, prices.Groups["vip"])
			members, total, err := model.SearchUsersByPricingGroup("", "", "客户组", model.CurrentPricingGroups().Members, nil, nil, 0, 10)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Equal(t, 41, members[0].Id)
			large := make(map[int]string, 33001)
			large[41] = "large"
			for id := 1000; id < 34000; id++ {
				large[id] = "large"
			}
			for _, group := range []string{"large", "default"} {
				page, count, err := model.SearchUsersByPricingGroup("", "", group, large, nil, nil, 0, 1)
				require.NoError(t, err)
				require.EqualValues(t, 1, count)
				require.Len(t, page, 1)
				require.Equal(t, group == "large", page[0].Id == 41)
			}
			require.Contains(t, change("delete", catalog(), `[]`).Body.String(), `"success":false`)
			require.Contains(t, change("update", catalog(), `[{"group":"vip","ratio":0.17}]`).Body.String(), `"success":true`)
			require.Equal(t, 0.17, service.ResolveAccountGroupRatio(41, 0, "vip", "vip").GroupRatio)
			w := adminUserRequest(http.MethodGet, "/api/user/self/groups", "", "", service.AuthIdentity{UserID: 41}, common.RoleCommonUser, nil, GetUserGroups)
			require.Contains(t, w.Body.String(), `"original_ratio":0.24`)
			require.Contains(t, w.Body.String(), `"ratio":0.17`)
			require.NotContains(t, w.Body.String(), "客户组")
			assign("")
			require.Equal(t, 0.19, service.ResolveAccountGroupRatio(41, 0, "vip", "vip").GroupRatio)
			require.Contains(t, change("delete", catalog(), `[]`).Body.String(), `"success":true`)
			require.Empty(t, model.CurrentPricingGroups().Groups)
			require.Contains(t, change("create", catalog(), `[]`).Body.String(), `"success":true`)
			assign("客户组")
			require.NoError(t, db.Delete(&model.User{}, 41).Error)
			w = adminUserRequest(http.MethodGet, path, "", "", admin, common.RoleAdminUser, nil, GetUserPricingGroups)
			var counts struct {
				Data struct {
					Counts map[string]int `json:"counts"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &counts))
			require.Zero(t, counts.Data.Counts["客户组"], "deleted accounts do not block group management")
			require.Contains(t, change("delete", catalog(), `[]`).Body.String(), `"success":true`)
			require.NotContains(t, model.CurrentPricingGroups().Members, 41)
		})
	}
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
