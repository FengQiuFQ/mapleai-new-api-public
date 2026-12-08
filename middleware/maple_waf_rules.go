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
	"bytes"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Rule families of the request firewall. Each family has one mode
// (off/monitor/block) in the maple_waf options.
type mapleWafFamily uint8

const (
	mapleFamilyMethod mapleWafFamily = iota
	mapleFamilyMalformed
	mapleFamilyTraversal
	mapleFamilyProbe
	mapleFamilyExploit
	mapleFamilyScanner
	mapleFamilyInjection
	mapleFamilyCount
)

var mapleWafFamilyNames = [mapleFamilyCount]string{
	"method", "malformed", "traversal", "probe", "exploit", "scanner", "injection",
}

// mapleRouteClass decides which rules may look at a request. Relay traffic
// (model APIs, plugin vendor routes) is only checked on method, path, query
// encoding and a few headers; its bodies are never read.
type mapleRouteClass uint8

const (
	// mapleClassConsole is a registered /api/... console route.
	mapleClassConsole mapleRouteClass = iota
	// mapleClassRelay is any other registered route (/v1, /v1beta, /pg, /mj,
	// task, video and dashboard billing routes).
	mapleClassRelay
	// mapleClassUnmatchedAPI is an unregistered path that carries an API
	// credential or a body: most likely a JS task plugin vendor route.
	mapleClassUnmatchedAPI
	// mapleClassWeb is an unregistered GET/HEAD/OPTIONS path without API
	// credentials: the SPA, static files, probes and junk.
	mapleClassWeb
)

// mapleWafRequest is the part of a request the rules inspect.
type mapleWafRequest struct {
	class    mapleRouteClass
	fullPath string
	method   string
	path     string // decoded URL path
	rawPath  string // path as sent, before percent-decoding
	rawQuery string
	header   http.Header
}

type mapleWafHit struct {
	family mapleWafFamily
	rule   string
}

// Headers that carry credentials are never inspected.
var mapleWafSecretHeaders = map[string]struct{}{
	"Authorization":          {},
	"X-Maple-Attestation":    {},
	"Proxy-Authorization":    {},
	"Cookie":                 {},
	"X-Api-Key":              {},
	"X-Goog-Api-Key":         {},
	"Mj-Api-Secret":          {},
	"Sec-Websocket-Key":      {},
	"Sec-Websocket-Protocol": {},
}

// Headers that are never free text: shell syntax in them is an attack probe.
var mapleWafStructuredHeaders = []string{
	"User-Agent", "Referer", "Origin", "X-Forwarded-For", "X-Forwarded-Host",
	"X-Real-Ip", "X-Originating-Ip", "X-Client-Ip", "Cf-Connecting-Ip",
}

// Query keys whose values are opaque tokens, codes or signatures.
var mapleWafOpaqueQueryKeys = map[string]struct{}{
	"turnstile": {}, "cap": {}, "cap_token": {}, "code": {}, "state": {}, "token": {},
	"key": {}, "access_token": {}, "refresh_token": {}, "id_token": {}, "sign": {},
	"signature": {}, "sig": {}, "hash": {}, "credential": {}, "credentials": {},
	"access": {}, "aff": {}, "password": {}, "secret": {}, "nonce": {}, "ticket": {},
}

// Extensions of server-side scripts, backups, dumps, keys and config files.
// The SPA build only serves .js/.css/.map/.txt/.json/.wasm/fonts/images.
var mapleWafProbeExtensions = map[string]struct{}{
	"php": {}, "php3": {}, "php4": {}, "php5": {}, "php7": {}, "phtml": {}, "phar": {},
	"asp": {}, "aspx": {}, "ashx": {}, "asmx": {}, "axd": {}, "jsp": {}, "jspx": {},
	"cfm": {}, "cgi": {}, "pl": {}, "action": {},
	"env": {}, "ini": {}, "conf": {}, "config": {}, "cfg": {}, "yml": {}, "yaml": {},
	"toml": {}, "properties": {}, "htaccess": {}, "htpasswd": {},
	"bak": {}, "backup": {}, "old": {}, "orig": {}, "save": {}, "swp": {}, "swo": {},
	"sql": {}, "sqlite": {}, "sqlite3": {}, "db": {}, "mdb": {}, "dump": {},
	"tar": {}, "tgz": {}, "gz": {}, "bz2": {}, "xz": {}, "zip": {}, "rar": {}, "7z": {},
	"war": {}, "jar": {}, "pem": {}, "key": {}, "p12": {}, "pfx": {}, "jks": {},
	"log": {}, "git": {}, "svn": {},
}

