package service

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"golang.org/x/net/http/httpproxy"
	"golang.org/x/net/publicsuffix"
)

// The leak detector decides whether text about to reach a client names an
// upstream. It has two parts:
//
//   - a denylist, rebuilt every mapleLeakRefreshInterval into an immutable
//     snapshot: the host of every configured channel base URL, proxy and
//     absolute route URL, the registrable domain (eTLD+1) of each, its brand
//     label, the environment proxies, and the administrator's extra terms.
//     Preset official endpoints are public and never denied. Matching is a
//     single pass over the bytes (Aho-Corasick, ASCII case-insensitive), so it
//     is cheap enough for every stream frame;
//   - generic detectors for error contexts only: URLs that do not point at
//     this site, bare domains with common TLDs, IP literals, e-mail addresses
//     and key-looking secrets.
//
// Findings name the rule, never the matched text, so logs stay clean.

const mapleLeakRefreshInterval = 60 * time.Second

const (
	MapleLeakRuleDenylist = "denylist"
	MapleLeakRuleURL      = "url"
	MapleLeakRuleDomain   = "domain"
	MapleLeakRuleIP       = "ip"
	MapleLeakRuleSecret   = "secret"
	MapleLeakRuleEmail    = "email"
)

// mapleGenericBrandLabels are registrable-domain labels too common to deny on
// their own: words that ordinary prose, model output and our own messages use.
var mapleGenericBrandLabels = map[string]struct{}{
	"api": {}, "apis": {}, "www": {}, "app": {}, "apps": {}, "web": {}, "cdn": {}, "chat": {}, "model": {},
	"models": {}, "gateway": {}, "relay": {}, "proxy": {}, "upstream": {}, "server": {}, "service": {},
	"services": {}, "cloud": {}, "open": {}, "local": {}, "localhost": {}, "test": {}, "example": {},
	"internal": {}, "default": {}, "router": {}, "data": {}, "online": {}, "global": {}, "prod": {},
	"staging": {}, "home": {}, "free": {}, "fast": {}, "plus": {}, "token": {}, "tokens": {}, "error": {},
	"openai": {}, "anthropic": {}, "claude": {}, "gemini": {}, "google": {}, "azure": {}, "microsoft": {},
	"amazon": {}, "amazonaws": {}, "deepseek": {}, "qwen": {}, "grok": {}, "mistral": {}, "llama": {},
	"kimi": {}, "moonshot": {}, "zhipu": {}, "doubao": {}, "cohere": {}, "github": {}, "cloudflare": {},
}

type mapleLeakSnapshot struct {
	matcher *mapleTermMatcher
	// ownHosts are this site's hosts; URLs and domains pointing there are
	// not leaks.
	ownHosts []string
	terms    int
}

var (
	mapleLeakState     atomic.Pointer[mapleLeakSnapshot]
	mapleLeakWorker    workerLifecycle
	mapleLeakRefreshMu sync.Mutex
)

func mapleLeakDenylist() *mapleLeakSnapshot {
	if mapleLeakState.Load() == nil {
		MapleRefreshLeakDetector()
	}
	return mapleLeakState.Load()
}

func StartMapleLeakDetector(ctx context.Context) {
	mapleLeakWorker.start(ctx, func(ctx context.Context) {
		common.RunMaintenanceWorker(ctx, mapleLeakRefreshInterval, true, func(context.Context) { MapleRefreshLeakDetector() })
	})
}

func StopMapleLeakDetector(ctx context.Context) error { return mapleLeakWorker.stop(ctx) }

