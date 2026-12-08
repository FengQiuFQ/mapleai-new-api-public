package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelSelectAutoGroupsTest(t *testing.T) *gorm.DB {
	t.Helper()

	originalDB := model.DB
	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	originalRetryTimes := common.RetryTimes
	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalGroupRatios := ratio_setting.GroupRatio2JSONString()
	originalMaxTokenAutoGroups := setting.GetMaxTokenAutoGroups()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	model.DB = db
	common.MemoryCacheEnabled = true
	common.RetryTimes = 0

	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`[]`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":2}`))
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("2"))

	t.Cleanup(func() {
		model.DB = originalDB
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		common.RetryTimes = originalRetryTimes
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalGroupRatios))
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(fmt.Sprintf("%d", originalMaxTokenAutoGroups)))

		if originalMemoryCacheEnabled && originalDB != nil &&
			originalDB.Migrator().HasTable(&model.Channel{}) && originalDB.Migrator().HasTable(&model.Ability{}) {
			model.InitChannelCache()
		}
		sqlDB, err := db.DB()
		if err == nil {
			require.NoError(t, sqlDB.Close())
		}
	})

	return db
}

func createChannelSelectAutoGroupsChannel(t *testing.T, db *gorm.DB, id int, group, modelName string) {
	t.Helper()
	priority := int64(0)
	weight := uint(100)
	require.NoError(t, db.Create(&model.Channel{
		Id:       id,
		Type:     constant.ChannelTypeOpenAI,
		Key:      fmt.Sprintf("key-%d", id),
		Status:   common.ChannelStatusEnabled,
		Name:     fmt.Sprintf("channel-%d", id),
		Weight:   &weight,
		Models:   modelName,
		Group:    group,
		Priority: &priority,
	}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     group,
		Model:     modelName,
		ChannelId: id,
		Enabled:   true,
		Priority:  &priority,
		Weight:    weight,
	}).Error)
}

func TestCacheGetRandomSatisfiedChannelUsesTokenAutoGroupsWhenGlobalAutoIsEmpty(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	const modelName = "auto-groups-runtime-model"
	createChannelSelectAutoGroupsChannel(t, db, 2101, "vip", modelName)
	createChannelSelectAutoGroupsChannel(t, db, 2102, "default", modelName)
	model.InitChannelCache()

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, []string{"vip", "default"})
	common.SetContextKey(ctx, constant.ContextKeyTokenCrossGroupRetry, true)

	retry := 0
	param := &RetryParam{
		Ctx:         ctx,
		TokenGroup:  "auto",
		ModelName:   modelName,
		RequestPath: "/v1/chat/completions",
		Retry:       &retry,
	}

	first, selectedGroup, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.NotNil(t, first)
	assert.Equal(t, 2101, first.Id)
	assert.Equal(t, "vip", selectedGroup)
	assert.Equal(t, "vip", common.GetContextKeyString(ctx, constant.ContextKeyAutoGroup))
	assert.Empty(t, setting.GetAutoGroups(), "the selection must not depend on the global Auto list")

	param.IncreaseRetry()
	second, selectedGroup, err := CacheGetRandomSatisfiedChannel(param)
	require.NoError(t, err)
	require.NotNil(t, second)
	assert.Equal(t, 2102, second.Id)
	assert.Equal(t, "default", selectedGroup)
	assert.Equal(t, "default", common.GetContextKeyString(ctx, constant.ContextKeyAutoGroup))
}

