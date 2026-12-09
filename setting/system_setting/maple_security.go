/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package system_setting

import (
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// Rule modes of the request firewall. Any other stored value falls back to
// the family's default, so a typo can never disable a blocking family.
const (
	MapleWafModeOff     = "off"
	MapleWafModeMonitor = "monitor"
	MapleWafModeBlock   = "block"
)

// Ban scopes: "non_relay" keeps model-API routes reachable for an address that
// is banned from the console, the web pages and unknown paths (shared NAT
// addresses keep their API access); "all" bans every route.
const (
	MapleWafBanScopeNonRelay = "non_relay"
	MapleWafBanScopeAll      = "all"
)

// Content-Security-Policy modes of the HTML shell.
const (
	MapleCSPModeOff        = "off"
	MapleCSPModeReportOnly = "report_only"
	MapleCSPModeEnforce    = "enforce"
)

// MapleWafSetting is the request firewall configuration (option keys
// maple_waf.*). Each *_mode field is "off", "monitor" or "block".
type MapleWafSetting struct {
	Enabled          bool     `json:"enabled"`
	MethodMode       string   `json:"method_mode"`
	MalformedMode    string   `json:"malformed_mode"`
	TraversalMode    string   `json:"traversal_mode"`
	ProbeMode        string   `json:"probe_mode"`
	ExploitMode      string   `json:"exploit_mode"`
	ScannerMode      string   `json:"scanner_mode"`
	InjectionMode    string   `json:"injection_mode"`
	BanEnabled       bool     `json:"ban_enabled"`
	BanThreshold     int      `json:"ban_threshold"`
	BanWindowSeconds int      `json:"ban_window_seconds"`
	BanSeconds       int      `json:"ban_seconds"`
	BanScope         string   `json:"ban_scope"`
	IPAllowlist      []string `json:"ip_allowlist"`
	MaxPathBytes     int      `json:"max_path_bytes"`
	MaxQueryBytes    int      `json:"max_query_bytes"`
	MaxHeaderCount   int      `json:"max_header_count"`
	APIBodyLimitMB   int      `json:"api_body_limit_mb"`
}

// MapleHeadersSetting is the security response header configuration (option
// keys maple_headers.*).
type MapleHeadersSetting struct {
	Enabled               bool     `json:"enabled"`
	CSPMode               string   `json:"csp_mode"`
	CSPExtraOrigins       []string `json:"csp_extra_origins"`
	CSPReportURI          string   `json:"csp_report_uri"`
	FrameOptions          string   `json:"frame_options"`
	HSTSMaxAge            int      `json:"hsts_max_age"`
	HSTSIncludeSubdomains bool     `json:"hsts_include_subdomains"`
}

// DefaultMapleWafSetting blocks only the families that cannot match legitimate
// traffic of this gateway and monitors the heuristic injection family.
var DefaultMapleWafSetting = MapleWafSetting{
	Enabled:          true,
	MethodMode:       MapleWafModeBlock,
	MalformedMode:    MapleWafModeBlock,
	TraversalMode:    MapleWafModeBlock,
	ProbeMode:        MapleWafModeBlock,
	ExploitMode:      MapleWafModeBlock,
	ScannerMode:      MapleWafModeBlock,
	InjectionMode:    MapleWafModeMonitor,
	BanEnabled:       true,
	BanThreshold:     10,
	BanWindowSeconds: 600,
	BanSeconds:       1800,
	BanScope:         MapleWafBanScopeNonRelay,
	IPAllowlist:      []string{},
	MaxPathBytes:     4096,
	MaxQueryBytes:    16384,
	MaxHeaderCount:   100,
	APIBodyLimitMB:   32,
}

// DefaultMapleHeadersSetting reports the full HTML policy while enforcing its
// object/base/framing baseline, without restricting script/connection origins.
var DefaultMapleHeadersSetting = MapleHeadersSetting{
	Enabled:               true,
	CSPMode:               MapleCSPModeReportOnly,
	CSPExtraOrigins:       []string{},
	CSPReportURI:          "",
	FrameOptions:          "SAMEORIGIN",
	HSTSMaxAge:            0,
	HSTSIncludeSubdomains: false,
}

var mapleWafSetting = cloneMapleWafSetting(DefaultMapleWafSetting)
var mapleHeadersSetting = cloneMapleHeadersSetting(DefaultMapleHeadersSetting)

func init() {
	config.GlobalConfig.Register("maple_waf", &mapleWafSetting)
	config.GlobalConfig.Register("maple_headers", &mapleHeadersSetting)
}

// MapleSecuritySettings returns copies of the stored firewall and header
// settings. The option system writes these structs while holding
// common.OptionMapRWMutex, so the copy is taken under its read lock.
func MapleSecuritySettings() (MapleWafSetting, MapleHeadersSetting) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return cloneMapleWafSetting(mapleWafSetting), cloneMapleHeadersSetting(mapleHeadersSetting)
}

func cloneMapleWafSetting(setting MapleWafSetting) MapleWafSetting {
	setting.IPAllowlist = slices.Clone(setting.IPAllowlist)
	return setting
}

func cloneMapleHeadersSetting(setting MapleHeadersSetting) MapleHeadersSetting {
	setting.CSPExtraOrigins = slices.Clone(setting.CSPExtraOrigins)
	return setting
}
