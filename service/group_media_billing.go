package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
)

// ResolveAccountGroupRatio accepts the authenticated owner, not the token's
// route, as the identity for a main-site personal discount.
func ResolveAccountGroupRatio(userID, siteID int, userGroup, route string) hosttypes.GroupRatioInfo {
	price := hosttypes.GroupRatioInfo{GroupRatio: ratio_setting.GetGroupRatio(route), GroupSpecialRatio: -1}
	if special, ok := ratio_setting.GetGroupGroupRatio(userGroup, route); ok {
		price.GroupRatio, price.GroupSpecialRatio, price.HasSpecialRatio = special, special, true
	}
	if siteID == 0 && userGroup != "" {
		customers := model.CurrentPricingGroups()
		if rate := customers.Groups[customers.Members[userID]][route]; userID > 0 && rate > 0 && rate < price.GroupRatio {
			price.GroupRatio, price.GroupSpecialRatio, price.HasSpecialRatio = rate, rate, true
		}
		if rate, ok := ratio_setting.GetAccountDiscount(userID, route, price.GroupRatio); ok {
			price.GroupRatio, price.GroupSpecialRatio, price.HasSpecialRatio = rate, rate, true
		}
	}
	return price
}

// ResolveBillingGroupRatio freezes the real model and price-kind rate. Tenant
// callers first authorize and store their immutable route snapshot; both the
// relay helper and retry expression refresh use this same arithmetic.
func ResolveBillingGroupRatio(info *relaycommon.RelayInfo, perCall bool) hosttypes.GroupRatioInfo {
	name := info.GetBillingModelName()
	key := fmt.Sprintf("%s\x00%s\x00%t", info.UsingGroup, name, perCall)
	if frozen, ok := info.SubsiteGroupPrices[key]; ok {
		return frozen
	}
	price := ResolveAccountGroupRatio(info.UserId, info.PerformanceSubsiteID, info.UserGroup, info.UsingGroup)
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