func TestSubsiteAutoSelectionSkipsForbiddenGroupsAndRechecksRetry(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Subsite{}, &model.SubsiteDistribution{}, &model.SubsiteGroupConfig{}, &model.SubsiteUserPolicy{}, &model.SubsiteUserGroupRate{}))
	require.NoError(t, db.Create(&model.User{Id: 7101, Username: "subsite-relay-user", SubsiteID: 7, Role: common.RoleCommonUser, Status: common.UserStatusEnabled}).Error)
	require.NoError(t, db.Create(&model.Subsite{ID: 7, OwnerUserID: 7000, Status: model.SubsiteActive, MaxMarkupRatio: 3}).Error)
	for _, group := range []string{"vip", "default"} {
		require.NoError(t, db.Create(&model.SubsiteDistribution{Route: group, Enabled: true, MinRateMultiplier: 1}).Error)
		require.NoError(t, db.Create(&model.SubsiteGroupConfig{SubsiteID: 7, Route: group, Enabled: true, RateMultiplier: 1}).Error)
	}
	require.NoError(t, db.Create(&model.SubsiteUserPolicy{UserID: 7101, SubsiteID: 7, RestrictGroups: true, AllowedRoutes: `["default"]`}).Error)
	const modelName = "subsite-routing-fixture"
	createChannelSelectAutoGroupsChannel(t, db, 7101, "vip", modelName)
	createChannelSelectAutoGroupsChannel(t, db, 7102, "default", modelName)
	createChannelSelectAutoGroupsChannel(t, db, 7103, "default", modelName)
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 7103).Update("subsite_id", 8).Error)
	model.InitChannelCache()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Request = c.Request.WithContext(WithSubsiteTenant(c.Request.Context(), &SubsiteTenant{ID: 7}))
	common.SetContextKey(c, constant.ContextKeyUserId, 7101)
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(c, constant.ContextKeyUsingGroup, "auto")
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"vip", "default"})
	retry := &RetryParam{Ctx: c, TokenGroup: "auto", ModelName: modelName}
	channel, group, selectErr := SelectChannelForRequest(c, modelName, retry)
	require.Nil(t, selectErr)
	require.NotNil(t, channel)
	assert.Equal(t, "default", group)
	assert.Equal(t, 7102, channel.Id, "a foreign tenant channel must be removed from the actual candidate set")
	assert.False(t, IsRequestSelectableGroup(c, "default", "vip"))
	assert.True(t, IsRequestSelectableGroup(c, "default", "default"))
	assert.Equal(t, []string{"default"}, GetRequestAutoGroups(c, "default"))
	delete(c.Keys, string(constant.ContextKeyTokenAutoGroups))
	assert.Equal(t, []string{"default"}, GetRequestAutoGroups(c, "default"), "an inherited Auto list comes from authorized tenant routes")
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{})
	assert.Empty(t, GetRequestAutoGroups(c, "default"), "an explicit empty token list never inherits routes")
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"vip", "default"})

	constraints := GetChannelConstraints(c)
	for _, id := range []int{7101, 7103} {
		constraints.Pins = []dto.ChannelPin{{ChannelId: id, Source: dto.PinSourceToken}}
		pinned, _, denied := SelectChannelForRequest(c, modelName, retry)
		assert.Nil(t, pinned)
		require.NotNil(t, denied, "a pin must preserve route and tenant authorization")
	}
	constraints.Pins = []dto.ChannelPin{{ChannelId: 7102, Source: dto.PinSourceToken}}
	pinned, pinnedGroup, pinnedErr := SelectChannelForRequest(c, modelName, retry)
	require.Nil(t, pinnedErr)
	require.NotNil(t, pinned)
	assert.Equal(t, "default", pinnedGroup)
	require.NoError(t, db.Model(&model.SubsiteGroupConfig{}).Where("subsite_id = ? AND route = ?", 7, "default").Update("enabled", false).Error)
	pinned, _, pinnedErr = SelectChannelForRequest(c, modelName, retry)
	assert.Nil(t, pinned)
	require.NotNil(t, pinnedErr, "a pin rechecks a revoked route")
	constraints.Pins = nil
	retry.SetRetry(1)
	channel, _, selectErr = SelectChannelForRequest(c, modelName, retry)
	assert.Nil(t, channel)
	require.NotNil(t, selectErr, "revoking a route must prevent the next upstream retry")
}
