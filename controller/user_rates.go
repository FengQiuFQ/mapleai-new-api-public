package controller

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type personalRate struct {
	Group string  `json:"group"`
	Ratio float64 `json:"ratio"`
}

type personalRateEdit struct {
	Revision   string         `json:"revision"`
	Rates      []personalRate `json:"rates"`
	Membership *string        `json:"membership"`
}

type personalRateOption struct {
	Group  string   `json:"group"`
	Label  string   `json:"label"`
	Base   float64  `json:"base"`
	Ratio  float64  `json:"ratio"`
	Models []string `json:"models,omitempty"`
}

var errPersonalRateConflict = errors.New("personal pricing changed")
var errPersonalRateInvalid = errors.New("invalid personal pricing")

func pricingAdministrator(c *gin.Context) bool {
	return c.GetInt("role") >= common.RoleAdminUser && c.GetInt("id") > 0 && c.GetInt("user_subsite_id") == 0 &&
		c.Request != nil && service.SubsiteTenantID(c.Request.Context()) == 0
}

func canEditPersonalRates(c *gin.Context, user *model.User) bool {
	return pricingAdministrator(c) && c.GetInt("id") != user.Id && user.Role == common.RoleCommonUser && user.SubsiteID == 0
}

func applyUserPricingLabels(c *gin.Context, users []*model.User, members map[int]string) {
	if !pricingAdministrator(c) {
		return
	}
	for _, user := range users {
		if user.SubsiteID == 0 {
			user.PricingGroup = user.Group
			if group := members[user.Id]; group != "" {
				user.PricingGroup = group
			}
		}
	}
}