// First path segments of well-known scanner targets. None of them is a route
// of this gateway or its SPA.
var mapleWafProbeSegments = map[string]struct{}{
	"wordpress": {}, "xmlrpc": {}, "cgi-bin": {}, "phpmyadmin": {}, "pma": {},
	"myadmin": {}, "mysqladmin": {}, "adminer": {}, "actuator": {}, "server-status": {},
	"server-info": {}, "hnap1": {}, "boaform": {}, "solr": {}, "owa": {}, "ecp": {},
	"autodiscover": {}, "druid": {}, "jenkins": {}, "hudson": {}, "telescope": {},
	"_ignition": {}, "_profiler": {}, "jolokia": {}, "geoserver": {}, "nacos": {},
	"jmx-console": {}, "web-console": {}, "invoker": {}, "axis2": {}, "+cscoe+": {},
	"+cscol+": {}, "manager": {}, "phpunit": {}, "vendor": {}, "containers": {},
}

// Known unambiguous names of probe files without a denied extension.
var mapleWafProbeFiles = map[string]struct{}{
	"config.json": {}, "package.json": {}, "composer.json": {}, "composer.lock": {},
	"appsettings.json": {}, "credentials.json": {}, "docker-compose.yml": {},
	"web.config": {}, "id_rsa": {}, "id_ed25519": {}, "wp-config": {},
}

// Self-identifying offensive tools. Generic clients (curl, wget, SDKs, empty
// user agents) are never listed: API clients legitimately use them.
var mapleScannerUserAgents = [][]byte{
	[]byte("sqlmap"), []byte("nikto"), []byte("nmap scripting engine"), []byte("masscan"),
	[]byte("zgrab"), []byte("acunetix"), []byte("nessus"), []byte("wpscan"), []byte("dirbuster"),
	[]byte("gobuster"), []byte("nuclei"), []byte("wfuzz"), []byte("ffuf"), []byte("feroxbuster"),
	[]byte("jaeles"), []byte("dirsearch"), []byte("netsparker"), []byte("commix"), []byte("havij"),
	[]byte("xsstrike"), []byte("openvas"), []byte("w3af"), []byte("arachni"),
}

var (
	mapleJNDIPattern       = regexp.MustCompile(`(?i)\$\{[^}]{0,64}?(?:jndi|lower:|upper:|::-|env:|sys:|java:|base64:|date:|main:|ctx:|k8s:|docker:|log4j:|spring:|bundle:|marker:|sd:|web:)`)
	mapleShellshockPattern = regexp.MustCompile(`^\s*\(\s*\)\s*\{`)
	mapleSQLiPattern       = regexp.MustCompile(`(?i)\bunion\b[\s/*()+]+(?:(?:all|distinct)[\s/*()+]+)?select\b|\binformation_schema\b|\b(?:sleep|benchmark|pg_sleep|extractvalue|updatexml|load_file)\s*\(|\bwaitfor\s+delay\b|\binto\s+(?:out|dump)file\b|\bxp_cmdshell\b|'\s*(?:or|and)\s+'?\w+'?\s*=\s*'?\w+|;\s*(?:drop|truncate|alter)\s+table\b`)
	mapleXSSPattern        = regexp.MustCompile(`(?i)<\s*script\b|\b(?:java|vb)script\s*:|<\s*(?:iframe|object|embed|svg|img|body|details|video|audio|math)\b[^>]*\bon[a-z]+\s*=|\bon(?:error|load|mouseover|focus|toggle|animationstart|pointerenter)\s*=|\bsrcdoc\s*=|document\s*\.\s*(?:cookie|domain)\b`)
	mapleCommandPattern    = regexp.MustCompile(`(?i)/etc/(?:passwd|shadow)\b|/proc/self/|\bcmd(?:\.exe)?\s+/c\b|\bpowershell(?:\.exe)?\s+-|[;&|]\s*(?:wget|curl)\s+\S*(?:https?://|\d+\.\d+\.\d+\.\d+)|[;&|]\s*(?:bash|sh|nc|ncat)\s+-|\$\(\s*(?:cat|id|whoami|uname|wget|curl|sleep)\b|` + "`" + `\s*(?:id|whoami|uname)\b|\|\s*(?:ba)?sh\b|\{\{\s*\d+\s*\*\s*\d+\s*\}\}|\$\{\s*\d+\s*\*\s*\d+\s*\}|\.\./\.\./|\.\.\\\.\.\\|\b(?:php|file|expect|phar|gopher|dict)://`)
)

