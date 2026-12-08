package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"testing"
)

func TestTurnstileOptionOmittedFieldsKeepStoredValues(t *testing.T) {
	previousEnabled, previousSite, previousSecret := common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey
	t.Cleanup(func() {
		common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey = previousEnabled, previousSite, previousSecret
	})
	common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey = true, "stored-site", "stored-secret"
	for _, row := range []struct {
		name, key string
		value     any
		valid     bool
	}{
		{"enabled preserves omitted keys", "TurnstileCheckEnabled", true, true},
		{"new secret preserves omitted site", "TurnstileSecretKey", "new-secret", true},
		{"new site preserves omitted secret", "TurnstileSiteKey", "new-site", true},
		{"empty site while enabled", "TurnstileSiteKey", "", false},
		{"null site", "TurnstileSiteKey", nil, false},
		{"empty secret while enabled", "TurnstileSecretKey", "", false},
		{"null secret", "TurnstileSecretKey", nil, false},
		{"unrelated setting", "SystemName", "MapleAI", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := validateTurnstileOption(OptionUpdateRequest{Key: row.key, Value: row.value})
			if row.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
	common.TurnstileCheckEnabled = false
	assert.NoError(t, validateTurnstileOption(OptionUpdateRequest{Key: "TurnstileSiteKey", Value: ""}))
	common.TurnstileSiteKey = ""
	assert.Error(t, validateTurnstileOption(OptionUpdateRequest{Key: "TurnstileCheckEnabled", Value: true}))
	assert.NoError(t, validateTurnstileOption(OptionUpdateRequest{Key: "TurnstileCheckEnabled", Value: false}))
}