func priceRevision(values ...any) string {
	encoded, _ := common.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

func personalRateRevision(user *model.User, rates map[string]float64, pricing *model.UserPricingGroups) string {
	if rates == nil {
		rates = map[string]float64{}
	}
	return priceRevision(user.Id, user.Group, rates, pricing.Members[user.Id], pricing.Groups, pricing.Access)
}

func personalRateSettings(user *model.User, userGroup string) gin.H {
	pricing, rates := model.AccountPricing(user.Id)
	groups := make([]personalRateOption, 0)
	for group := range service.GetUserUsableGroups(userGroup) {
		if group == "" || group == "auto" || !ratio_setting.ContainsGroupRatio(group) {
			continue
		}
		groups = append(groups, personalRateOption{Group: group, Label: system_setting.GetGroupDisplay(group).Label,
			Base: ratio_setting.GetGroupRatio(group), Ratio: service.GetUserGroupRatio(userGroup, group)})
	}
	slices.SortFunc(groups, func(a, b personalRateOption) int { return strings.Compare(a.Group, b.Group) })
	choices := maps.Clone(pricing.Groups)
	choices["default"] = pricing.Groups["default"]
	choices[user.Group] = pricing.Groups[user.Group]
	for name, rates := range choices {
		if rates == nil {
			choices[name] = map[string]float64{}
		}
	}
	return gin.H{"revision": personalRateRevision(user, rates, pricing), "groups": groups, "rates": rates,
		"membership": userGroup, "price_groups": choices}
}

func savePersonalRates(c *gin.Context, id int, edit *personalRateEdit, profileGroup string, saveProfile func(*gorm.DB) error, audit map[string]any) error {
	return model.UpdateUserPricing(func(tx *gorm.DB, pricing *model.UserPricingGroups, all map[string]map[string]float64) error {
		user, err := model.LockPersonalRateUser(tx, id)
		if err != nil {
			return err
		}
		key := ratio_setting.AccountPriceKey(id)
		old := all[key]
		if !canEditPersonalRates(c, user) || edit.Revision != personalRateRevision(user, old, pricing) {
			return errPersonalRateConflict
		}
		if edit.Rates == nil {
			return errPersonalRateInvalid
		}
		targetGroup := user.Group
		if edit.Membership != nil {
			targetGroup = *edit.Membership
			if targetGroup == "" {
				targetGroup = "default"
			}
			if profileGroup != "" && profileGroup != targetGroup {
				return errPersonalRateInvalid
			}
		} else if profileGroup != "" {
			targetGroup = profileGroup
		}
		if targetGroup != user.Group && !knownUserGroup(targetGroup) {
			return errPersonalRateInvalid
		}
		oldGroup := user.Group
		user.Group = targetGroup
		delete(pricing.Members, id)
		next := make(map[string]float64, len(edit.Rates))
		for _, row := range edit.Rates {
			if _, duplicate := next[row.Group]; duplicate || row.Ratio <= 0 || math.IsNaN(row.Ratio) || math.IsInf(row.Ratio, 0) {
				return errPersonalRateInvalid
			}
			// An unavailable route or a subsequently cheaper group price can be
			// retained or removed, never assigned as a new discount.
			if old[row.Group] != row.Ratio {
				if !service.IsUserSelectableGroup(user.Group, row.Group) {
					return errPersonalRateInvalid
				}
				regular := service.GetUserGroupRatio(user.Group, row.Group)
				if rate := pricing.Groups[user.Group][row.Group]; rate > 0 {
					regular = min(regular, rate)
				}
				if row.Ratio >= regular {
					return errPersonalRateInvalid
				}
			}
			next[row.Group] = row.Ratio
		}
		if len(next) == 0 {
			delete(all, key)
		} else {
			all[key] = next
		}
		audit["personal_rates_before"], audit["personal_rates_after"] = old, next
		audit["user_group_before"], audit["user_group_after"] = oldGroup, targetGroup
		if saveProfile != nil {
			return saveProfile(tx)
		}
		if targetGroup != oldGroup {
			if _, err := model.IncrementUserAuthVersionWithTx(tx, id); err != nil {
				return err
			}
			return tx.Model(&model.User{}).Where("id = ?", id).Update("group", targetGroup).Error
		}
		return nil
	})
}

func knownUserGroup(name string) bool {
	if name == "" || name == "auto" {
		return false
	}
	_, managed := model.CurrentPricingGroups().Groups[name]
	if name == "default" || managed || ratio_setting.ContainsGroupRatio(name) {
		return true
	}
	var existing model.User
	return model.DB.Select("id").Where(map[string]any{"subsite_id": 0, "group": name}).First(&existing).Error == nil
}

func GetUserPricingGroups(c *gin.Context) {
	if !pricingAdministrator(c) {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	}
	pricing := model.CurrentPricingGroups()
	members, err := model.ExistingPricingGroupMembers(model.DB, pricing)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	writePricingGroups(c, pricing, members)
}

func writePricingGroups(c *gin.Context, pricing *model.UserPricingGroups, members map[int]string) {
	groups := maps.Clone(pricing.Groups)
	groups["default"] = pricing.Groups["default"]
	var assigned []string
	if err := model.DB.Model(&model.User{}).Where("subsite_id = ?", 0).Distinct("group").Pluck("group", &assigned).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	for _, name := range assigned {
		if name != "" && name != "auto" {
			groups[name] = pricing.Groups[name]
		}
	}
	access := maps.Clone(pricing.Access)
	for name, rates := range groups {
		if rates == nil {
			groups[name] = map[string]float64{}
		}
	}
	for name := range groups {
		if _, configured := access[name]; configured {
			continue
		}
		routes := make([]string, 0)
		for route := range service.GetUserUsableGroups(name) {
			if service.IsUserSelectableGroup(name, route) {
				routes = append(routes, route)
			}
		}
		slices.Sort(routes)
		access[name] = model.UserGroupAccess{Routes: routes}
	}
	channels := make([]personalRateOption, 0)
	for _, row := range currentGroupCatalog().Groups {
		if row.Ratio != nil && row.Value != "" {
			models, err := model.GetGroupEnabledModels(row.Value)
			if err != nil {
				common.ApiErrorT(c, "Failed to load models")
				return
			}
			channels = append(channels, personalRateOption{Group: row.Value, Label: row.Label, Base: *row.Ratio, Ratio: *row.Ratio,
				Models: models})
		}
	}
	counts := map[string]int{}
	for _, group := range members {
		counts[group]++
	}
	common.ApiSuccess(c, gin.H{"revision": priceRevision(pricing.Groups, pricing.Access), "groups": groups, "access": access, "channels": channels, "counts": counts})
}

func UpdateUserPricingGroup(c *gin.Context) {
	if !pricingAdministrator(c) {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	}
	var edit struct {
		Revision string                 `json:"revision"`
		Name     string                 `json:"name"`
		Action   string                 `json:"action"`
		Rates    []personalRate         `json:"rates"`
		Access   *model.UserGroupAccess `json:"access"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := common.DecodeJson(c.Request.Body, &edit); err != nil || edit.Name == "" || strings.TrimSpace(edit.Name) != edit.Name ||
		utf8.RuneCountInString(edit.Name) > 64 || strings.ContainsFunc(edit.Name, unicode.IsControl) || strings.EqualFold(edit.Name, "auto") ||
		strings.HasPrefix(edit.Name, "@") || slices.Contains([]string{"__proto__", "constructor", "prototype"}, edit.Name) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	audit := map[string]any{"pricing_group": edit.Name, "action": edit.Action}
	var saved *model.UserPricingGroups
	var members map[int]string
	var migrated []int
	err := model.UpdateUserPricing(func(tx *gorm.DB, pricing *model.UserPricingGroups, _ map[string]map[string]float64) error {
		old, exists := pricing.Groups[edit.Name]
		if edit.Revision != priceRevision(pricing.Groups, pricing.Access) {
			return errPersonalRateConflict
		}
		var err error
		members, err = model.ExistingPricingGroupMembers(tx, pricing)
		if err != nil {
			return err
		}
		saved = pricing
		audit["rates_before"] = old
		switch edit.Action {
		case "delete":
			if !exists || edit.Name == "default" {
				return errPersonalRateConflict
			}
			for _, member := range members {
				if member == edit.Name {
					return common.NewMessage("Move all users out of this group before deleting it.")
				}
			}
			var references int64
			if err := tx.Model(&model.SubscriptionPlan{}).Where("upgrade_group = ? OR downgrade_group = ?", edit.Name, edit.Name).Count(&references).Error; err != nil {
				return err
			}
			if references > 0 {
				return common.NewMessage("This user group is used by a subscription plan.")
			}
			if err := tx.Model(&model.UserSubscription{}).Where("status = ? AND (upgrade_group = ? OR downgrade_group = ? OR prev_user_group = ?)", "active", edit.Name, edit.Name, edit.Name).Count(&references).Error; err != nil {
				return err
			}
			if references > 0 {
				return common.NewMessage("This user group is used by a subscription plan.")
			}
			for id, member := range pricing.Members {
				if member == edit.Name {
					delete(pricing.Members, id)
				}
			}
			delete(pricing.Groups, edit.Name)
			delete(pricing.Access, edit.Name)
			return nil
		case "create", "update":
			if (edit.Action == "create" && exists) || edit.Rates == nil {
				return errPersonalRateConflict
			}
		default:
			return errPersonalRateInvalid
		}
		policy := edit.Access
		if policy == nil {
			inherited := model.UserGroupAccess{Routes: make([]string, 0)}
			for route := range service.GetUserUsableGroups("default") {
				if service.IsUserSelectableGroup("default", route) {
					inherited.Routes = append(inherited.Routes, route)
				}
			}
			if previous, ok := pricing.Access[edit.Name]; ok {
				inherited = previous
			}
			policy = &inherited
		}
		if policy.Routes == nil || len(policy.Routes) > 512 || len(policy.Models) > 4096 {
			return errPersonalRateInvalid
		}
		seenRoutes := make(map[string]bool, len(policy.Routes))
		availableModels := make(map[string]bool)
		for _, route := range policy.Routes {
			previous := pricing.Access[edit.Name]
			if route == "" || route == "auto" || seenRoutes[route] || (!ratio_setting.ContainsGroupRatio(route) && !slices.Contains(previous.Routes, route)) {
				return errPersonalRateInvalid
			}
			seenRoutes[route] = true
			models, err := model.GetGroupEnabledModels(route)
			if err != nil {
				return err
			}
			for _, name := range models {
				availableModels[name] = true
			}
		}
		seenModels := make(map[string]bool, len(policy.Models))
		for _, name := range policy.Models {
			if name == "" || seenModels[name] || (!availableModels[name] && !slices.Contains(pricing.Access[edit.Name].Models, name)) {
				return errPersonalRateInvalid
			}
			seenModels[name] = true
		}
		slices.Sort(policy.Routes)
		slices.Sort(policy.Models)
		next := make(map[string]float64, len(edit.Rates))
		for _, row := range edit.Rates {
			if _, duplicate := next[row.Group]; duplicate || row.Group == "" || row.Group == "auto" || row.Ratio <= 0 || math.IsNaN(row.Ratio) || math.IsInf(row.Ratio, 0) {
				return errPersonalRateInvalid
			}
			if old[row.Group] != row.Ratio && (!ratio_setting.ContainsGroupRatio(row.Group) || row.Ratio >= ratio_setting.GetGroupRatio(row.Group)) {
				return errPersonalRateInvalid
			}
			next[row.Group] = row.Ratio
		}
		pricing.Groups[edit.Name] = next
		pricing.Access[edit.Name] = *policy
		for id, legacy := range pricing.Members {
			if legacy != edit.Name {
				continue
			}
			user, err := model.LockPersonalRateUser(tx, id)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				delete(pricing.Members, id)
				delete(members, id)
				continue
			}
			if err != nil {
				return err
			}
			if user.SubsiteID != 0 || user.Role != common.RoleCommonUser {
				return errPersonalRateInvalid
			}
			if _, err := model.IncrementUserAuthVersionWithTx(tx, id); err != nil {
				return err
			}
			if err := tx.Model(&model.User{}).Where("id = ?", id).Update("group", edit.Name).Error; err != nil {
				return err
			}
			delete(pricing.Members, id)
			members[id] = edit.Name
			migrated = append(migrated, id)
		}
		audit["rates_after"] = next
		audit["access_after"] = policy
		return nil
	})
	if errors.Is(err, errPersonalRateConflict) {
		common.ApiErrorStatus(c, http.StatusConflict, common.NewMessage("User groups changed. Refresh and try again."))
		return
	}
	if errors.Is(err, errPersonalRateInvalid) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Select each group once and enter a positive multiplier below its regular rate."))
		return
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}
	for _, id := range migrated {
		if _, err := model.RevokeAllUserSessions(id, "admin_user_update"); err != nil {
			common.ApiError(c, err)
			return
		}
		if err := model.PublishUserAuthCache(id); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	recordManageAuditFor(c, 0, "user.pricing_group", audit)
	writePricingGroups(c, saved, members)
}