// evaluate runs the enabled rule families, cheapest first. It returns the
// first hit of a family in block mode with blocked=true, or else the first
// hit of a family in monitor mode. hit.rule is empty when nothing matched.
func (p *mapleWafPolicy) evaluate(req *mapleWafRequest) (hit mapleWafHit, blocked bool) {
	for family := range mapleFamilyCount {
		mode := p.modes[family]
		if mode == mapleModeOff {
			continue
		}
		rule := p.familyRule(family, req)
		if rule == "" {
			continue
		}
		if mode == mapleModeBlock {
			return mapleWafHit{family: family, rule: rule}, true
		}
		if hit.rule == "" {
			hit = mapleWafHit{family: family, rule: rule}
		}
	}
	return hit, false
}

func (p *mapleWafPolicy) familyRule(family mapleWafFamily, req *mapleWafRequest) string {
	switch family {
	case mapleFamilyMethod:
		return mapleMethodRule(req.method)
	case mapleFamilyMalformed:
		return p.malformedRule(req)
	case mapleFamilyTraversal:
		return mapleTraversalRule(req)
	case mapleFamilyProbe:
		return mapleProbeRule(req)
	case mapleFamilyExploit:
		return mapleExploitRule(req)
	case mapleFamilyScanner:
		if mapleIsScannerUserAgent(req.header.Get("User-Agent")) {
			return "scanner.user_agent"
		}
	case mapleFamilyInjection:
		return mapleInjectionRule(req)
	}
	return ""
}

// mapleIsScannerUserAgent matches the tool names as whole words, case
// insensitively, in the first 512 bytes. It runs on every relay request, so
// it lowercases into a stack buffer instead of using a case-folding regexp.
func mapleIsScannerUserAgent(userAgent string) bool {
	if userAgent == "" {
		return false
	}
	var buffer [512]byte
	lower := buffer[:min(len(userAgent), len(buffer))]
	for i := range lower {
		character := userAgent[i]
		if character >= 'A' && character <= 'Z' {
			character += 'a' - 'A'
		}
		lower[i] = character
	}
	for _, name := range mapleScannerUserAgents {
		for offset := 0; offset < len(lower); {
			index := bytes.Index(lower[offset:], name)
			if index < 0 {
				break
			}
			start, end := offset+index, offset+index+len(name)
			if (start == 0 || !mapleIsWordByte(lower[start-1])) && (end == len(lower) || !mapleIsWordByte(lower[end])) {
				return true
			}
			offset = start + 1
		}
	}
	return false
}

func mapleIsWordByte(character byte) bool {
	return character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '_'
}

func mapleMethodRule(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return ""
	}
	return "method.disallowed"
}

func (p *mapleWafPolicy) malformedRule(req *mapleWafRequest) string {
	if len(req.path) > p.maxPathBytes {
		return "malformed.path_length"
	}
	if len(req.rawQuery) > p.maxQueryBytes {
		return "malformed.query_length"
	}
	headerCount := 0
	for _, values := range req.header {
		headerCount += len(values)
	}
	if headerCount > p.maxHeaderCount {
		return "malformed.header_count"
	}
	for i := 0; i < len(req.path); i++ {
		if b := req.path[i]; b < 0x20 || b == 0x7f {
			return "malformed.path_control"
		}
	}
	if !utf8.ValidString(req.path) {
		return "malformed.path_utf8"
	}
	if strings.Contains(req.rawQuery, "%00") {
		return "malformed.query_nul"
	}
	return ""
}

// mapleHasDotDotSegment reports whether a path has a ".." segment, with both
// "/" and "\" as separators.
func mapleHasDotDotSegment(value string) bool {
	for offset := 0; ; {
		index := strings.Index(value[offset:], "..")
		if index < 0 {
			return false
		}
		start := offset + index
		end := start + 2
		before := start == 0 || value[start-1] == '/' || value[start-1] == '\\'
		after := end == len(value) || value[end] == '/' || value[end] == '\\'
		if before && after {
			return true
		}
		offset = start + 1
	}
}

func mapleTraversalRule(req *mapleWafRequest) string {
	if mapleHasDotDotSegment(req.path) {
		return "traversal.path"
	}
	if strings.IndexByte(req.path, '%') >= 0 {
		// Double encoding such as %252e%252e reaches the handler as %2e%2e.
		if decoded, err := url.PathUnescape(req.path); err == nil && mapleHasDotDotSegment(decoded) {
			return "traversal.double_encoded"
		}
	}
	if strings.IndexByte(req.rawPath, '%') >= 0 {
		lower := strings.ToLower(req.rawPath)
		for _, marker := range []string{"%c0%ae", "%c0%af", "%c1%9c", "%e0%80%ae", "%u002e", "%u2215", "%uff0e"} {
			if strings.Contains(lower, marker) {
				return "traversal.overlong_encoding"
			}
		}
	}
	return ""
}

