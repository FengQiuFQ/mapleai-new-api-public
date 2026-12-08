package controller

import (
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"strings"
)

// This target persists one setting per request. The other two Turnstile fields
// therefore remain stored values, while explicit empty or null has its own
// clearing intent and is validated against the resulting enabled state.
func validateTurnstileOption(option OptionUpdateRequest) error {
	if option.Key != "TurnstileCheckEnabled" && option.Key != "TurnstileSiteKey" && option.Key != "TurnstileSecretKey" {
		return nil
	}
	enabled, site, secret := common.TurnstileCheckEnabled, common.TurnstileSiteKey, common.TurnstileSecretKey
	if option.Key == "TurnstileCheckEnabled" {
		switch value := option.Value.(type) {
		case bool:
			enabled = value
		case string:
			switch value {
			case "true":
				enabled = true
			case "false":
				enabled = false
			default:
				return common.NewMessage("Invalid parameters")
			}
		default:
			return common.NewMessage("Invalid parameters")
		}
	} else {
		value, ok := option.Value.(string)
		if !ok {
			return common.NewMessage("Invalid parameters")
		}
		if option.Key == "TurnstileSiteKey" {
			site = value
		} else {
			secret = value
		}
	}
	if enabled && (strings.TrimSpace(site) == "" || strings.TrimSpace(secret) == "") {
		return fmt.Errorf("Turnstile verification requires both a site key and a secret key when enabled")
	}
	return nil
}
