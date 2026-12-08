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
package middleware

import (
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

type mapleWafMode uint8

const (
	mapleModeOff mapleWafMode = iota
	mapleModeMonitor
	mapleModeBlock
)

// mapleWafPolicy is the compiled, immutable form of the maple_waf options.
type mapleWafPolicy struct {
	enabled        bool
	modes          [mapleFamilyCount]mapleWafMode
	banEnabled     bool
	banThreshold   int
	banWindow      int64
	banDuration    int64
	banAllRoutes   bool
	allowlist      []netip.Prefix
	maxPathBytes   int
	maxQueryBytes  int
	maxHeaderCount int
	apiBodyLimit   int64
}

const (
	mapleBlockedMessage      = "Request blocked by security policy"
	mapleBodyTooLargeMessage = "Request body is too large"
	// The plugin upload accepts up to 8 MiB of JavaScript plus an icon, as a
	// JSON string, so its routes keep a larger body limit.
	maplePluginUploadBodyLimit = 64 << 20
	mapleSecurityReloadPeriod  = 5 * time.Second
)

var (
	mapleWafPolicyPointer   atomic.Pointer[mapleWafPolicy]
	mapleBans               = newMapleBanTable()
	mapleWafPanicLogged     atomic.Bool
	mapleSecurityReloadOnce sync.Once
	mapleSecurityReloadLock sync.Mutex
	mapleLoadedWafSetting   *system_setting.MapleWafSetting
	mapleLoadedHeaders      *system_setting.MapleHeadersSetting
	// mapleNow is the clock of the ban table, in Unix seconds.
	mapleNow = func() int64 { return time.Now().Unix() }
)

func parseMapleWafMode(value string, fallback string) mapleWafMode {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case system_setting.MapleWafModeOff:
		return mapleModeOff
	case system_setting.MapleWafModeMonitor:
		return mapleModeMonitor
	case system_setting.MapleWafModeBlock:
		return mapleModeBlock
	}
	if fallback == "" {
		return mapleModeMonitor
	}
	return parseMapleWafMode(fallback, "")
}

// mapleBoundedInt returns value when it lies in [minimum, maximum], else
// fallback. A broken option can therefore never lock everyone out.
func mapleBoundedInt(value, minimum, maximum, fallback int) int {
	if value < minimum || value > maximum {
		return fallback
	}
	return value
}

