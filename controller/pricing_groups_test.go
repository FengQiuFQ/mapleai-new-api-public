package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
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
			require.NoError(t, model.LoadOptionsFromDatabase())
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
			require.Equal(t, "客户组", stored.Group)
			require.EqualValues(t, 5, stored.AuthVersion)
			require.False(t, service.IsUserSelectableGroup(stored.Group, "客户组"))
			require.Equal(t, 0.11, service.ResolveAccountGroupRatio(41, 0, "客户组", "default").GroupRatio)
			require.Equal(t, 0.19, service.ResolveAccountGroupRatio(41, 0, "客户组", "vip").GroupRatio)
			require.Equal(t, 0.12, service.ResolveAccountGroupRatio(41, 3, "vip", "default").GroupRatio)
			require.Equal(t, 0.12, service.ResolveAccountGroupRatio(44, 0, "vip", "default").GroupRatio)
			pricingResponse := adminUserRequest(http.MethodGet, "/api/pricing", "", "", service.AuthIdentity{UserID: 41}, common.RoleCommonUser, nil, func(c *gin.Context) {
				common.SetContextKey(c, constant.ContextKeyUserGroup, "客户组")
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
				if group == "large" {
					require.Zero(t, count)
					require.Empty(t, page)
				} else {
					require.EqualValues(t, 1, count)
					require.Len(t, page, 1)
					require.Equal(t, 43, page[0].Id)
				}
			}
			require.Contains(t, change("delete", catalog(), `[]`).Body.String(), `"success":false`)
			require.Contains(t, change("update", catalog(), `[{"group":"vip","ratio":0.17}]`).Body.String(), `"success":true`)
			require.Equal(t, 0.17, service.ResolveAccountGroupRatio(41, 0, "客户组", "vip").GroupRatio)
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

func TestUnifiedUserGroupsAccessAndRates(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			if dialect.env != "" && os.Getenv(dialect.env) == "" {
				t.Skip("set " + dialect.env)
			}
			db := modelManagementDB(t, dialect.kind, os.Getenv(dialect.env))
			require.NoError(t, model.LoadOptionsFromDatabase())
			configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
			withSelfUseModeEnabled(t)
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.15,"vip":0.24}`))
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"allowed-model":1,"blocked-model":1}`))
			require.NoError(t, db.Create(&[]model.User{
				{Id: 41, Username: "policy-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "policy41"},
				{Id: 42, Username: "policy-peer", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "policy42"},
				{Id: 43, Username: "legacy-first", Role: common.RoleCommonUser, Group: "default", AffCode: "policy43"},
				{Id: 44, Username: "legacy-second", Role: common.RoleCommonUser, Group: "vip", AffCode: "policy44"},
				{Id: 45, Username: "legacy-policy", Role: common.RoleCommonUser, Group: "old-policy", AffCode: "policy45"},
			}).Error)
			require.NoError(t, db.Create(&[]model.Channel{
				{Id: 71, Name: "first", Group: "default", Models: "allowed-model,blocked-model", Status: common.ChannelStatusEnabled},
				{Id: 72, Name: "second", Group: "vip", Models: "allowed-model,blocked-model", Status: common.ChannelStatusEnabled},
			}).Error)
			require.NoError(t, db.Create(&[]model.Ability{
				{ChannelId: 71, Group: "default", Model: "allowed-model", Enabled: true}, {ChannelId: 71, Group: "default", Model: "blocked-model", Enabled: true},
				{ChannelId: 72, Group: "vip", Model: "allowed-model", Enabled: true}, {ChannelId: 72, Group: "vip", Model: "blocked-model", Enabled: true},
			}).Error)
			model.InvalidatePricingCache()
			t.Cleanup(model.InvalidatePricingCache)
			admin := service.AuthIdentity{UserID: 9}
			change := func(action string, access model.UserGroupAccess) *httptest.ResponseRecorder {
				t.Helper()
				snapshot := model.CurrentPricingGroups()
				encoded, err := common.Marshal(gin.H{"name": "Partner", "action": action,
					"revision": priceRevision(snapshot.Groups, snapshot.Access), "access": access,
					"rates": []personalRate{{Group: "default", Ratio: 0.13}, {Group: "vip", Ratio: 0.22}}})
				require.NoError(t, err)
				return adminUserRequest(http.MethodPut, "/api/user/pricing-groups", string(encoded), "", admin, common.RoleAdminUser, nil, UpdateUserPricingGroup)
			}
			w := change("create", model.UserGroupAccess{Routes: []string{"vip"}, Models: []string{"allowed-model"}})
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), `"success":true`)
			owner, err := model.GetUserById(41, false)
			require.NoError(t, err)
			encoded, err := common.Marshal(gin.H{"id": 41, "personal_pricing": gin.H{
				"revision": personalRateRevision(owner, ratio_setting.AccountRates(41), model.CurrentPricingGroups()), "membership": "Partner", "rates": []personalRate{},
			}})
			require.NoError(t, err)
			w = adminUserRequest(http.MethodPut, "/api/user/", string(encoded), "", admin, common.RoleAdminUser, nil, UpdateUser)
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), `"success":true`)
			owner, err = model.GetUserById(41, false)
			require.NoError(t, err)
			require.Equal(t, "Partner", owner.Group)
			require.Equal(t, "Partner", buildSelfUserData(owner)["group"])
			require.EqualValues(t, 2, owner.AuthVersion)
			require.Equal(t, 0.22, service.ResolveAccountGroupRatio(41, 0, owner.Group, "vip").GroupRatio)
			require.NoError(t, model.UpdateOption("GroupGroupRatio", `{"Partner":{"vip":0.20}}`))
			require.Equal(t, 0.20, service.GetUserGroupRatio(owner.Group, "vip"), "preview keeps a lower existing group rate")
			require.Equal(t, 0.20, service.ResolveAccountGroupRatio(41, 0, owner.Group, "vip").GroupRatio)
			require.NoError(t, model.UpdateOption("GroupGroupRatio", `{}`))
			require.Equal(t, 0.24, service.ResolveAccountGroupRatio(42, 0, "default", "vip").GroupRatio)
			require.Equal(t, 0.24, service.ResolveAccountGroupRatio(41, 9, "default", "vip").GroupRatio)
			require.True(t, knownUserGroup("old-policy"))
			require.False(t, service.IsUserSelectableGroup(owner.Group, "default"))
			require.False(t, service.IsUserSelectableGroup(owner.Group, "Partner"))
			require.True(t, service.IsUserSelectableGroup(owner.Group, "vip"))
			require.Equal(t, []string{"vip"}, service.GetUserAutoGroup(owner.Group))
			token := &model.Token{UserId: 41, Key: "fixture-unified-group-key", Name: "preserved", Group: "vip", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
			secret := token.Key
			require.NoError(t, token.Insert())
			for _, group := range []string{"vip", ""} {
				preview := *token
				preview.Group = group
				response := httptest.NewRecorder()
				view, _ := gin.CreateTestContext(response)
				view.Request = httptest.NewRequest(http.MethodGet, "/api/token/preview/models", nil)
				view.Set("id", 41)
				previewTokenModels(view, &preview)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.Contains(t, response.Body.String(), "allowed-model")
				require.NotContains(t, response.Body.String(), "blocked-model")
				require.NotContains(t, response.Body.String(), secret)
			}
			request := func(id int, group string) *gin.Context {
				t.Helper()
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				c.Set("id", id)
				common.SetContextKey(c, constant.ContextKeyUserGroup, group)
				return c
			}
			c := request(41, owner.Group)
			for _, handler := range []gin.HandlerFunc{GetUserModels, GetPricing, GetAppClientModels} {
				response := httptest.NewRecorder()
				view, _ := gin.CreateTestContext(response)
				view.Request = httptest.NewRequest(http.MethodGet, "/api/models", nil)
				view.Set("id", 41)
				common.SetContextKey(view, constant.ContextKeyUserGroup, owner.Group)
				handler(view)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				require.Contains(t, response.Body.String(), "allowed-model")
				require.NotContains(t, response.Body.String(), "blocked-model")
			}
			appView := httptest.NewRecorder()
			view, _ := gin.CreateTestContext(appView)
			view.Request = httptest.NewRequest(http.MethodGet, "/api/app/models", nil)
			view.Set("id", 41)
			GetAppClientModels(view)
			var appModels struct {
				Data []appClientModel `json:"data"`
			}
			require.NoError(t, common.Unmarshal(appView.Body.Bytes(), &appModels))
			require.Len(t, appModels.Data, 1)
			require.Equal(t, 0.22, appModels.Data[0].GroupRatios["vip"], "app catalog uses the authenticated account's effective price")
			require.Nil(t, service.AuthorizeUserGroupRequest(c, "vip", "allowed-model"))
			require.NotNil(t, service.AuthorizeUserGroupRequest(c, "vip", "blocked-model"))
			require.NotNil(t, service.AuthorizeUserGroupRequest(c, "default", "allowed-model"))
			selected, route, selectionErr := service.SelectChannelForRequest(c, "allowed-model", &service.RetryParam{Ctx: c, ModelName: "allowed-model", TokenGroup: "vip", Retry: common.GetPointer(0)})
			require.Nil(t, selectionErr)
			require.Equal(t, 72, selected.Id)
			require.Equal(t, "vip", route)
			service.GetChannelConstraints(c).AddPin(taskdto.ChannelPin{ChannelId: 71, Source: taskdto.PinSourceToken, Rank: taskdto.PinRankToken, RetryMode: taskdto.PinRetrySingleAttempt})
			selected, _, selectionErr = service.SelectChannelForRequest(c, "allowed-model", &service.RetryParam{Ctx: c, ModelName: "allowed-model", TokenGroup: "vip", Retry: common.GetPointer(0)})
			require.Nil(t, selected)
			require.NotNil(t, selectionErr)
			require.Equal(t, http.StatusForbidden, selectionErr.StatusCode)

			r := gin.New()
			r.Use(middleware.TokenAuth())
			r.GET("/v1/models", func(c *gin.Context) { ListModels(c, 0) })
			list := func(status int) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
				req.Header.Set("Authorization", "Bearer sk-"+secret)
				result := httptest.NewRecorder()
				r.ServeHTTP(result, req)
				require.Equal(t, status, result.Code, result.Body.String())
				return result
			}
			result := list(200)
			require.Contains(t, result.Body.String(), "allowed-model")
			require.NotContains(t, result.Body.String(), "blocked-model")
			w = change("update", model.UserGroupAccess{Routes: []string{"vip"}, Models: []string{}})
			require.Contains(t, w.Body.String(), `"success":true`)
			require.NotContains(t, list(200).Body.String(), "allowed-model")
			w = change("update", model.UserGroupAccess{Routes: []string{}, Models: nil})
			require.Contains(t, w.Body.String(), `"success":true`)
			list(403)
			w = change("update", model.UserGroupAccess{Routes: []string{"vip"}, Models: nil})
			require.Contains(t, w.Body.String(), `"success":true`)
			require.Contains(t, list(200).Body.String(), "blocked-model")
			var persisted model.Token
			require.NoError(t, db.First(&persisted, token.Id).Error)
			require.Equal(t, token.Key, persisted.Key)
			require.Equal(t, "vip", persisted.Group)
			unbound := &model.Token{UserId: 41, Key: "fixture-unbound-group-key", Name: "inherited", Status: common.TokenStatusEnabled, ExpiredTime: -1, UnlimitedQuota: true}
			secret = unbound.Key
			require.NoError(t, unbound.Insert())
			require.Contains(t, list(200).Body.String(), "allowed-model", "unbound keys inherit allowed routes, not the policy name")
			require.NoError(t, model.LoadOptionsFromDatabase())
			require.NoError(t, model.LoadOptionsFromDatabase())
			require.Contains(t, list(200).Body.String(), "allowed-model")
			members, total, err := model.SearchUsersByPricingGroup("", "", "Partner", nil, nil, nil, 0, 10)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Equal(t, 41, members[0].Id)
			require.NoError(t, model.UpdateUserPricing(func(_ *gorm.DB, policy *model.UserPricingGroups, _ map[string]map[string]float64) error {
				policy.Groups["LegacyClub"] = map[string]float64{"vip": 0.18}
				policy.Members[42] = "LegacyClub"
				return nil
			}))
			require.NoError(t, model.LoadOptionsFromDatabase())
			require.NoError(t, model.LoadOptionsFromDatabase())
			migrated, err := model.GetUserById(42, false)
			require.NoError(t, err)
			require.Equal(t, "LegacyClub", migrated.Group)
			require.EqualValues(t, 1, migrated.AuthVersion)
			require.Equal(t, 0.18, service.ResolveAccountGroupRatio(42, 0, migrated.Group, "vip").GroupRatio)
			require.ElementsMatch(t, []string{"default", "vip"}, service.GetUserAutoGroup(migrated.Group))
			require.NotContains(t, model.CurrentPricingGroups().Members, 42)
			require.NoError(t, model.UpdateUserPricing(func(_ *gorm.DB, policy *model.UserPricingGroups, _ map[string]map[string]float64) error {
				policy.Groups["MixedClub"] = map[string]float64{"vip": 0.17}
				policy.Members[43], policy.Members[44] = "MixedClub", "MixedClub"
				return nil
			}))
			require.NoError(t, model.LoadOptionsFromDatabase())
			require.NotContains(t, model.CurrentPricingGroups().Access, "MixedClub", "different legacy permissions require an explicit policy, not a union")
			first, err := model.GetUserById(43, false)
			require.NoError(t, err)
			second, err := model.GetUserById(44, false)
			require.NoError(t, err)
			require.Equal(t, "default", first.Group)
			require.Equal(t, "vip", second.Group)
			require.Equal(t, 0.17, service.ResolveAccountGroupRatio(43, 0, first.Group, "vip").GroupRatio)
			require.NoError(t, model.UpdateUserPricing(func(_ *gorm.DB, policy *model.UserPricingGroups, _ map[string]map[string]float64) error {
				policy.Groups["Scheduled"] = map[string]float64{}
				policy.Access["Scheduled"] = model.UserGroupAccess{Routes: []string{"vip"}}
				return nil
			}))
			require.NoError(t, db.Create(&model.UserSubscription{UserId: 41, Status: "active", PrevUserGroup: "Scheduled"}).Error)
			snapshot := model.CurrentPricingGroups()
			encoded, err = common.Marshal(gin.H{"name": "Scheduled", "action": "delete", "revision": priceRevision(snapshot.Groups, snapshot.Access)})
			require.NoError(t, err)
			w = adminUserRequest(http.MethodPut, "/api/user/pricing-groups", string(encoded), "", admin, common.RoleAdminUser, nil, UpdateUserPricingGroup)
			require.Contains(t, w.Body.String(), "This user group is used by a subscription plan.")
			require.Contains(t, model.CurrentPricingGroups().Groups, "Scheduled")
		})
	}
}
