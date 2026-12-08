package system_setting

import (
	"fmt"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"math"
)

type GroupDisplay struct {
	Platform string `json:"platform"`
	Label    string `json:"label"`
	// Nil inherits the usable-group description; an explicit empty value clears it.
	Description          *string  `json:"description,omitempty"`
	Order                int      `json:"order"`
	Hidden               bool     `json:"hidden"`
	ImageRateIndependent bool     `json:"image_rate_independent"`
	ImageRateMultiplier  *float64 `json:"image_rate_multiplier,omitempty"`
	VideoRateIndependent bool     `json:"video_rate_independent"`
	VideoRateMultiplier  *float64 `json:"video_rate_multiplier,omitempty"`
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
	Platforms map[string]string       `json:"platforms"`
	Entries   map[string]GroupDisplay `json:"entries"`
}

var groupCatalogSetting = GroupCatalogSetting{Platforms: map[string]string{}, Entries: map[string]GroupDisplay{}}

func init() {
	config.GlobalConfig.Register("group_catalog", &groupCatalogSetting)
}

func GetGroupPlatform(group string) string {
	return GetGroupDisplay(group).Platform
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
	return entry
}
