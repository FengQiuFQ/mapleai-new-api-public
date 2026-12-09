package common

import "github.com/MoeForge/moego/ojson"

// ObserveResponseServiceTier accepts declarations from response bytes only.
// Missing evidence leaves the current observation intact; unknown values are
// never copied to public metadata or treated as priority.
func (info *RelayInfo) ObserveResponseServiceTier(body []byte, path string) {
	if info == nil {
		return
	}
	value := ojson.GetBytes(body, path)
	if !value.Exists() {
		return
	}
	info.ResponseServiceTier = ""
	if value.Type != ojson.String {
		return
	}
	switch value.Str {
	case "priority", "default", "flex", "scale":
		info.ResponseServiceTier = value.Str
	}
}
