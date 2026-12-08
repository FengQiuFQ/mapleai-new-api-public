package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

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
