package billingexpr

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageTraceFollowsEvaluatedBranch(t *testing.T) {
	for _, test := range []struct {
		name, expression, body string
		want                   []string
	}{
		{name: "pure constant", expression: `tier("call", 0.5)`},
		{name: "unused media branch", expression: `tier("x", param("kind") == "call" ? 0.5 : u("seconds") * 0.1)`, body: `{"kind":"call"}`},
		{name: "selected media branch", expression: `tier("x", param("kind") == "call" ? 0.5 : u("seconds") * 0.1)`, body: `{"kind":"media"}`, want: []string{"seconds"}},
		{name: "condition uses a meter", expression: `tier("x", u("seconds") > 2 ? 0.5 : 0.25)`, want: []string{"seconds"}},
		{name: "trim and preserve access order", expression: `tier("x", u(" seconds ") * 0.1 + u("pages") * 0.2)`, want: []string{"seconds", "pages"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, trace, err := RunExprWithRequest(test.expression, TokenParams{}, RequestInput{Body: []byte(test.body), Usage: map[string]any{"seconds": 3, "pages": 2}})
			require.NoError(t, err)
			assert.Equal(t, test.want, trace.UsageFields)
		})
	}
}

func TestTaskSettlementUsesFrozenRateOfEvaluatedBranch(t *testing.T) {
	media, perRequest := 0.25, 2.0
	expression := `param("mode") == "call" ? tier("call", 1) : tier("media", u("seconds"))`
	snapshot := &BillingSnapshot{ExprString: expression, ExprHash: ExprHashString(expression), TaskUsageBilling: true,
		QuotaPerUnit: 100, GroupRatio: 9, MediaGroupRatio: &media, PerRequestGroupRatio: &perRequest}
	for _, test := range []struct {
		name, body string
		wantQuota  int
		wantRatio  float64
	}{
		{"call branch ignores unused meter", `{"mode":"call"}`, 200, 2},
		{"media branch uses frozen media rate", `{"mode":"media"}`, 75, 0.25},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := ComputeTieredQuotaWithRequest(snapshot, TokenParams{}, RequestInput{Body: []byte(test.body), Usage: map[string]any{"seconds": float64(3)}})
			require.NoError(t, err)
			assert.Equal(t, test.wantQuota, result.ActualQuotaAfterGroup)
			require.NotNil(t, result.GroupRatioUsed)
			assert.Equal(t, test.wantRatio, *result.GroupRatioUsed)
			assert.Equal(t, 9.0, snapshot.GroupRatio, "evaluation keeps the original receipt immutable")
		})
	}
	snapshot.MediaGroupRatio, snapshot.PerRequestGroupRatio = nil, nil
	legacy, err := ComputeTieredQuotaWithRequest(snapshot, TokenParams{}, RequestInput{Body: []byte(`{"mode":"call"}`)})
	require.NoError(t, err)
	assert.Equal(t, 900, legacy.ActualQuotaAfterGroup)
	assert.Nil(t, legacy.GroupRatioUsed)
}

func TestSettlementUsesFrozenRateOfActualBillingUnit(t *testing.T) {
	media, perRequest := 0.25, 2.0
	for _, test := range []struct {
		name, expression string
		params           TokenParams
		count            *int
		wantQuota        int
		wantRatio        float64
	}{
		{"request branch", `len == 0 ? tier("call", fixed(1)) : tier("tokens", p)`, TokenParams{}, nil, 200, 2},
		{"token branch", `len == 0 ? tier("call", fixed(1)) : tier("tokens", p)`, TokenParams{P: 1_000_000, Len: 1_000_000}, nil, 25, 0.25},
		{"image units", `tier("images", fixed(1)) * image_count`, TokenParams{}, new(3), 75, 0.25},
	} {
		t.Run(test.name, func(t *testing.T) {
			snapshot := &BillingSnapshot{ExprString: test.expression, ExprHash: ExprHashString(test.expression), QuotaPerUnit: 100,
				GroupRatio: 9, MediaGroupRatio: &media, PerRequestGroupRatio: &perRequest}
			result, err := ComputeTieredQuotaWithRequest(snapshot, test.params, RequestInput{ImageCount: test.count})
			require.NoError(t, err)
			assert.Equal(t, test.wantQuota, result.ActualQuotaAfterGroup)
			require.NotNil(t, result.GroupRatioUsed)
			assert.Equal(t, test.wantRatio, *result.GroupRatioUsed)
			assert.Equal(t, 9.0, snapshot.GroupRatio)
		})
	}
}