// mapleProbeRule matches requests for dotfiles, VCS metadata, backups, dumps,
// server-side scripts, well-known scanner targets and build directories. It
// only runs on unregistered paths; scanner target names only without API
// credentials, so a plugin vendor route can never collide with them.
func mapleProbeRule(req *mapleWafRequest) string {
	if req.class != mapleClassWeb && req.class != mapleClassUnmatchedAPI {
		return ""
	}
	lower := strings.ToLower(req.path)
	if lower == "/static" || strings.HasPrefix(lower, "/static/") {
		// The build has files only below /static; a directory request would
		// get an http.FileServer listing.
		if !strings.Contains(path.Base(lower), ".") || strings.HasSuffix(lower, "/") {
			return "probe.directory"
		}
	}
	first := true
	for segment := range strings.SplitSeq(strings.Trim(lower, "/"), "/") {
		if segment == "" {
			continue
		}
		if first {
			first = false
			_, target := mapleWafProbeSegments[segment]
			if req.class == mapleClassWeb && (target || strings.HasPrefix(segment, "wp-")) {
				return "probe.path"
			}
		}
		if strings.HasPrefix(segment, ".") && segment != "." && segment != ".." && segment != ".well-known" {
			return "probe.dotfile"
		}
		if _, ok := mapleWafProbeFiles[segment]; ok {
			return "probe.file"
		}
		if dot := strings.LastIndexByte(segment, '.'); dot >= 0 {
			if _, ok := mapleWafProbeExtensions[segment[dot+1:]]; ok {
				return "probe.extension"
			}
		}
	}
	return ""
}

// mapleDecodeQueryValue decodes a query component up to twice; on a decoding
// error the raw text is inspected.
func mapleDecodeQueryValue(value string) string {
	for range 2 {
		if strings.IndexByte(value, '%') < 0 && strings.IndexByte(value, '+') < 0 {
			return value
		}
		decoded, err := url.QueryUnescape(value)
		if err != nil {
			return value
		}
		value = decoded
	}
	return value
}

func mapleHasJNDI(value string) bool {
	return strings.Contains(value, "${") && mapleJNDIPattern.MatchString(value)
}

func mapleExploitRule(req *mapleWafRequest) string {
	for name, values := range req.header {
		for _, value := range values {
			jndi := mapleHasJNDI(value)
			shellshock := !jndi && strings.Contains(value, "()") && mapleShellshockPattern.MatchString(value)
			if !jndi && !shellshock {
				continue
			}
			if _, secret := mapleWafSecretHeaders[name]; secret {
				continue
			}
			if jndi {
				return "exploit.jndi_header"
			}
			return "exploit.shellshock"
		}
	}
	if mapleHasJNDI(req.path) {
		return "exploit.jndi_path"
	}
	if req.rawQuery != "" && (strings.Contains(req.rawQuery, "${") || strings.Contains(req.rawQuery, "%24") || strings.Contains(req.rawQuery, "%2524")) {
		if mapleHasJNDI(mapleDecodeQueryValue(req.rawQuery)) {
			return "exploit.jndi_query"
		}
	}
	return ""
}

// mapleInjectionRule is the heuristic family. It runs on console and web
// routes only: relay and plugin vendor requests carry free-form queries, and
// keeping heuristics off them keeps the relay hot path cheap.
func mapleInjectionRule(req *mapleWafRequest) string {
	if req.class != mapleClassConsole && req.class != mapleClassWeb {
		return ""
	}
	for _, name := range mapleWafStructuredHeaders {
		value := req.header.Get(name)
		if value != "" && mapleCommandPattern.MatchString(value) {
			return "injection.header_command"
		}
	}
	// Payment callbacks and webhooks carry signed parameters.
	if strings.Contains(req.fullPath, "/epay/") || strings.Contains(req.fullPath, "/webhook") {
		return ""
	}
	if req.class == mapleClassWeb {
		if mapleXSSPattern.MatchString(req.path) {
			return "injection.path_xss"
		}
		if mapleSQLiPattern.MatchString(req.path) {
			return "injection.path_sqli"
		}
	}
	for pair := range strings.SplitSeq(req.rawQuery, "&") {
		if pair == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		if rawValue == "" {
			continue
		}
		if _, opaque := mapleWafOpaqueQueryKeys[strings.ToLower(mapleDecodeQueryValue(rawKey))]; opaque {
			continue
		}
		value := mapleDecodeQueryValue(rawValue)
		switch {
		case strings.ContainsAny(value, "\r\n"):
			return "injection.query_crlf"
		case mapleSQLiPattern.MatchString(value):
			return "injection.query_sqli"
		case mapleXSSPattern.MatchString(value):
			return "injection.query_xss"
		case mapleCommandPattern.MatchString(value):
			return "injection.query_command"
		}
	}
	return ""
}
