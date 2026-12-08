package billing_setting

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestGroupBillingValidationRejectsUnbillableExpressions(t *testing.T) {
	for _, value := range []string{`null`, `{"":{}}`, `{"a":{"shared":"tier(\"bad\", p * -1)"}}`, `{"a":{"shared":"u(\"seconds\")"}}`} {
		require.Error(t, ValidateGroupBillingExprJSON(value), value)
	}
	require.NoError(t, ValidateGroupBillingExprJSON(`{"a":{"shared":"tier(\"free\", p * 0 + c * 0)"}}`))
}
