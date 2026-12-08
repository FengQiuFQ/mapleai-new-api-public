package system_setting

import (
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/config"
)

// CapAPIEndpoint is the URL prefix of the Cap widget API. The web console
// appends "<scope>/" to it, for example "/api/cap/login/".
const CapAPIEndpoint = "/api/cap/"

// CapForceDisableEnv names the break-glass switch: any value other than
// empty, "0" or "false" turns Cap off regardless of the stored options, so a
// bad configuration can always be undone without the database.
const CapForceDisableEnv = "CAP_FORCE_DISABLE"

// MapleCapSettings configures the built-in Cap proof-of-work verifier
// (option keys "cap.*"). The challenge signing key is derived from
// SESSION_SECRET, so no secret is stored here.
type MapleCapSettings struct {
	Enabled bool `json:"enabled"`
	// ChallengeCount is the number of puzzles per challenge.
	ChallengeCount int `json:"challenge_count"`
	// ChallengeSize is the salt length of each puzzle in hex characters.
	ChallengeSize int `json:"challenge_size"`
	// Difficulty is the target prefix length in hex characters; the expected
	// work is ChallengeCount * 16^Difficulty hashes.
	Difficulty          int `json:"difficulty"`
	ChallengeTTLSeconds int `json:"challenge_ttl_seconds"`
	TokenTTLSeconds     int `json:"token_ttl_seconds"`
}

// MapleCapIntBound is the accepted range of one numeric "cap.*" option.
type MapleCapIntBound struct {
	Min int
	Max int
}

// MapleCapIntBounds lists the accepted range of each numeric "cap.*" option.
var MapleCapIntBounds = map[string]MapleCapIntBound{
	"cap.challenge_count":       {Min: 10, Max: 200},
	"cap.challenge_size":        {Min: 16, Max: 64},
	"cap.difficulty":            {Min: 2, Max: 5},
	"cap.challenge_ttl_seconds": {Min: 60, Max: 3600},
	"cap.token_ttl_seconds":     {Min: 30, Max: 1800},
}

var mapleCapSettings = MapleCapSettings{
	ChallengeCount:      50,
	ChallengeSize:       32,
	Difficulty:          4,
	ChallengeTTLSeconds: 600,
	TokenTTLSeconds:     300,
}

// MapleTurnstileSettings holds the Turnstile options that the legacy
// Turnstile* option keys do not cover (option keys "turnstile.*").
type MapleTurnstileSettings struct {
	// Hostnames is a comma-separated list of the site hostnames a Turnstile
	// token may have been solved on. Empty accepts any hostname.
	Hostnames string `json:"hostnames"`
}

var mapleTurnstileSettings = MapleTurnstileSettings{}

func init() {
	config.GlobalConfig.Register("cap", &mapleCapSettings)
	config.GlobalConfig.Register("turnstile", &mapleTurnstileSettings)
}

// GetCapSettings returns a copy of the Cap settings with every numeric value
// clamped to its accepted range, so handlers never act on a stored value that
// predates validation.
func GetCapSettings() MapleCapSettings {
	settings := mapleCapSettings
	bounds := MapleCapIntBounds
	settings.ChallengeCount = bounds["cap.challenge_count"].Clamp(settings.ChallengeCount)
	settings.ChallengeSize = bounds["cap.challenge_size"].Clamp(settings.ChallengeSize)
	settings.Difficulty = bounds["cap.difficulty"].Clamp(settings.Difficulty)
	settings.ChallengeTTLSeconds = bounds["cap.challenge_ttl_seconds"].Clamp(settings.ChallengeTTLSeconds)
	settings.TokenTTLSeconds = bounds["cap.token_ttl_seconds"].Clamp(settings.TokenTTLSeconds)
	return settings
}

// Clamp limits value to the bound.
func (b MapleCapIntBound) Clamp(value int) int {
	return min(max(value, b.Min), b.Max)
}

// Contains reports whether value is inside the bound.
func (b MapleCapIntBound) Contains(value int) bool {
	return value >= b.Min && value <= b.Max
}

func (s MapleCapSettings) ChallengeTTL() time.Duration {
	return time.Duration(s.ChallengeTTLSeconds) * time.Second
}

func (s MapleCapSettings) TokenTTL() time.Duration {
	return time.Duration(s.TokenTTLSeconds) * time.Second
}

// CapForceDisabled reports whether the CAP_FORCE_DISABLE break-glass switch
// is set. It is read on every call so it cannot be cached into a stale state.
func CapForceDisabled() bool {
	value := strings.TrimSpace(os.Getenv(CapForceDisableEnv))
	return value != "" && value != "0" && !strings.EqualFold(value, "false")
}

// CapEnabled reports whether protected routes must present a Cap token.
func CapEnabled() bool {
	return mapleCapSettings.Enabled && !CapForceDisabled()
}

// TurnstileHostnameAllowed reports whether a Turnstile siteverify hostname
// matches the configured site hostnames. With none configured every hostname
// is accepted, which is the upstream behaviour.
func TurnstileHostnameAllowed(hostname string) bool {
	configured := strings.TrimSpace(mapleTurnstileSettings.Hostnames)
	if configured == "" {
		return true
	}
	for allowed := range strings.SplitSeq(configured, ",") {
		if allowed = strings.TrimSpace(allowed); allowed != "" && strings.EqualFold(allowed, hostname) {
			return true
		}
	}
	return false
}
