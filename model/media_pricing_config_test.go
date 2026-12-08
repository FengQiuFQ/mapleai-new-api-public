package model

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelPricingMediaCASPreservesOlderDraftsAndExplicitZero(t *testing.T) {
	key := billing_setting.BillingMediaTypeOption
	values := defaultPricingMaps()
	values[key]["fixture"] = "image"
	before := ModelPricingVersion(modelPricingValues(values, "fixture"))
	replaceModelPricing(values, "fixture", PricingValues{"ModelPrice": float64(0)})
	assert.Equal(t, "image", values[key]["fixture"], "an old editor does not clear the media contract")
	assert.Equal(t, float64(0), values["ModelPrice"]["fixture"])
	require.NoError(t, validateModelPricing("fixture", PricingValues{key: "video"}, PricingValues{}))
	replaceModelPricing(values, "fixture", PricingValues{key: "video", "ModelPrice": float64(0)})
	assert.NotEqual(t, before, ModelPricingVersion(modelPricingValues(values, "fixture")))
	replaceModelPricing(values, "fixture", PricingValues{key: ""})
	assert.NotContains(t, values[key], "fixture")
	for _, invalid := range []any{nil, float64(1), "audio", map[string]any{"type": "image"}} {
		assert.Error(t, validateModelPricing("fixture", PricingValues{key: invalid}, PricingValues{}))
	}
}