// MapleRefreshLeakDetector rebuilds the denylist from the channel table, the
// environment proxies and the shield settings. A database error keeps the
// channel part of the previous snapshot out rather than failing requests.
func MapleRefreshLeakDetector() {
	mapleLeakRefreshMu.Lock()
	defer mapleLeakRefreshMu.Unlock()
	defer func() {
		if recovered := recover(); recovered != nil {
			common.SysError(common.LogText("maple shield: denylist refresh failed: %v", recovered))
		}
	}()
	addresses, err := model.MapleChannelUpstreamTexts()
	if err != nil {
		common.SysError(common.LogText("maple shield: reading channel addresses failed: %s", err.Error()))
	}
	proxies := httpproxy.FromEnvironment()
	addresses = append(addresses, proxies.HTTPProxy, proxies.HTTPSProxy)
	extra := system_setting.GetMapleShieldSetting().ExtraDenyTerms
	mapleLeakState.Store(buildMapleLeakSnapshot(addresses, extra, []string{system_setting.ServerAddress}))
}

var mapleEmbeddedURLPattern = regexp.MustCompile(`(?i)\b(?:https?|wss?|socks5h?)://[^\s"'<>\\,]+`)

// buildMapleLeakSnapshot derives the denylist. addresses are free texts that
// may contain URLs (base URLs, channel settings JSON); extra are the
// administrator's terms; own are this site's addresses.
func buildMapleLeakSnapshot(addresses []string, extra []string, own []string) *mapleLeakSnapshot {
	ownHosts := make([]string, 0, len(own))
	ownLabels := map[string]struct{}{}
	for _, address := range own {
		host := mapleHostOf(address)
		if host == "" {
			continue
		}
		ownHosts = append(ownHosts, host)
		for label := range strings.SplitSeq(host, ".") {
			ownLabels[label] = struct{}{}
		}
	}
	terms := map[string]struct{}{}
	addHost := func(host string) {
		host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
		if host == "" || mapleIsPresetHost(host) || mapleIsOwnHost(host, ownHosts) {
			return
		}
		if ip := net.ParseIP(host); ip != nil {
			if !ip.IsLoopback() && !ip.IsUnspecified() {
				terms[ip.String()] = struct{}{}
			}
			return
		}
		if host == "localhost" || !strings.Contains(host, ".") {
			return
		}
		terms[host] = struct{}{}
		registrable, err := publicsuffix.EffectiveTLDPlusOne(host)
		if err != nil || mapleIsPresetRegistrable(registrable) || mapleIsOwnHost(registrable, ownHosts) {
			return
		}
		terms[registrable] = struct{}{}
		brand, _, _ := strings.Cut(registrable, ".")
		if _, generic := mapleGenericBrandLabels[brand]; generic {
			return
		}
		if _, ownLabel := ownLabels[brand]; ownLabel {
			return
		}
		if len(brand) >= 4 && strings.Trim(brand, "0123456789-") != "" {
			terms[brand] = struct{}{}
		}
	}
	for _, text := range addresses {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		if !strings.Contains(text, "://") {
			if !strings.ContainsAny(text, "{}[]\"' \t") {
				addHost(mapleHostOf(text))
			}
			continue
		}
		for _, found := range mapleEmbeddedURLPattern.FindAllString(text, -1) {
			addHost(mapleHostOf(found))
		}
	}
	for _, term := range extra {
		term = strings.ToLower(strings.TrimSpace(term))
		if utf8.RuneCountInString(term) < 3 {
			continue
		}
		terms[term] = struct{}{}
		if !strings.ContainsAny(term, " \t") && (strings.Contains(term, "://") || strings.Contains(term, ".")) {
			addHost(mapleHostOf(term))
		}
	}
	patterns := make([]string, 0, len(terms))
	for term := range terms {
		patterns = append(patterns, term)
	}
	return &mapleLeakSnapshot{matcher: newMapleTermMatcher(patterns), ownHosts: ownHosts, terms: len(patterns)}
}

