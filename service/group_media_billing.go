package service

import (
	"fmt"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
)

// ResolveBillingGroupRatio freezes the real model and price-kind rate. Tenant
// callers first authorize and store their immutable route snapshot; both the
// relay helper and retry expression refresh use this same arithmetic.
func ResolveBillingGroupRatio(info *relaycommon.RelayInfo, perCall bool) hosttypes.GroupRatioInfo {
	name := info.GetBillingModelName()
	key := fmt.Sprintf("%s\x00%s\x00%t", info.UsingGroup, name, perCall)
	if frozen, ok := info.SubsiteGroupPrices[key]; ok {
		return frozen
	}
	price := hosttypes.GroupRatioInfo{GroupRatio: ratio_setting.GetGroupRatio(info.UsingGroup), GroupSpecialRatio: -1}
	if special, ok := ratio_setting.GetGroupGroupRatio(info.UserGroup, info.UsingGroup); ok {
		price.GroupRatio, price.GroupSpecialRatio, price.HasSpecialRatio = special, special, true
	}
	price.GroupRatio = system_setting.ResolveGroupMediaRate(info.UsingGroup, billing_setting.GetBillingMediaType(name), perCall, price.GroupRatio)
	if price.HasSpecialRatio {
		price.GroupSpecialRatio = price.GroupRatio
	}
	if snapshot := info.SubsiteBillingSnapshots[info.UsingGroup]; snapshot != nil {
		price.GroupRatio *= snapshot.EffectiveRate
		if price.HasSpecialRatio {
			price.GroupSpecialRatio *= snapshot.EffectiveRate
		}
	}
	if info.SubsiteGroupPrices == nil {
		info.SubsiteGroupPrices = make(map[string]hosttypes.GroupRatioInfo)
	}
	info.SubsiteGroupPrices[key] = price
	return price
}
