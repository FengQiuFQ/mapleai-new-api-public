package service

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

func GetUserUsableGroups(userGroup string) map[string]string {
	if policy, managed := model.CurrentPricingGroups().Access[userGroup]; managed {
		groups := make(map[string]string, len(policy.Routes)+1)
		catalog := setting.GetUserUsableGroupsCopy()
		for _, route := range policy.Routes {
			if route != "auto" && ratio_setting.ContainsGroupRatio(route) {
				groups[route] = catalog[route]
			}
		}
		if desc, enabled := catalog["auto"]; enabled && len(groups) > 0 {
			groups["auto"] = desc
		}
		return groups
	}
	return model.LegacyUserUsableGroups(userGroup)
}

func GroupInUserUsableGroups(userGroup, groupName string) bool {
	_, ok := GetUserUsableGroups(userGroup)[groupName]
	return ok
}

func IsUserSelectableGroup(userGroup, groupName string) bool {
	if groupName == "" || groupName == "auto" {
		return false
	}
	return GroupInUserUsableGroups(userGroup, groupName) && ratio_setting.ContainsGroupRatio(groupName)
}

// GetUserAutoGroup preserves configured priority and discovers newly usable
// groups on every resolution. Model availability is applied by the selector.
func GetUserAutoGroup(userGroup string) []string {
	candidates := slices.Clone(setting.GetAutoGroups())
	additional := make([]string, 0)
	for group := range GetUserUsableGroups(userGroup) {
		if !slices.Contains(candidates, group) {
			additional = append(additional, group)
		}
	}
	slices.Sort(additional)
	candidates = append(candidates, additional...)
	autoGroups := make([]string, 0)
	seen := make(map[string]struct{})
	for _, group := range candidates {
		if !IsUserSelectableGroup(userGroup, group) {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		autoGroups = append(autoGroups, group)
	}
	return autoGroups
}

// FilterUserTokenAutoGroups applies current permissions before the current
// per-token limit. It intentionally does not fall back to the global Auto list.
func FilterUserTokenAutoGroups(userGroup string, groups []string) []string {
	maxCount := setting.GetMaxTokenAutoGroups()
	filtered := make([]string, 0, min(len(groups), maxCount))
	seen := make(map[string]struct{})
	for _, group := range groups {
		if !IsUserSelectableGroup(userGroup, group) {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		filtered = append(filtered, group)
		if len(filtered) == maxCount {
			break
		}
	}
	return filtered
}

// GetRequestAutoGroups resolves the ordered Auto groups for the current token.
// The absence of the context value means that the token inherits the complete
// global Auto list; a present (even empty) value is an explicit token snapshot.
func GetRequestAutoGroups(c *gin.Context, userGroup string) []string {
	value, ok := common.GetContextKey(c, constant.ContextKeyTokenAutoGroups)
	if c.Request != nil {
		if _, tenant := SubsiteTenantFromContext(c.Request.Context()); tenant {
			if !ok {
				rows, err := GetSubsiteRequestGroups(c.Request.Context(), c.GetInt("id"))
				if err != nil {
					return []string{}
				}
				groups := make([]string, 0, len(rows))
				for _, row := range rows {
					groups = append(groups, row.Route)
				}
				return groups
			}
			groups, valid := value.([]string)
			if !valid {
				return []string{}
			}
			return FilterRequestTokenAutoGroups(c, userGroup, groups)
		}
	}
	if !ok {
		return GetUserAutoGroup(userGroup)
	}
	groups, ok := value.([]string)
	if !ok {
		return []string{}
	}
	return FilterUserTokenAutoGroups(userGroup, groups)
}

// GetGroupsEnabledModels 按 groups 顺序获取各分组启用的模型并去重
func GetGroupsEnabledModels(groups []string) ([]string, error) {
	seen := make(map[string]struct{})
	models := make([]string, 0)
	for _, group := range groups {
		groupModels, err := model.GetGroupEnabledModels(group)
		if err != nil {
			return nil, err
		}
		for _, modelName := range groupModels {
			if _, ok := seen[modelName]; !ok {
				seen[modelName] = struct{}{}
				models = append(models, modelName)
			}
		}
	}
	return models, nil
}

// GetUserGroupRatio 获取用户使用某个分组的倍率
// userGroup 用户分组
// group 需要获取倍率的分组
func GetUserGroupRatio(userGroup, group string) float64 {
	ratio := ratio_setting.GetGroupRatio(group)
	if special, ok := ratio_setting.GetGroupGroupRatio(userGroup, group); ok {
		ratio = special
	}
	if rate := model.CurrentPricingGroups().Groups[userGroup][group]; rate > 0 {
		return min(rate, ratio)
	}
	return ratio
}

// UserGroupAllowsModel is shared by discovery and execution. API modifiers
// have the same interpretation as token model restrictions.
func UserGroupAllowsModel(userGroup, name string) bool {
	policy, managed := model.CurrentPricingGroups().Access[userGroup]
	if !managed || policy.Models == nil {
		return true
	}
	matching := ratio_setting.FormatMatchingModelName(name)
	routing := ratio_setting.RoutingMatchModelName(name)
	aliases := constant.DeepSeekToolModelAliases(name)
	for _, allowed := range policy.Models {
		if allowed == name || allowed == matching || allowed == routing || slices.Contains(aliases, allowed) {
			return true
		}
	}
	return false
}

func FilterUserGroupModels(userGroup string, names []string) []string {
	filtered := make([]string, 0, len(names))
	for _, name := range names {
		if UserGroupAllowsModel(userGroup, name) {
			filtered = append(filtered, name)
		}
	}
	return filtered
}