// mapleHostOf returns the lower-case host of a URL or a bare host[:port].
func mapleHostOf(address string) string {
	address = strings.TrimSpace(address)
	if address == "" {
		return ""
	}
	if !strings.Contains(address, "://") {
		address = "//" + address
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
}

var mapleLeakPresetHosts = sync.OnceValues(func() (map[string]struct{}, map[string]struct{}) {
	hosts := map[string]struct{}{}
	registrables := map[string]struct{}{}
	for _, baseURL := range constant.ChannelBaseURLs {
		host := mapleHostOf(baseURL)
		if host == "" {
			continue
		}
		hosts[host] = struct{}{}
		if registrable, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
			registrables[registrable] = struct{}{}
		}
	}
	return hosts, registrables
})

func mapleIsPresetHost(host string) bool {
	hosts, _ := mapleLeakPresetHosts()
	_, preset := hosts[host]
	return preset
}

func mapleIsPresetRegistrable(registrable string) bool {
	_, registrables := mapleLeakPresetHosts()
	_, preset := registrables[registrable]
	return preset
}

func mapleIsOwnHost(host string, ownHosts []string) bool {
	for _, own := range ownHosts {
		if host == own || strings.HasSuffix(own, "."+host) || strings.HasSuffix(host, "."+own) {
			return true
		}
	}
	return false
}

// findDenied reports the first denied term in text. A term that starts or
// ends with an ASCII letter or digit only matches at a word boundary there,
// so a brand label is not found inside a longer word.
func (s *mapleLeakSnapshot) findDenied(text []byte) bool {
	if s == nil || s.matcher == nil {
		return false
	}
	return s.matcher.find(text)
}

