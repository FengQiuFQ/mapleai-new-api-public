package system_setting

import "github.com/QuantumNous/new-api/setting/config"

// MapleShieldSetting configures the upstream shield: the relay error
// sanitizer, the response fuse on relay routes and the in-memory channel
// circuit breaker. Every default is safe to run with; a value out of range
// falls back to its default where it is read.
type MapleShieldSetting struct {
	// Enabled controls optional success-body scanning and additional policies.
	// Public errors and response headers are always projected for clients.
	Enabled bool `json:"enabled"`
	// ExtraDenyTerms are extra words or hosts that must never reach a client
	// (upstream brands, account names). Host-like terms also deny their
	// registrable domain and brand label.
	ExtraDenyTerms []string `json:"extra_deny_terms"`
	// SuccessBodyMode decides what the fuse does when a denied term shows up
	// in a 2xx body or an ordinary stream frame: "monitor" logs it, "block"
	// replaces the body or ends the stream with a sanitized error, "off"
	// skips the scan.
	SuccessBodyMode string `json:"success_body_mode"`
	// MaxMessageLength caps the upstream validation detail appended to a
	// public error message.
	MaxMessageLength int `json:"max_message_length"`
	// ForwardRateLimitHeaders keeps the standard x-ratelimit-* response
	// headers of the upstream; Retry-After is always kept.
	ForwardRateLimitHeaders bool `json:"forward_rate_limit_headers"`

	BreakerEnabled             bool `json:"breaker_enabled"`
	BreakerConsecutiveFailures int  `json:"breaker_consecutive_failures"`
	BreakerFailureRatePercent  int  `json:"breaker_failure_rate_percent"`
	BreakerMinSamples          int  `json:"breaker_min_samples"`
	BreakerWindowSeconds       int  `json:"breaker_window_seconds"`
	BreakerCooldownSeconds     int  `json:"breaker_cooldown_seconds"`
	BreakerMaxCooldownSeconds  int  `json:"breaker_max_cooldown_seconds"`
}

const (
	MapleShieldModeMonitor = "monitor"
	MapleShieldModeBlock   = "block"
	MapleShieldModeOff     = "off"
)

var mapleShieldSetting = MapleShieldSetting{
	Enabled:                    true,
	ExtraDenyTerms:             []string{},
	SuccessBodyMode:            MapleShieldModeMonitor,
	MaxMessageLength:           300,
	ForwardRateLimitHeaders:    true,
	BreakerEnabled:             true,
	BreakerConsecutiveFailures: 5,
	BreakerFailureRatePercent:  60,
	BreakerMinSamples:          20,
	BreakerWindowSeconds:       60,
	BreakerCooldownSeconds:     30,
	BreakerMaxCooldownSeconds:  300,
}

func init() {
	config.GlobalConfig.Register("maple_shield", &mapleShieldSetting)
}

func GetMapleShieldSetting() *MapleShieldSetting {
	return &mapleShieldSetting
}
