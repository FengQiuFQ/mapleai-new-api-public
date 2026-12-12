package helper

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelPriceHelperUsesSelectedGroupPrice(t *testing.T) {
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error { saved[key] = value; return nil }))
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_ratio":       `{"a":1,"b":1,"default":1,"free":1}`,
		"group_ratio_setting.group_group_ratio": `{"@user:41":{"a":0.13,"b":0.22,"default":0.28}}`,
		"billing_setting.billing_mode":          `{"shared-model":"tiered_expr"}`,
		"billing_setting.billing_expr":          `{"shared-model":"tier(\"base\", p * 9 + c * 20)"}`,
		"billing_setting.group_billing_expr":    `{"a":{"shared-model":"tier(\"a\", p * 2 + c * 8)"},"b":{"shared-model":"tier(\"b\", p * 5 + c * 10)"},"free":{"shared-model":"tier(\"free\", p * 0 + c * 0)"}}`,
	}))
	for _, tc := range []struct {
		group string
		user  int
		want  int
	}{{"a", 0, 1400}, {"b", 0, 3000}, {"free", 0, 0}, {"default", 0, 5500}, {"a", 41, 182}, {"b", 41, 660}, {"default", 41, 1540}} {
		t.Run(tc.group, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{UserId: tc.user, OriginModelName: "shared-model", UserGroup: "default", UsingGroup: tc.group}
			_, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
			require.NoError(t, err)
			require.Equal(t, "shared-model", info.TieredBillingSnapshot.ModelName)
			require.Equal(t, tc.group, info.TieredBillingSnapshot.GroupName)
			settled, err := billingexpr.ComputeTieredQuota(info.TieredBillingSnapshot, billingexpr.TokenParams{P: 1000, C: 100, Len: 1000})
			require.NoError(t, err)
			require.Equal(t, tc.want, settled.ActualQuotaAfterGroup)
		})
	}
}

func TestModelPriceHelperFreezesMediaAndRequestRatesFromActualBranch(t *testing.T) {
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error { saved[key] = value; return nil }))
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":          `{"image-price":"tiered_expr"}`,
		"billing_setting.billing_expr":          `{"image-price":"len < 2000 ? tier(\"request\", fixed(0.01)) : tier(\"tokens\", p * 2)"}`,
		"billing_setting.billing_media_type":    `{"image-price":"image"}`,
		"group_ratio_setting.group_ratio":       `{"media":2}`,
		"group_ratio_setting.group_group_ratio": `{"vip":{"media":0.5}}`,
		"group_catalog.entries":                 `{"media":{"image_rate_independent":true,"image_rate_multiplier":0.25}}`,
	}))
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{OriginModelName: "image-price", UserGroup: "vip", UsingGroup: "media"}
	price, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 2500, price.QuotaToPreConsume)
	assert.Equal(t, 0.5, price.GroupRatioInfo.GroupRatio)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_group_ratio": `{"vip":{"media":7}}`,
		"group_catalog.entries":                 `{"media":{"image_rate_independent":true,"image_rate_multiplier":9}}`,
	}))
	settled, err := billingexpr.ComputeTieredQuota(info.TieredBillingSnapshot, billingexpr.TokenParams{P: 3000, Len: 3000})
	require.NoError(t, err)
	assert.Equal(t, 750, settled.ActualQuotaAfterGroup)
	require.NotNil(t, settled.GroupRatioUsed)
	assert.Equal(t, 0.25, *settled.GroupRatioUsed)

	previousPrice := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrice)) })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"image-price":0.01}`))
	legacy := &relaycommon.RelayInfo{OriginModelName: "image-price", UserGroup: "vip", UsingGroup: "media"}
	perCall, err := ModelPriceHelperPerCall(ctx, legacy)
	require.NoError(t, err)
	assert.Equal(t, 7.0, perCall.GroupRatioInfo.GroupRatio, "legacy request prices use the current ordinary rate")
}
