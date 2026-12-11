package system_setting

import (
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/types"
	"maps"
	"math"
	"slices"
	"time"
)

type GroupDisplay struct {
	Platform string `json:"platform"`
	Label    string `json:"label"`
	// Nil inherits the usable-group description; an explicit empty value clears it.
	Description          *string                    `json:"description,omitempty"`
	Order                int                        `json:"order"`
	Hidden               bool                       `json:"hidden"`
	FreeFastEnabled      bool                       `json:"free_fast_enabled"`
	FreeFastStartTime    string                     `json:"free_fast_start_time"`
	FreeFastEndTime      string                     `json:"free_fast_end_time"`
	FreeFastChannelIDs   []int                      `json:"free_fast_channel_ids,omitempty"`
	CyberPolicy          *types.CyberPolicySettings `json:"cyber_policy,omitempty"`
	ImageRateIndependent bool                       `json:"image_rate_independent"`
	ImageRateMultiplier  *float64                   `json:"image_rate_multiplier,omitempty"`
	VideoRateIndependent bool                       `json:"video_rate_independent"`
	VideoRateMultiplier  *float64                   `json:"video_rate_multiplier,omitempty"`
}

func ValidateGroupDisplayRates(display GroupDisplay) error {
	for _, rate := range []*float64{display.ImageRateMultiplier, display.VideoRateMultiplier} {
		if rate != nil && (math.IsNaN(*rate) || math.IsInf(*rate, 0) || *rate < 0) {
			return fmt.Errorf("media rates must be finite, non-negative numbers")
		}
	}
	return nil
}

func ValidateGroupCatalogEntries(value string) error {
	var entries map[string]GroupDisplay
	if err := common.UnmarshalJsonStr(value, &entries); err != nil || entries == nil {
		return fmt.Errorf("group display settings must be a JSON object")
	}
	for _, display := range entries {
		if err := ValidateGroupDisplayRates(display); err != nil {
			return err
		}
		if err := ValidateGroupDisplayFast(display); err != nil {
			return err
		}
		if err := ValidateGroupCyberPolicy(display); err != nil {
			return err
		}
	}
	return nil
}

// ResolveGroupMediaRate replaces the ordinary group/user rate only for an
// explicitly classified media price. A missing independent rate means 1;
// an explicitly configured zero remains free. Per-request prices retain base.
func ResolveGroupMediaRate(group, mediaType string, perCall bool, base float64) float64 {
	if perCall {
		return base
	}
	display := GetGroupDisplay(group)
	var independent bool
	var rate *float64
	switch mediaType {
	case "image":
		independent, rate = display.ImageRateIndependent, display.ImageRateMultiplier
	case "video":
		independent, rate = display.VideoRateIndependent, display.VideoRateMultiplier
	default:
		return base
	}
	if !independent {
		return base
	}
	if rate == nil {
		return 1
	}
	return *rate
}

// GroupCatalogSetting separates the public provider category from the routing
// group, whose independent prices and retry order remain unchanged.
type GroupCatalogSetting struct {
	Platforms  map[string]string       `json:"platforms"`
	Entries    map[string]GroupDisplay `json:"entries"`
	AutoHidden map[string]bool         `json:"auto_hidden"`
}

var groupCatalogSetting = GroupCatalogSetting{Platforms: map[string]string{}, Entries: map[string]GroupDisplay{}}

func init() {
	config.GlobalConfig.Register("group_catalog", &groupCatalogSetting)
}

func GetGroupPlatform(group string) string {
	return GetGroupDisplay(group).Platform
}

func GetAutomaticallyHiddenGroups() map[string]bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return maps.Clone(groupCatalogSetting.AutoHidden)
}

func IsGroupAutomaticallyHidden(key string) bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return groupCatalogSetting.AutoHidden[key]
}

func GetGroupDisplay(group string) GroupDisplay {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	entry, ok := groupCatalogSetting.Entries[group]
	if !ok {
		entry.Platform = groupCatalogSetting.Platforms[group]
	}
	if entry.Label == "" {
		entry.Label = group
	}
	if entry.FreeFastStartTime == "" {
		entry.FreeFastStartTime = "14:00"
	}
	if entry.FreeFastEndTime == "" {
		entry.FreeFastEndTime = "17:00"
	}
	entry.FreeFastChannelIDs = slices.Clone(entry.FreeFastChannelIDs)
	if entry.CyberPolicy != nil {
		policy := *entry.CyberPolicy
		entry.CyberPolicy = &policy
	}
	return entry
}

func ValidateGroupCyberPolicy(display GroupDisplay) error {
	policy := display.CyberPolicy
	if policy == nil {
		return nil
	}
	if policy.BanThreshold < 1 || policy.BanThreshold > 10000 || policy.WindowMinutes < 1 || policy.WindowMinutes > 43200 || policy.NotifyEvery < 0 || policy.NotifyEvery > 10000 {
		return fmt.Errorf("invalid Cyber monitoring settings")
	}
	return nil
}

func ValidateGroupDisplayFast(display GroupDisplay) error {
	start, end := display.FreeFastStartTime, display.FreeFastEndTime
	if start == "" {
		start = "14:00"
	}
	if end == "" {
		end = "17:00"
	}
	for _, value := range []string{start, end} {
		parsed, err := time.Parse("15:04", value)
		if err != nil || parsed.Format("15:04") != value {
			return fmt.Errorf("free Fast times must use HH:mm")
		}
	}
	if start == end {
		return fmt.Errorf("free Fast start and end must differ")
	}
	seen := make(map[int]bool, len(display.FreeFastChannelIDs))
	for _, id := range display.FreeFastChannelIDs {
		if id <= 0 || seen[id] {
			return fmt.Errorf("free Fast channel IDs must be distinct positive integers")
		}
		seen[id] = true
	}
	return nil
}

var freeFastLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

// GroupFreeFastActive is display metadata only; it never changes a forwarded
// request or a price. An empty channel list includes all routes in this group.
func GroupFreeFastActive(group string, channelID int, at time.Time) bool {
	display := GetGroupDisplay(group)
	if !display.FreeFastEnabled || (len(display.FreeFastChannelIDs) > 0 && !slices.Contains(display.FreeFastChannelIDs, channelID)) {
		return false
	}
	clock := at.In(freeFastLocation).Format("15:04")
	if display.FreeFastStartTime < display.FreeFastEndTime {
		return clock >= display.FreeFastStartTime && clock < display.FreeFastEndTime
	}
	return clock >= display.FreeFastStartTime || clock < display.FreeFastEndTime
}
