package billingexpr

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRequestPricingAtFreezesPeakBoundary(t *testing.T) {
	expression := `hour("Asia/Shanghai") >= 9 ? tier("peak", p * 2) : tier("off_peak", p)`
	for _, tc := range []struct {
		at   string
		want float64
		tier string
	}{
		{"2026-12-07T00:59:59Z", 10, "off_peak"},
		{"2026-12-07T01:00:00Z", 20, "peak"},
	} {
		t.Run(tc.at, func(t *testing.T) {
			at, err := time.Parse(time.RFC3339, tc.at)
			require.NoError(t, err)
			input := RequestInput{PricingAt: at}
			for range 2 {
				amount, trace, err := RunExprWithRequest(expression, TokenParams{P: 10}, input)
				require.NoError(t, err)
				assert.Equal(t, tc.want, amount)
				assert.Equal(t, tc.tier, trace.MatchedTier)
			}
		})
	}
}

func TestRequestPricingAtAppliesAllCalendarFunctions(t *testing.T) {
	at := time.Date(2026, time.December, 31, 23, 59, 0, 0, time.UTC)
	expression := `tier("calendar", hour("Asia/Shanghai")*10000 + minute("Asia/Shanghai")*100 + weekday("Asia/Shanghai")*10 + month("Asia/Shanghai") + day("Asia/Shanghai"))`
	value, _, err := RunExprWithRequest(expression, TokenParams{}, RequestInput{PricingAt: at})
	require.NoError(t, err)
	// 2027-01-01 07:59 Friday in Shanghai.
	assert.Equal(t, float64(70000+5900+50+1+1), value)
	for _, zone := range []string{"", "Invalid/Zone"} {
		assert.Equal(t, at, timeAtInZone(at, zone))
	}
}
