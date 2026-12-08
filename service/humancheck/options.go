package humancheck

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// ValidateOptionUpdate rejects human-verification option values that could
// lock users out or that the verifiers would silently clamp: out-of-range Cap
// parameters, enabling Cap while the break-glass switch is set or while its
// token store cannot be reached, and malformed Turnstile hostnames. Other
// keys pass.
func ValidateOptionUpdate(ctx context.Context, key, value string) error {
	if bound, numeric := system_setting.MapleCapIntBounds[key]; numeric {
		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || !bound.Contains(parsed) {
			return common.NewMessage("{{option}} must be an integer between {{min}} and {{max}}",
				map[string]any{"option": key, "min": bound.Min, "max": bound.Max})
		}
		return nil
	}
	switch key {
	case "cap.enabled":
		enable, err := strconv.ParseBool(value)
		if err != nil {
			return common.NewMessage("Invalid parameters")
		}
		if !enable {
			return nil
		}
		if system_setting.CapForceDisabled() {
			return common.NewMessage("Cannot enable Cap while the CAP_FORCE_DISABLE environment variable is set")
		}
		if common.RedisEnabled {
			pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if common.RDB == nil || common.RDB.Ping(pingCtx).Err() != nil {
				return common.NewMessage("Cannot enable Cap because Redis is unreachable")
			}
		}
	case "turnstile.hostnames":
		for hostname := range strings.SplitSeq(value, ",") {
			hostname = strings.TrimSpace(hostname)
			if hostname != "" && !isPlainHostname(hostname) {
				return common.NewMessage("Enter hostnames only, separated by commas, without a scheme, port or path")
			}
		}
	}
	return nil
}

func isPlainHostname(hostname string) bool {
	if len(hostname) > 253 {
		return false
	}
	for label := range strings.SplitSeq(hostname, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := range len(label) {
			ch := label[i]
			if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') && ch != '-' {
				return false
			}
		}
	}
	return true
}
