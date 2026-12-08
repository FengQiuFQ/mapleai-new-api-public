package service

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/config"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestGroupRetryRepricesExpressionEvenAtEqualRatio(t *testing.T) {
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error { saved[key] = value; return nil }))
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_ratio":    `{"a":0.3,"b":0.3}`,
		"billing_setting.group_billing_expr": `{"b":{"shared-model":"tier(\"b\", p * 10 + c * 30)"}}`,
	}))
	info := &relaycommon.RelayInfo{
		OriginModelName: "shared-model",
		UsingGroup:      "b",
		PriceData:       hosttypes.PriceData{GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 0.3}},
		TieredBillingSnapshot: &billingexpr.BillingSnapshot{
			BillingMode: "tiered_expr", ModelName: "shared-model", GroupName: "a", GroupRatio: 0.3,
			ExprString: `tier("a", p * 2)`, EstimatedPromptTokens: 1000, QuotaPerUnit: 500000,
			PreConsumeMultiplier: 1, EstimatedQuotaBeforeGroup: 1000, EstimatedQuotaAfterGroup: 300,
		},
	}
	snap, err := refreshTieredBillingGroup(info)
	require.NoError(t, err)
	require.Equal(t, "b", snap.GroupName)
	require.Equal(t, 1500, snap.EstimatedQuotaAfterGroup)
	actual, err := billingexpr.ComputeTieredQuota(snap, billingexpr.TokenParams{P: 1000, C: 100, Len: 1000})
	require.NoError(t, err)
	require.Equal(t, 1950, actual.ActualQuotaAfterGroup)

	// An administrator editing the same group mid-request cannot reprice it.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"group_ratio_setting.group_ratio":    `{"a":0.3,"b":0.9}`,
		"billing_setting.group_billing_expr": `{"b":{"shared-model":"tier(\"changed\", p * 99)"}}`,
	}))
	same, err := refreshTieredBillingGroup(info)
	require.NoError(t, err)
	require.Equal(t, `tier("b", p * 10 + c * 30)`, same.ExprString)
	require.Equal(t, 0.3, same.GroupRatio)
}
