package service

import (
	"context"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// TurnstileVerifiedHostnameAllowed treats the Siteverify hostname as evidence,
// never an incoming Host/Origin header. Main-site tokens cannot use an active
// tenant domain even when an operator accidentally lists it as a main host.
func TurnstileVerifiedHostnameAllowed(ctx context.Context, config *HumanVerificationConfig, hostname string) (bool, error) {
	hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if config.Hostname != "" {
		return hostname != "" && strings.EqualFold(strings.TrimSuffix(config.Hostname, "."), hostname), nil
	}
	if !system_setting.TurnstileHostnameAllowed(hostname) {
		return false, nil
	}
	if model.DB == nil {
		return true, nil
	}
	var count int64
	err := model.DB.WithContext(ctx).Model(&model.SubsiteDomain{}).
		Where("domain = ? AND status = ? AND dns_verified_at IS NOT NULL AND cname_verified_at IS NOT NULL AND cert_status = ?", hostname, model.SubsiteActive, "valid").Count(&count).Error
	return count == 0 && err == nil, err
}
