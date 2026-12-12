package controller

import (
	"crypto/sha256"
	"errors"
	"fmt"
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
	Group string  `json:"group"`
	Label string  `json:"label"`
	Base  float64 `json:"base"`
	Ratio float64 `json:"ratio"`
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
			user.PricingGroup = members[user.Id]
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
	return priceRevision(user.Id, user.Group, rates, pricing.Members[user.Id], pricing.Groups)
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
	return gin.H{"revision": personalRateRevision(user, rates, pricing), "groups": groups, "rates": rates,
		"membership": pricing.Members[user.Id], "price_groups": pricing.Groups}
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
		if edit.Membership != nil {
			name := *edit.Membership
			audit["pricing_group_before"], audit["pricing_group_after"] = pricing.Members[id], name
			if name == "" {
				delete(pricing.Members, id)
			} else if _, ok := pricing.Groups[name]; ok {
				pricing.Members[id] = name
			} else {
				return errPersonalRateConflict
			}
		}
		if saveProfile != nil {
			if profileGroup != user.Group && !ratio_setting.ContainsGroupRatio(profileGroup) {
				return errPersonalRateInvalid
			}
			user.Group = profileGroup
		}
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
				if rate := pricing.Groups[pricing.Members[id]][row.Group]; rate > 0 {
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
		if saveProfile != nil {
			return saveProfile(tx)
		}
		return nil
	})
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
	channels := make([]personalRateOption, 0)
	for _, row := range currentGroupCatalog().Groups {
		if row.Ratio != nil && row.Value != "" {
			channels = append(channels, personalRateOption{Group: row.Value, Label: row.Label, Base: *row.Ratio, Ratio: *row.Ratio})
		}
	}
	counts := map[string]int{}
	for _, group := range members {
		counts[group]++
	}
	common.ApiSuccess(c, gin.H{"revision": priceRevision(pricing.Groups), "groups": pricing.Groups, "channels": channels, "counts": counts})
}

func UpdateUserPricingGroup(c *gin.Context) {
	if !pricingAdministrator(c) {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Unauthorized, insufficient privileges"))
		return
	}
	var edit struct {
		Revision string         `json:"revision"`
		Name     string         `json:"name"`
		Action   string         `json:"action"`
		Rates    []personalRate `json:"rates"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	if err := common.DecodeJson(c.Request.Body, &edit); err != nil || edit.Name == "" || strings.TrimSpace(edit.Name) != edit.Name ||
		utf8.RuneCountInString(edit.Name) > 64 || strings.ContainsFunc(edit.Name, unicode.IsControl) || strings.EqualFold(edit.Name, "default") ||
		strings.HasPrefix(edit.Name, "@") || slices.Contains([]string{"__proto__", "constructor", "prototype"}, edit.Name) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	audit := map[string]any{"pricing_group": edit.Name, "action": edit.Action}
	var saved *model.UserPricingGroups
	var members map[int]string
	err := model.UpdateUserPricing(func(tx *gorm.DB, pricing *model.UserPricingGroups, _ map[string]map[string]float64) error {
		old, exists := pricing.Groups[edit.Name]
		if edit.Revision != priceRevision(pricing.Groups) {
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
			if !exists {
				return errPersonalRateConflict
			}
			for _, member := range members {
				if member == edit.Name {
					return common.NewMessage("Move all users out of this group before deleting it.")
				}
			}
			for id, member := range pricing.Members {
				if member == edit.Name {
					delete(pricing.Members, id)
				}
			}
			delete(pricing.Groups, edit.Name)
			return nil
		case "create", "update":
			if (edit.Action == "create") == exists || edit.Rates == nil {
				return errPersonalRateConflict
			}
		default:
			return errPersonalRateInvalid
		}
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
		audit["rates_after"] = next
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
	recordManageAuditFor(c, 0, "user.pricing_group", audit)
	writePricingGroups(c, saved, members)
}
