package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelDisplayCategoryFiltersBeforePagination(t *testing.T) {
	dialect := os.Getenv("TEST_SECURITY_DIALECT")
	if dialect == "" {
		dialect = "sqlite"
	}
	dsn := ""
	switch dialect {
	case "mysql":
		dsn = os.Getenv("TEST_MYSQL_DSN")
	case "postgres":
		dsn = os.Getenv("TEST_POSTGRES_DSN")
	}
	if dialect == "sqlite" {
		t.Setenv("TEST_CHANNEL_SQL_DSN", "")
		setupChannelCreateTest(t)
	} else {
		modelManagementDB(t, dialect, dsn)
	}
	previousRatios := ratio_setting.GroupRatio2JSONString()
	previousCatalog := config.GlobalConfig.ExportAllConfigs()["group_catalog.entries"]
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": previousCatalog}))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"gpt":1,"claude":1}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"gpt":{"platform":"openai"},"claude":{"platform":"anthropic"}}`}))
	for i, group := range []string{"gpt", "gpt", "gpt", "claude", "claude", "gpt,claude", "unknown", "claude"} {
		channel := model.Channel{Id: i + 1, Name: "category-fixture", Group: group, Models: "test-model", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "category-private-key"}
		if i == 4 {
			channel.Status = common.ChannelStatusManuallyDisabled
		}
		if i == 7 {
			channel.SubsiteID = 72
		}
		require.NoError(t, model.DB.Create(&channel).Error)
	}
	for _, tc := range []struct {
		name, query string
		total       int
		ids         []int
	}{
		{"first category page", "category=anthropic&p=1&page_size=2", 3, []int{4, 5}},
		{"second category page", "category=anthropic&p=2&page_size=2", 3, []int{6}},
		{"shared channel belongs to first provider", "category=openai&p=1&page_size=20", 3, []int{1, 2, 3}},
		{"status filter", "category=anthropic&status=enabled&p=1&page_size=20", 2, []int{4, 6}},
		{"unknown group", "category=other&p=1&page_size=20", 1, []int{7}},
		{"empty category", "category=domestic&p=1&page_size=20", 0, []int{}},
	} {
		for _, endpoint := range []struct {
			path    string
			handler gin.HandlerFunc
		}{{"/api/channel/", GetAllChannels}, {"/api/channel/search", SearchChannels}} {
			t.Run(tc.name+endpoint.path, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(recorder)
				c.Request = httptest.NewRequest(http.MethodGet, endpoint.path+"?sort_by=id&sort_order=asc&keyword=category-fixture&"+tc.query, nil)
				endpoint.handler(c)
				require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
				var response struct {
					Success bool `json:"success"`
					Data    struct {
						Total int             `json:"total"`
						Items []model.Channel `json:"items"`
					} `json:"data"`
				}
				require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
				require.True(t, response.Success)
				assert.Equal(t, tc.total, response.Data.Total)
				ids := make([]int, 0, len(response.Data.Items))
				for _, row := range response.Data.Items {
					ids = append(ids, row.Id)
				}
				assert.Equal(t, tc.ids, ids)
				assert.NotContains(t, recorder.Body.String(), "category-private-key")
			})
		}
	}
}

func TestMainChannelManagementCannotReadOrInvokeTenantChannel(t *testing.T) {
	setupChannelCreateTest(t)
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { upstreamCalls.Add(1) }))
	defer upstream.Close()
	channel := model.Channel{SubsiteID: 71, Name: "Tenant private", Key: "tenant-secret-never-disclose", Type: constant.ChannelTypeOpenAI, BaseURL: &upstream.URL, Models: "gpt-test", Group: "s71:ch-1", Status: common.ChannelStatusEnabled}
	require.NoError(t, channel.Insert())
	t.Cleanup(func() { assert.NoError(t, channel.Delete()) })
	_, err := model.GetMainChannelByID(channel.Id, true)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	for _, operation := range []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		body    string
	}{
		{"read", GetChannel, http.MethodGet, ""},
		{"read key", GetChannelKey, http.MethodPost, ""},
		{"delete", DeleteChannel, http.MethodDelete, ""},
		{"copy", CopyChannel, http.MethodPost, ""},
		{"status", UpdateChannelStatus, http.MethodPut, `{"status":2}`},
		{"models", FetchUpstreamModels, http.MethodGet, ""},
		{"test", TestChannel, http.MethodGet, ""},
		{"balance", UpdateChannelBalance, http.MethodGet, ""},
		{"preview", FetchModels, http.MethodPost, fmt.Sprintf(`{"channel_id":%d,"type":1,"base_url":%q}`, channel.Id, upstream.URL)},
	} {
		t.Run(operation.name, func(t *testing.T) {
			response, raw := callChannelAPI(t, operation.handler, operation.method, "/api/channel/fixture", operation.body, idParam(channel.Id))
			assert.False(t, response.Success, raw)
			assert.NotContains(t, raw, channel.Key)
			assert.NotContains(t, raw, channel.Name)
		})
	}
	assert.Zero(t, upstreamCalls.Load())
	stored, err := model.GetChannelById(channel.Id, true)
	require.NoError(t, err, "relay's authorized lookup must still support tenant channels")
	assert.Equal(t, channel.Status, stored.Status)
	assert.Equal(t, channel.Key, stored.Key)
}

