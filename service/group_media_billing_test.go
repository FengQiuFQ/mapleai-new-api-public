package service

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPersonalRateUsesResolvedRouteAndPreservesOtherAccounts(t *testing.T) {
	orig := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"group_ratio_setting.group_ratio":       orig["group_ratio_setting.group_ratio"],
			"group_ratio_setting.group_group_ratio": orig["group_ratio_setting.group_group_ratio"],
		}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_ratio":       `{"basic":0.15,"pro":0.24,"enterprise":0.32,"other":0.05}`,
		"group_ratio_setting.group_group_ratio": `{"@user:41":{"basic":0.13,"pro":0.22,"enterprise":0.28,"other":0.28},"vip":{"basic":0.11}}`,
	}))
	info := &relaycommon.RelayInfo{UserId: 41, UserGroup: "default", OriginModelName: "chat"}
	for _, row := range []struct {
		route string
		want  float64
	}{{"basic", 0.13}, {"pro", 0.22}, {"enterprise", 0.28}, {"other", 0.05}} {
		info.UsingGroup = row.route
		assert.Equal(t, row.want, ResolveBillingGroupRatio(info, false).GroupRatio, row.route)
	}
	for _, row := range []struct {
		id    int
		group string
		site  int
		want  float64
	}{{42, "default", 0, 0.15}, {42, "@user:41", 0, 0.15}, {41, "vip", 0, 0.11}, {41, "default", 1, 0.15}, {41, "", 0, 0.13}, {41, "", 1, 0.15}} {
		req := &relaycommon.RelayInfo{UserId: row.id, UserGroup: row.group, UsingGroup: "basic", PerformanceSubsiteID: row.site}
		assert.Equal(t, row.want, ResolveBillingGroupRatio(req, false).GroupRatio)
	}
}

func TestMediaGroupRateUsesExplicitTypeAndFrozenTenantRate(t *testing.T) {
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(k, v string) error { saved[k] = v; return nil }))
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_ratio":       `{"media":2,"fallback":3}`,
		"group_ratio_setting.group_group_ratio": `{"vip":{"media":0.5}}`,
		"group_catalog.entries":                 `{"media":{"image_rate_independent":true,"image_rate_multiplier":0.25,"video_rate_independent":true,"video_rate_multiplier":0},"fallback":{"image_rate_independent":true}}`,
		"billing_setting.billing_media_type":    `{"image-price":"image","video-price":"video"}`,
		"billing_setting.group_billing_expr":    `{"fallback":{"image-price":"tier(\"request\", fixed(0.1))"}}`,
	}))
	for _, tc := range []struct {
		name, model, group string
		perCall            bool
		want               float64
	}{
		{"explicit image replaces user discount", "image-price", "media", false, 0.25},
		{"explicit zero video remains free", "video-price", "media", false, 0},
		{"missing independent value means one", "image-price", "fallback", false, 1},
		{"provider-like name does not imply media", "gpt-image-like", "media", false, 0.5},
		{"fixed per-request retains user discount", "image-price", "media", true, 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{OriginModelName: tc.model, UsingGroup: tc.group, UserGroup: "vip"}
			assert.Equal(t, tc.want, ResolveBillingGroupRatio(info, tc.perCall).GroupRatio)
		})
	}
	info := &relaycommon.RelayInfo{OriginModelName: "image-price", UsingGroup: "media", UserGroup: "vip", SubsiteBillingSnapshots: map[string]*hosttypes.SubsiteBillingSnapshot{"media": {EffectiveRate: 1.6}}}
	assert.InDelta(t, 0.4, ResolveBillingGroupRatio(info, false).GroupRatio, 1e-9)
	assert.InDelta(t, 0.8, ResolveBillingGroupRatio(info, true).GroupRatio, 1e-9)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"media":{"image_rate_independent":true,"image_rate_multiplier":9}}`}))
	assert.InDelta(t, 0.4, ResolveBillingGroupRatio(info, false).GroupRatio, 1e-9, "a retry retains the original media price")
	info.UsingGroup = "fallback"
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{BillingMode: "tiered_expr", ModelName: "image-price", GroupName: "media", EstimatedPromptTokens: 10, QuotaPerUnit: 500000, PreConsumeMultiplier: 1}
	snapshot, err := refreshTieredBillingGroup(info)
	require.NoError(t, err)
	assert.Equal(t, 3.0, snapshot.GroupRatio, "an auto-route fixed branch uses its ordinary rate")
	assert.Equal(t, billingexpr.BillingUnitRequest, snapshot.EstimatedBillingUnit)
	assert.Error(t, system_setting.ValidateGroupCatalogEntries(`{"media":{"image_rate_multiplier":-1}}`))
}