// compileMapleWafPolicy turns stored options into a policy. Invalid values
// fall back to the defaults and are reported in problems.
func compileMapleWafPolicy(setting system_setting.MapleWafSetting) (*mapleWafPolicy, []string) {
	defaults := system_setting.DefaultMapleWafSetting
	policy := &mapleWafPolicy{enabled: setting.Enabled, banEnabled: setting.BanEnabled}
	var problems []string
	configured := [mapleFamilyCount][2]string{
		mapleFamilyMethod:    {setting.MethodMode, defaults.MethodMode},
		mapleFamilyMalformed: {setting.MalformedMode, defaults.MalformedMode},
		mapleFamilyTraversal: {setting.TraversalMode, defaults.TraversalMode},
		mapleFamilyProbe:     {setting.ProbeMode, defaults.ProbeMode},
		mapleFamilyExploit:   {setting.ExploitMode, defaults.ExploitMode},
		mapleFamilyScanner:   {setting.ScannerMode, defaults.ScannerMode},
		mapleFamilyInjection: {setting.InjectionMode, defaults.InjectionMode},
	}
	for family, values := range configured {
		policy.modes[family] = parseMapleWafMode(values[0], values[1])
	}
	policy.banThreshold = mapleBoundedInt(setting.BanThreshold, 1, 100000, defaults.BanThreshold)
	policy.banWindow = int64(mapleBoundedInt(setting.BanWindowSeconds, 1, 86400, defaults.BanWindowSeconds))
	policy.banDuration = int64(mapleBoundedInt(setting.BanSeconds, 1, 7*86400, defaults.BanSeconds))
	policy.banAllRoutes = strings.EqualFold(strings.TrimSpace(setting.BanScope), system_setting.MapleWafBanScopeAll)
	policy.maxPathBytes = mapleBoundedInt(setting.MaxPathBytes, 1024, 1<<20, defaults.MaxPathBytes)
	policy.maxQueryBytes = mapleBoundedInt(setting.MaxQueryBytes, 1024, 1<<20, defaults.MaxQueryBytes)
	policy.maxHeaderCount = mapleBoundedInt(setting.MaxHeaderCount, 32, 10000, defaults.MaxHeaderCount)
	policy.apiBodyLimit = int64(mapleBoundedInt(setting.APIBodyLimitMB, 0, 4096, defaults.APIBodyLimitMB)) << 20
	for _, entry := range setting.IPAllowlist {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil {
			policy.allowlist = append(policy.allowlist, prefix.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(entry); err == nil {
			addr = addr.Unmap()
			policy.allowlist = append(policy.allowlist, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		problems = append(problems, fmt.Sprintf("maple_waf.ip_allowlist entry %q is not an IP address or CIDR", entry))
	}
	return policy, problems
}

// mapleReloadSecurityPolicies recompiles the firewall and header policies
// when their options changed (or always when force is set).
func mapleReloadSecurityPolicies(force bool) {
	wafSetting, headersSetting := system_setting.MapleSecuritySettings()
	mapleSecurityReloadLock.Lock()
	defer mapleSecurityReloadLock.Unlock()
	if !force && mapleLoadedWafSetting != nil && reflect.DeepEqual(*mapleLoadedWafSetting, wafSetting) &&
		mapleLoadedHeaders != nil && reflect.DeepEqual(*mapleLoadedHeaders, headersSetting) {
		return
	}
	wafPolicy, problems := compileMapleWafPolicy(wafSetting)
	headersPolicy, headerProblems := compileMapleHeadersPolicy(headersSetting, mapleHeadersBasePointer.Load())
	for _, problem := range append(problems, headerProblems...) {
		common.SysError(common.LogText("invalid security option ignored: %s", problem))
	}
	mapleWafPolicyPointer.Store(wafPolicy)
	mapleHeadersPolicyPointer.Store(headersPolicy)
	mapleLoadedWafSetting, mapleLoadedHeaders = &wafSetting, &headersSetting
}

// mapleStartSecurityReloader compiles the policies once and then re-reads the
// options every few seconds, so changes saved on any node take effect without
// a restart and without a hook in the option system.
func mapleStartSecurityReloader() {
	mapleSecurityReloadOnce.Do(func() {
		mapleReloadSecurityPolicies(true)
		go func() {
			ticker := time.NewTicker(mapleSecurityReloadPeriod)
			defer ticker.Stop()
			for range ticker.C {
				mapleReloadSecurityPoliciesSafely()
			}
		}()
	})
}

func mapleReloadSecurityPoliciesSafely() {
	defer func() {
		if r := recover(); r != nil {
			common.SysError(common.LogText("security policy reload failed: %v", r))
		}
	}()
	mapleReloadSecurityPolicies(false)
}

// mapleWafDecision is what the firewall does with one request.
type mapleWafDecision struct {
	status     int
	code       string
	message    string
	retryAfter int64
	notFound   bool
}

// MapleFirewall is the request firewall. It inspects method, path, query and
// a few headers, never request bodies, temporarily bans addresses that keep
// sending blocked requests, and caps console request bodies. GET /api/status
// (the deploy health probe) always passes. A failure inside the firewall
// lets the request through.
func MapleFirewall() gin.HandlerFunc {
	mapleStartSecurityReloader()
	return mapleFirewallHandler
}

func mapleFirewallHandler(c *gin.Context) {
	policy := mapleWafPolicyPointer.Load()
	if policy == nil || !policy.enabled {
		return
	}
	class, decision := mapleInspect(c, policy)
	if decision != nil {
		mapleWriteDecision(c, class, decision)
	}
}

func mapleClassify(c *gin.Context) mapleRouteClass {
	fullPath := c.FullPath()
	if strings.HasPrefix(fullPath, "/api/") {
		return mapleClassConsole
	}
	if fullPath != "" {
		return mapleClassRelay
	}
	switch c.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return mapleClassUnmatchedAPI
	}
	header := c.Request.Header
	if header.Get("Authorization") != "" || header.Get("X-Api-Key") != "" || header.Get("X-Goog-Api-Key") != "" ||
		header.Get("Mj-Api-Secret") != "" || strings.Contains(c.Request.URL.RawQuery, "key=") {
		return mapleClassUnmatchedAPI
	}
	return mapleClassWeb
}

// mapleInspect returns a nil decision to let the request continue. A panic is
// logged once and lets the request continue.
func mapleInspect(c *gin.Context, policy *mapleWafPolicy) (class mapleRouteClass, decision *mapleWafDecision) {
	defer func() {
		if r := recover(); r != nil {
			decision = nil
			if mapleWafPanicLogged.CompareAndSwap(false, true) {
				common.SysError(common.LogText("request firewall panic, requests are let through: %v", r))
			}
		}
	}()
	if c.Request.URL.Path == "/api/status" && (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) {
		return mapleClassConsole, nil
	}
	class = mapleClassify(c)
	request := &mapleWafRequest{
		class:    class,
		fullPath: c.FullPath(),
		method:   c.Request.Method,
		path:     c.Request.URL.Path,
		rawPath:  c.Request.RequestURI,
		rawQuery: c.Request.URL.RawQuery,
		header:   c.Request.Header,
	}
	if before, _, found := strings.Cut(request.rawPath, "?"); found {
		request.rawPath = before
	}

	// The client address is parsed only when needed: for the allowlist, while
	// a ban is active, or to count a strike.
	var addr netip.Addr
	addrParsed := false
	if len(policy.allowlist) > 0 {
		addr, addrParsed = mapleClientAddr(c), true
		for _, prefix := range policy.allowlist {
			if addr.IsValid() && prefix.Contains(addr) {
				return class, mapleCapConsoleBody(c, policy, class)
			}
		}
	}
	banApplies := policy.banAllRoutes || (class != mapleClassRelay && class != mapleClassUnmatchedAPI)
	if policy.banEnabled && banApplies && mapleBans.anyActive(mapleNow()) {
		if !addrParsed {
			addr, addrParsed = mapleClientAddr(c), true
		}
		if banKey := mapleBanKey(addr); banKey != "" {
			if remaining := mapleBans.bannedFor(banKey, mapleNow()); remaining > 0 {
				return class, &mapleWafDecision{status: http.StatusForbidden, code: "ip_temporarily_blocked", message: mapleBlockedMessage, retryAfter: remaining}
			}
		}
	}

	hit, blocked := policy.evaluate(request)
	if hit.rule != "" {
		action := "monitor"
		if blocked {
			action = "block"
		}
		logger.LogWarn(c.Request.Context(), common.LogText("request firewall %s rule=%s family=%s ip=%s method=%s path=%q ua=%q",
			action, hit.rule, mapleWafFamilyNames[hit.family], c.ClientIP(), mapleTruncate(request.method, 16),
			mapleTruncate(request.path, 256), mapleTruncate(request.header.Get("User-Agent"), 160)))
	}
	if !blocked {
		return class, mapleCapConsoleBody(c, policy, class)
	}
	if policy.banEnabled {
		if !addrParsed {
			addr = mapleClientAddr(c)
		}
		if banKey := mapleBanKey(addr); banKey != "" && mapleBans.strike(banKey, mapleNow(), policy) {
			common.SysLog(common.LogText("request firewall banned %s for %d seconds after %d blocked requests", banKey, policy.banDuration, policy.banThreshold))
		}
	}
	switch hit.family {
	case mapleFamilyProbe:
		return class, &mapleWafDecision{status: http.StatusNotFound, notFound: true}
	case mapleFamilyMethod:
		return class, &mapleWafDecision{status: http.StatusMethodNotAllowed, code: "request_blocked", message: mapleBlockedMessage}
	}
	return class, &mapleWafDecision{status: http.StatusForbidden, code: "request_blocked", message: mapleBlockedMessage}
}

func mapleClientAddr(c *gin.Context) netip.Addr {
	addr, _ := netip.ParseAddr(c.ClientIP())
	return addr.Unmap()
}

// mapleCapConsoleBody bounds the request body of registered /api routes,
// which have no other size limit. Relay routes keep MAX_REQUEST_BODY_MB.
func mapleCapConsoleBody(c *gin.Context, policy *mapleWafPolicy, class mapleRouteClass) *mapleWafDecision {
	if class != mapleClassConsole || policy.apiBodyLimit <= 0 || c.Request.Body == nil || c.Request.Body == http.NoBody {
		return nil
	}
	limit := policy.apiBodyLimit
	if strings.HasPrefix(c.FullPath(), "/api/plugin/task") {
		limit = max(limit, maplePluginUploadBodyLimit)
	}
	if c.Request.ContentLength > limit {
		return &mapleWafDecision{status: http.StatusRequestEntityTooLarge, code: "request_body_too_large", message: mapleBodyTooLargeMessage}
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
	return nil
}

// maplePanicMessage is the client-facing text of a recovered panic. The panic
// value can carry internal detail (URLs, keys, file paths), so it stays in the
// server log and the client gets the request id to quote instead.
func maplePanicMessage(c *gin.Context) string {
	return common.MessageWithRequestId("Panic detected", c.GetString(common.RequestIdKey)) +
		". Please submit a issue here: https://github.com/Calcium-Ion/new-api"
}

func mapleTruncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

// mapleWriteDecision answers in the envelope the route family already uses:
// {success,message} on the console API, the protocol's own error object on
// relay routes, and the gateway's ordinary 404 for probes.
func mapleWriteDecision(c *gin.Context, class mapleRouteClass, decision *mapleWafDecision) {
	defer c.Abort()
	if decision.notFound {
		// Same headers and body as controller.RelayNotFound, so a probe cannot
		// tell a blocked path from a missing one.
		c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private, max-age=0")
		c.Header("Pragma", "no-cache")
		c.Header("Expires", "0")
		c.JSON(http.StatusNotFound, gin.H{"error": types.OpenAIError{
			Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
			Type:    "invalid_request_error",
			Param:   "",
			Code:    "",
		}})
		return
	}
	c.Header("Cache-Control", "no-store")
	if decision.retryAfter > 0 {
		c.Header("Retry-After", strconv.FormatInt(decision.retryAfter, 10))
	}
	requestID := c.GetString(common.RequestIdKey)
	requestPath := c.Request.URL.Path
	if class == mapleClassConsole || (class == mapleClassWeb && strings.HasPrefix(requestPath, "/api/")) {
		common.ApiErrorStatus(c, decision.status, common.NewMessage(decision.message), gin.H{"code": decision.code, "request_id": requestID})
		return
	}
	message := common.MessageWithRequestId(decision.message, requestID)
	switch {
	case strings.HasPrefix(requestPath, "/v1/messages"):
		errorType := "permission_error"
		if decision.status == http.StatusRequestEntityTooLarge {
			errorType = "request_too_large"
		}
		c.JSON(decision.status, gin.H{"type": "error", "error": gin.H{"type": errorType, "message": message}})
	case strings.HasPrefix(requestPath, "/v1beta"):
		c.JSON(decision.status, gin.H{"error": gin.H{"code": decision.status, "message": message, "status": "PERMISSION_DENIED"}})
	default:
		c.JSON(decision.status, gin.H{"error": gin.H{"message": message, "type": "invalid_request_error", "code": decision.code}})
	}
}