func TestMainChannelQueriesAndBulkMutationsPreserveTenant(t *testing.T) {
	setupChannelCreateTest(t)
	tag := "shared-main-and-tenant-tag"
	main := model.Channel{Name: "Main fixture", Type: constant.ChannelTypeOpenAI, Key: "main-key", Tag: &tag, Models: "main-model", Group: "main-fixture", Status: common.ChannelStatusEnabled}
	tenant := model.Channel{SubsiteID: 72, Name: "Tenant fixture", Type: constant.ChannelTypeOpenAI, Key: "tenant-key", Tag: &tag, Models: "tenant-model", Group: "s72:ch-1", Status: common.ChannelStatusEnabled}
	require.NoError(t, main.Insert())
	require.NoError(t, tenant.Insert())
	t.Cleanup(func() {
		assert.NoError(t, model.DB.Where("channel_id IN ?", []int{main.Id, tenant.Id}).Delete(&model.Ability{}).Error)
		assert.NoError(t, model.DB.Where("id IN ?", []int{main.Id, tenant.Id}).Delete(&model.Channel{}).Error)
	})
	for _, query := range []func() ([]*model.Channel, error){
		func() ([]*model.Channel, error) { return model.GetAllChannels(0, 0, true, false) },
		func() ([]*model.Channel, error) { return model.SearchChannels("fixture", "", "", false) },
		func() ([]*model.Channel, error) { return model.GetChannelsByTag(tag, false, true) },
		func() ([]*model.Channel, error) { return model.GetChannelsByIds([]int{main.Id, tenant.Id}) },
	} {
		rows, err := query()
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, main.Id, rows[0].Id)
	}
	total, err := model.CountAllChannels()
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	rows, err := findEnabledChannelsAfterID(context.Background(), 0, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, main.Id, rows[0].Id)
	require.NoError(t, model.DisableChannelByTag(tag))
	stored, err := model.GetChannelById(tenant.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	var ability model.Ability
	require.NoError(t, model.DB.Where("channel_id = ?", tenant.Id).First(&ability).Error)
	assert.True(t, ability.Enabled)
	require.NoError(t, model.EnableChannelByTag(tag))
	priority, weight := int64(17), uint(5)
	require.NoError(t, model.EditChannelByTag(tag, nil, nil, nil, nil, &priority, &weight, nil, nil))
	require.NoError(t, model.DB.Where("channel_id = ?", tenant.Id).First(&ability).Error)
	require.NotNil(t, ability.Priority)
	assert.NotEqual(t, priority, *ability.Priority)
	newTag := "main-only-tag"
	require.NoError(t, model.BatchSetChannelTag([]int{main.Id, tenant.Id}, &newTag))
	stored, err = model.GetChannelById(tenant.Id, true)
	require.NoError(t, err)
	assert.Equal(t, tag, stored.GetTag())
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", tenant.Id).Update("model", "tenant-sentinel").Error)
	_, _, err = model.FixAbility()
	require.NoError(t, err)
	ability = model.Ability{}
	require.NoError(t, model.DB.Where("channel_id = ?", tenant.Id).First(&ability).Error)
	assert.Equal(t, "tenant-sentinel", ability.Model, "main repair must not rebuild tenant-owned abilities")
	response, raw := callChannelAPI(t, BatchUpdateChannelStatus, http.MethodPost, "/api/channel/status/batch", fmt.Sprintf(`{"ids":[%d,%d],"status":2}`, main.Id, tenant.Id))
	require.True(t, response.Success, raw)
	stored, err = model.GetChannelById(tenant.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, stored.Status)
	deleted, err := model.BatchDeleteChannels([]int{main.Id, tenant.Id})
	require.NoError(t, err)
	assert.Equal(t, int64(1), deleted)
	_, err = model.GetChannelById(tenant.Id, true)
	require.NoError(t, err)
	var count int64
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", tenant.Id).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}