var (
	mapleURLPattern    = regexp.MustCompile(`(?i)\b(?:https?|wss?|ftp|socks5h?)://[^\s"'<>\\` + "`" + `]+`)
	mapleDomainPattern = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:com|net|org|io|ai|dev|cn|co|app|cc|xyz|top|tech|site|online|cloud|pro|info|biz|vip|link|club|shop|store|live|fun|icu|work|ltd|run|gg|tv|me|hk|tw|sg|jp|uk|de|ru|kr|us|fr|internal|local|lan|example|test|invalid)\b`)
	mapleIPv4Pattern   = regexp.MustCompile(`\b(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}\b`)
	mapleIPv6Pattern   = regexp.MustCompile(`(?i)\[[0-9a-f:.]{2,}\]|\b(?:[0-9a-f]{1,4}:){3,7}[0-9a-f]{1,4}\b|\b[0-9a-f]{1,4}::(?:[0-9a-f]{1,4}:){0,5}[0-9a-f]{1,4}\b`)
	mapleEmailPattern  = regexp.MustCompile(`(?i)\b[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}\b`)
	mapleSecretPattern = regexp.MustCompile(`(?i)\b(?:sk|pk|rk)-[a-z0-9_\-]{16,}|\bAKIA[0-9A-Z]{16}\b|\bAIza[0-9A-Za-z_\-]{30,}|\b(?:api[_-]?key|access[_-]?token|secret|password|authorization)["']?\s*[:=]\s*["']?(?:bearer\s+)?[^\s"',;]{6,}|\bbearer\s+[a-z0-9._\-]{16,}`)
)

// mapleGenericLeakRule reports which generic detector, if any, finds an
// upstream trace in error text. URLs and domains of this site pass.
func (s *mapleLeakSnapshot) genericLeakRule(text string) string {
	if mapleSecretPattern.MatchString(text) {
		return MapleLeakRuleSecret
	}
	for _, found := range mapleURLPattern.FindAllString(text, -1) {
		if !s.isOwnAddress(found) {
			return MapleLeakRuleURL
		}
	}
	if mapleEmailPattern.MatchString(text) {
		return MapleLeakRuleEmail
	}
	for _, found := range mapleDomainPattern.FindAllString(text, -1) {
		if !s.isOwnAddress(found) {
			return MapleLeakRuleDomain
		}
	}
	if mapleIPv4Pattern.MatchString(text) || mapleIPv6Pattern.MatchString(text) {
		return MapleLeakRuleIP
	}
	return ""
}

func (s *mapleLeakSnapshot) isOwnAddress(address string) bool {
	if s == nil {
		return false
	}
	host := mapleHostOf(address)
	return host != "" && mapleIsOwnHost(host, s.ownHosts)
}

// MapleDetectLeak reports the rule that finds an upstream trace in text.
// The denylist always applies; generic adds the error-context detectors.
func MapleDetectLeak(text []byte, generic bool) (string, bool) {
	snapshot := mapleLeakDenylist()
	if snapshot.findDenied(text) {
		return MapleLeakRuleDenylist, true
	}
	if !generic {
		return "", false
	}
	if rule := snapshot.genericLeakRule(string(text)); rule != "" {
		return rule, true
	}
	return "", false
}

// mapleMaskGeneric replaces every generic finding in text with "***".
func (s *mapleLeakSnapshot) maskGeneric(text string) string {
	text = mapleSecretPattern.ReplaceAllString(text, "***")
	text = mapleURLPattern.ReplaceAllStringFunc(text, func(found string) string {
		if s.isOwnAddress(found) {
			return found
		}
		return "***"
	})
	text = mapleEmailPattern.ReplaceAllString(text, "***")
	text = mapleDomainPattern.ReplaceAllStringFunc(text, func(found string) string {
		if s.isOwnAddress(found) {
			return found
		}
		return "***"
	})
	text = mapleIPv4Pattern.ReplaceAllString(text, "***")
	return mapleIPv6Pattern.ReplaceAllString(text, "***")
}

// mapleTermMatcher is an Aho-Corasick automaton over bytes. ASCII letters are
// folded to lower case; other bytes (for example UTF-8 of CJK terms) match
// exactly.
type mapleTermMatcher struct {
	next  []map[byte]int32
	fail  []int32
	out   [][]int32
	terms [][]byte
}

func newMapleTermMatcher(patterns []string) *mapleTermMatcher {
	m := &mapleTermMatcher{next: []map[byte]int32{{}}, fail: []int32{0}, out: [][]int32{nil}}
	for _, pattern := range patterns {
		term := []byte(strings.ToLower(pattern))
		if len(term) == 0 {
			continue
		}
		index := int32(len(m.terms))
		m.terms = append(m.terms, term)
		state := int32(0)
		for _, b := range term {
			child, ok := m.next[state][b]
			if !ok {
				child = int32(len(m.next))
				m.next = append(m.next, map[byte]int32{})
				m.fail = append(m.fail, 0)
				m.out = append(m.out, nil)
				m.next[state][b] = child
			}
			state = child
		}
		m.out[state] = append(m.out[state], index)
	}
	queue := make([]int32, 0, len(m.next))
	for _, child := range m.next[0] {
		queue = append(queue, child)
	}
	for len(queue) > 0 {
		state := queue[0]
		queue = queue[1:]
		for b, child := range m.next[state] {
			queue = append(queue, child)
			fallback := m.fail[state]
			for {
				if target, ok := m.next[fallback][b]; ok && target != child {
					m.fail[child] = target
					break
				}
				if fallback == 0 {
					m.fail[child] = 0
					break
				}
				fallback = m.fail[fallback]
			}
			m.out[child] = append(m.out[child], m.out[m.fail[child]]...)
		}
	}
	return m
}

func mapleIsWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func (m *mapleTermMatcher) find(text []byte) bool {
	if m == nil || len(m.terms) == 0 {
		return false
	}
	state := int32(0)
	for i, raw := range text {
		b := raw
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		for {
			if target, ok := m.next[state][b]; ok {
				state = target
				break
			}
			if state == 0 {
				break
			}
			state = m.fail[state]
		}
		for _, index := range m.out[state] {
			term := m.terms[index]
			start := i - len(term) + 1
			if mapleIsWordByte(term[0]) && start > 0 && mapleIsWordByte(text[start-1]) {
				continue
			}
			if mapleIsWordByte(term[len(term)-1]) && i+1 < len(text) && mapleIsWordByte(text[i+1]) {
				continue
			}
			return true
		}
	}
	return false
}
