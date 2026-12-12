package model

import (
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const groupOverridesKey = "GroupGroupRatio"
const groupOverridesAlias = "group_ratio_setting.group_group_ratio"
const pricingGroupsKey = "UserPricingGroups"

var groupOverridesMu sync.Mutex

// Membership is separate from User.Group: it never selects a relay, grants
// access to a channel, changes top-up rules or invalidates a session.
type UserPricingGroups struct {
	Groups  map[string]map[string]float64 `json:"groups"`
	Members map[int]string                `json:"members"`
}

var pricingGroups atomic.Pointer[UserPricingGroups]
var pricingPublication sync.RWMutex

// Only publication takes the write lock. Price lookups never wait for DB I/O.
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

func AccountDiscount(userID int, route string, regular float64) float64 {
	pricingPublication.RLock()
	defer pricingPublication.RUnlock()
	groups := CurrentPricingGroups()
	if rate := groups.Groups[groups.Members[userID]][route]; rate > 0 && rate < regular {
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
	return &UserPricingGroups{Groups: map[string]map[string]float64{}, Members: map[int]string{}}
}

// ExistingPricingGroupMembers is used by administration, not billing. Deleted
// users must not prevent a group from being removed after its last member left.
func ExistingPricingGroupMembers(tx *gorm.DB, snapshot *UserPricingGroups) (map[int]string, error) {
	ids := make([]int, 0, len(snapshot.Members))
	for id := range snapshot.Members {
		ids = append(ids, id)
	}
	members := make(map[int]string, len(ids))
	for start := 0; start < len(ids); start += 500 {
		var existing []int
		if err := tx.Model(&User{}).Where("id IN ? AND subsite_id = ?", ids[start:min(start+500, len(ids))], 0).Pluck("id", &existing).Error; err != nil {
			return nil, err
		}
		for _, id := range existing {
			members[id] = snapshot.Members[id]
		}
	}
	return members, nil
}

func loadPricingGroups(raw string) (*UserPricingGroups, error) {
	groups := &UserPricingGroups{Groups: map[string]map[string]float64{}, Members: map[int]string{}}
	if err := common.UnmarshalJsonStr(raw, groups); err != nil || groups.Groups == nil || groups.Members == nil {
		return nil, common.NewMessage("Invalid parameters")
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
