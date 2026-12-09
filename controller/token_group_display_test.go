package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/require"
)

func TestTokenGroupDisplayPreservesHiddenRouteWithoutInternalFields(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_catalog.entries": `{"vip":{"label":"GPT","description":"Current route details","platform":"openai","hidden":true,"free_fast_enabled":true,"free_fast_channel_ids":[91],"image_rate_multiplier":0.25}}`,
	}))
	token := &model.Token{Id: 7, Group: "vip", Key: "original-secret"}
	response := buildMaskedTokenResponse(token)
	require.Equal(t, "vip", response.Group)
	require.Equal(t, "original-secret", token.Key)
	require.NotEqual(t, token.Key, response.Key)
	encoded, err := common.Marshal(response.GroupDisplay)
	require.NoError(t, err)
	require.JSONEq(t, `{"label":"GPT","desc":"Current route details","platform":"openai","free_fast_enabled":true,"free_fast_start_time":"14:00","free_fast_end_time":"17:00"}`, string(encoded))
	for _, group := range []string{"auto", ""} {
		require.Nil(t, buildMaskedTokenResponse(&model.Token{Group: group}).GroupDisplay)
	}
}

func TestTokenGroupDisplayKeepsTenantDescriptionsIsolated(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.SubsiteGroupConfig{}))
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_catalog.entries": `{"vip":{"label":"Main site label","description":"Main site description","platform":"openai","free_fast_enabled":true,"free_fast_channel_ids":[91]}}`,
	}))
	require.NoError(t, db.Create(&[]model.SubsiteGroupConfig{
		{SubsiteID: 1, Route: "vip", DisplayName: "Tenant one", Description: "First details", RateMultiplier: 0.7},
		{SubsiteID: 2, Route: "vip", DisplayName: "Tenant two", Description: "Second details", RateMultiplier: 0.9},
		{SubsiteID: 3, Route: "vip"},
	}).Error)
	for _, test := range []struct {
		siteID int
		label  string
		desc   string
	}{
		{1, "Tenant one", "First details"},
		{2, "Tenant two", "Second details"},
		{3, "vip", ""},
	} {
		display := buildTokenGroupDisplay(&model.Token{SubsiteID: test.siteID, Group: "vip"})
		require.NotNil(t, display)
		require.Equal(t, test.label, display.Label)
		require.Equal(t, test.desc, display.Description)
		require.Equal(t, "openai", display.Platform)
		require.True(t, display.FreeFastEnabled)
	}
	require.Nil(t, buildTokenGroupDisplay(&model.Token{SubsiteID: 4, Group: "vip"}))
}

func TestTokenGroupDisplayRespectsExplicitlyClearedDescription(t *testing.T) {
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	preserveGroupCatalog(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_catalog.entries": `{"vip":{"description":""}}`,
	}))
	require.Empty(t, buildTokenGroupDisplay(&model.Token{Group: "vip"}).Description)
}
