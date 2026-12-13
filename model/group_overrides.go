package model

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const groupOverridesKey = "GroupGroupRatio"
const groupOverridesAlias = "group_ratio_setting.group_group_ratio"
const pricingGroupsKey = "UserPricingGroups"

var groupOverridesMu sync.Mutex

// User.Group selects one policy; token.Group continues to select a relay route.
// Members is read only for compatibility with the earlier pricing-only draft.
type UserPricingGroups struct {
	Groups  map[string]map[string]float64 `json:"groups"`
	Members map[int]string                `json:"members"`
	Access  map[string]UserGroupAccess    `json:"access"`
}

type UserGroupAccess struct {
	Routes []string `json:"routes"`
	// A nil list inherits the models of the permitted routes; an empty list
	// explicitly grants no models.
	Models []string `json:"models"`
}

var pricingGroups atomic.Pointer[UserPricingGroups]
var pricingPublication sync.RWMutex

// Publication is short; hot-path reads never hold a lock during database I/O.
func publishUserPricing(groups *UserPricingGroups, overrides *Option) error {
	pricingPublication.Lock()
	defer pricingPublication.Unlock()
	if overrides != nil {
		if err := updateOptionMap(groupOverridesKey, overrides.Value); err != nil {
			return err
		}
	}
	pricingGroups.Store(groups)
	return nil
}

func AccountPricing(userID int) (*UserPricingGroups, map[string]float64) {
	pricingPublication.RLock()
	defer pricingPublication.RUnlock()
	return CurrentPricingGroups(), ratio_setting.AccountRates(userID)
}

func AccountDiscount(userID int, userGroup, route string, regular float64) float64 {
	pricingPublication.RLock()
	defer pricingPublication.RUnlock()
	groups := CurrentPricingGroups()
	group := userGroup
	if _, managed := groups.Access[group]; !managed {
		group = groups.Members[userID]
	}
	if rate := groups.Groups[group][route]; rate > 0 && rate < regular {
		regular = rate
	}
	if rate, ok := ratio_setting.GetAccountDiscount(userID, route, regular); ok {
		return rate
	}
	return regular
}

// Published snapshots are immutable. Billing does not query the database.
func CurrentPricingGroups() *UserPricingGroups {
	if snapshot := pricingGroups.Load(); snapshot != nil {
		return snapshot
	}
	return &UserPricingGroups{Groups: map[string]map[string]float64{}, Members: map[int]string{}, Access: map[string]UserGroupAccess{}}
}

// LegacyUserUsableGroups keeps the original permission rules for accounts
// without a managed policy and for lossless migration of pricing-only groups.
func LegacyUserUsableGroups(userGroup string) map[string]string {
	groups := setting.GetUserUsableGroupsCopy()
	if userGroup == "" {
		return groups
	}
	if special, ok := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.Get(userGroup); ok {
		for key, description := range special {
			if route, remove := strings.CutPrefix(key, "-:"); remove {
				delete(groups, route)
			} else {
				route := strings.TrimPrefix(key, "+:")
				groups[route] = description
			}
		}
	}
	if _, present := groups[userGroup]; !present {
		groups[userGroup] = "User group"
	}
	return groups
}

func UserGroupNames(tenantID int) ([]string, error) {
	names := map[string]bool{"default": true}
	if tenantID == 0 {
		for name := range CurrentPricingGroups().Groups {
			names[name] = true
		}
	}
	var assigned []string
	if err := DB.Model(&User{}).Where("subsite_id = ?", tenantID).Distinct("group").Pluck("group", &assigned).Error; err != nil {
		return nil, err
	}
	for _, name := range assigned {
		if name != "" && name != "auto" {
			names[name] = true
		}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	slices.Sort(result)
	return result, nil
}

// Upgrade pricing-only memberships once, preserving both permissions and
// prices. Mixed legacy permission groups require an explicit policy save;
// guessing a union here could silently grant additional access.
func migrateLegacyUserGroups(groups *UserPricingGroups, storedOverrides *Option) (*UserPricingGroups, error) {
	if groups == nil || len(groups.Members) == 0 {
		return groups, nil
	}
	var changed []int
	var overrides map[string]map[string]float64
	if storedOverrides != nil {
		if err := common.UnmarshalJsonStr(storedOverrides.Value, &overrides); err != nil {
			return nil, err
		}
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		row, err := lockPricingOption(tx, pricingGroupsKey, `{}`)
		if err != nil {
			return err
		}
		groups, err = loadPricingGroups(row.Value)
		if err != nil {
			return err
		}
		members, err := ExistingPricingGroupMembers(tx, groups)
		if err != nil {
			return err
		}
		for name := range groups.Groups {
			ids := make([]int, 0)
			for id, legacy := range groups.Members {
				if legacy == name && members[id] == name {
					ids = append(ids, id)
				}
			}
			if len(ids) == 0 {
				continue
			}
			var users []User
			for start := 0; start < len(ids); start += 500 {
				var batch []User
				if err := lockForUpdate(tx).Select("id", "group").Where("id IN ? AND subsite_id = ?", ids[start:min(start+500, len(ids))], 0).Find(&batch).Error; err != nil {
					return err
				}
				users = append(users, batch...)
			}
			if len(users) == 0 {
				continue
			}
			base := users[0].Group
			if _, configured := groups.Access[name]; configured || slices.ContainsFunc(users, func(user User) bool { return user.Group != base }) {
				continue
			}
			policy := UserGroupAccess{Routes: make([]string, 0)}
			for route := range LegacyUserUsableGroups(base) {
				if route == "auto" || !ratio_setting.ContainsGroupRatio(route) {
					continue
				}
				policy.Routes = append(policy.Routes, route)
				if special := overrides[base][route]; special > 0 {
					if old, discounted := groups.Groups[name][route]; !discounted || special < old {
						groups.Groups[name][route] = special
					}
				}
			}
			slices.Sort(policy.Routes)
			groups.Access[name] = policy
			for _, user := range users {
				if err := tx.Model(&User{}).Where("id = ?", user.Id).Update("group", name).Error; err != nil {
					return err
				}
				delete(groups.Members, user.Id)
				changed = append(changed, user.Id)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		encoded, err := common.Marshal(groups)
		if err != nil {
			return err
		}
		return tx.Model(&row).Update("value", string(encoded)).Error
	})
	if err != nil {
		return nil, err
	}
	for _, id := range changed {
		if err := PublishUserAuthCache(id); err != nil {
			return nil, err
		}
	}
	return groups, nil
}

// ExistingPricingGroupMembers is used by administration, not billing. Deleted
// users must not prevent a group from being removed after its last member left.
func ExistingPricingGroupMembers(tx *gorm.DB, snapshot *UserPricingGroups) (map[int]string, error) {
	var users []User
	if err := tx.Select("id", "group").Where("subsite_id = ?", 0).Find(&users).Error; err != nil {
		return nil, err
	}
	members := make(map[int]string)
	for _, user := range users {
		if _, managed := snapshot.Groups[user.Group]; managed {
			members[user.Id] = user.Group
		} else if legacy := snapshot.Members[user.Id]; legacy != "" {
			members[user.Id] = legacy
		}
	}
	return members, nil
}

func loadPricingGroups(raw string) (*UserPricingGroups, error) {
	groups := &UserPricingGroups{Groups: map[string]map[string]float64{}, Members: map[int]string{}, Access: map[string]UserGroupAccess{}}
	if err := common.UnmarshalJsonStr(raw, groups); err != nil || groups.Groups == nil || groups.Members == nil {
		return nil, common.NewMessage("Invalid parameters")
	}
	if groups.Access == nil {
		groups.Access = make(map[string]UserGroupAccess)
	}
	return groups, nil
}

func IsGroupOverridesOption(key string) bool {
	return key == groupOverridesKey || key == groupOverridesAlias
}

func LockPersonalRateUser(tx *gorm.DB, id int) (*User, error) {
	var user User
	err := lockForUpdate(tx).Select("id", "role", "group", "subsite_id").First(&user, id).Error
	return &user, err
}

func lockPricingOption(tx *gorm.DB, key, initial string) (Option, error) {
	row := Option{Key: key, Value: initial}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return row, err
	}
	err := lockForUpdate(tx).Where(&Option{Key: key}).First(&row).Error
	return row, err
}

func lockedGroupOverrides(tx *gorm.DB) (map[string]map[string]float64, error) {
	row, err := lockPricingOption(tx, groupOverridesKey, ratio_setting.GroupGroupRatio2JSONString())
	if err != nil {
		return nil, err
	}
	var overrides map[string]map[string]float64
	if err := common.UnmarshalJsonStr(row.Value, &overrides); err != nil {
		return nil, err
	}
	if overrides == nil {
		overrides = make(map[string]map[string]float64)
	}
	return overrides, nil
}

// All editors lock the same persisted rows before merging changes. Local
// serialization also covers SQLite and publication after the commit.
func UpdateUserPricing(edit func(*gorm.DB, *UserPricingGroups, map[string]map[string]float64) error) error {
	groupOverridesMu.Lock()
	defer groupOverridesMu.Unlock()
	var snapshot *UserPricingGroups
	var encoded []byte
	err := DB.Transaction(func(tx *gorm.DB) error {
		overrides, err := lockedGroupOverrides(tx)
		if err != nil {
			return err
		}
		row, err := lockPricingOption(tx, pricingGroupsKey, `{}`)
		if err != nil {
			return err
		}
		snapshot, err = loadPricingGroups(row.Value)
		if err != nil {
			return err
		}
		if err := edit(tx, snapshot, overrides); err != nil {
			return err
		}
		encoded, err = common.Marshal(overrides)
		if err != nil {
			return err
		}
		if err := tx.Model(&Option{Key: groupOverridesKey}).Update("value", string(encoded)).Error; err != nil {
			return err
		}
		raw, err := common.Marshal(snapshot)
		if err != nil {
			return err
		}
		return tx.Model(&row).Update("value", string(raw)).Error
	})
	if err != nil {
		return err
	}
	if err := publishUserPricing(snapshot, &Option{Key: groupOverridesKey, Value: string(encoded)}); err != nil {
		return err
	}
	BumpSyncTopic(SyncTopicOptions)
	return nil
}

func mergeOrdinaryGroupOverrides(tx *gorm.DB, value string) (string, error) {
	var incoming map[string]map[string]float64
	if err := common.UnmarshalJsonStr(value, &incoming); err != nil || incoming == nil {
		return "", common.NewMessage("Invalid parameters")
	}
	for key := range incoming {
		if strings.HasPrefix(key, ratio_setting.AccountPricePrefix) {
			return "", common.NewMessage("Edit personal multipliers in User Management.")
		}
	}
	stored, err := lockedGroupOverrides(tx)
	if err != nil {
		return "", err
	}
	maps.DeleteFunc(stored, func(key string, _ map[string]float64) bool {
		return !strings.HasPrefix(key, ratio_setting.AccountPricePrefix)
	})
	maps.Copy(stored, incoming)
	result, err := common.Marshal(stored)
	return string(result), err
}
