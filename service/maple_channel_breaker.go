package service

import (
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// The channel circuit breaker keeps a failing channel out of selection for a
// while without touching the database. It composes with the persistent
// auto-disable: auto-disable still decides definitive failures (and is the
// only thing an administrator sees in the channel list), the breaker only
// steers traffic around transient ones.
//
//   - Only channel faults count: what the sanitizer classifies as an upstream
//     problem (5xx, 429, upstream 401/402/403, timeouts, transport errors,
//     malformed responses, upstream model_not_found) plus streams that broke
//     off mid-way. Caller faults and local rejections never count.
//   - A closed circuit opens after BreakerConsecutiveFailures failures in a
//     row, or when at least BreakerMinSamples attempts in the last
//     BreakerWindowSeconds failed at BreakerFailureRatePercent or more.
//   - An open circuit stays open for the cooldown, which doubles on each
//     failed probe up to BreakerMaxCooldownSeconds. After it the next attempt
//     that selects the channel is the single half-open probe; success closes
//     the circuit, failure reopens it.
//   - Selection fails open: when every candidate is open they all stay
//     eligible (model.mapleKeepClosedCircuits). Pinned channels and session
//     affinity are never redirected.
//   - Enabling a channel or a successful channel test resets its circuit.
//
// State is per node and per channel (not per key of a multi-key channel).

type mapleCircuitState int

const (
	mapleCircuitClosed mapleCircuitState = iota
	mapleCircuitOpen
	mapleCircuitHalfOpen
)

type mapleCircuitBucket struct {
	second int64
	total  int
	failed int
}

type mapleChannelCircuit struct {
	mu          sync.Mutex
	state       mapleCircuitState
	consecutive int
	buckets     []mapleCircuitBucket
	openedAt    time.Time
	cooldown    time.Duration
	probeAt     time.Time
}

var (
	mapleCircuits     sync.Map // channel id -> *mapleChannelCircuit
	mapleBreakerClock = time.Now
)

func init() {
	model.MapleChannelCircuitOpen = MapleChannelCircuitOpen
}

type mapleBreakerConfig struct {
	consecutive int
	ratePercent int
	minSamples  int
	window      int
	cooldown    time.Duration
	maxCooldown time.Duration
}

func mapleBreakerSettings() (mapleBreakerConfig, bool) {
	setting := system_setting.GetMapleShieldSetting()
	positive := func(value, fallback int) int {
		if value <= 0 {
			return fallback
		}
		return value
	}
	cfg := mapleBreakerConfig{
		consecutive: positive(setting.BreakerConsecutiveFailures, 5),
		ratePercent: min(positive(setting.BreakerFailureRatePercent, 60), 100),
		minSamples:  positive(setting.BreakerMinSamples, 20),
		window:      min(positive(setting.BreakerWindowSeconds, 60), 3600),
		cooldown:    time.Duration(positive(setting.BreakerCooldownSeconds, 30)) * time.Second,
		maxCooldown: time.Duration(positive(setting.BreakerMaxCooldownSeconds, 300)) * time.Second,
	}
	cfg.maxCooldown = max(cfg.maxCooldown, cfg.cooldown)
	return cfg, setting.BreakerEnabled
}

func mapleCircuitFor(channelID int, create bool) *mapleChannelCircuit {
	if value, ok := mapleCircuits.Load(channelID); ok {
		return value.(*mapleChannelCircuit)
	}
	if !create {
		return nil
	}
	value, _ := mapleCircuits.LoadOrStore(channelID, &mapleChannelCircuit{})
	return value.(*mapleChannelCircuit)
}

// MapleChannelCircuitOpen reports whether selection should skip the channel:
// its circuit is open and cooling down, or its half-open probe is still
// running. A circuit whose cooldown has ended is eligible again; the attempt
// that selects it becomes the probe (MapleBreakerBeginAttempt).
func MapleChannelCircuitOpen(channelID int) bool {
	cfg, enabled := mapleBreakerSettings()
	if !enabled || channelID <= 0 {
		return false
	}
	circuit := mapleCircuitFor(channelID, false)
	if circuit == nil {
		return false
	}
	now := mapleBreakerClock()
	circuit.mu.Lock()
	defer circuit.mu.Unlock()
	switch circuit.state {
	case mapleCircuitOpen:
		return now.Before(circuit.openedAt.Add(circuit.cooldown))
	case mapleCircuitHalfOpen:
		// A probe that never reported (a crashed request) is replaced after a
		// cooldown so the circuit cannot stay stuck.
		return now.Before(circuit.probeAt.Add(max(circuit.cooldown, cfg.cooldown)))
	default:
		return false
	}
}

// MapleBreakerBeginAttempt turns the first attempt on a cooled-down open
// circuit into its half-open probe.
func MapleBreakerBeginAttempt(channelID int) {
	if _, enabled := mapleBreakerSettings(); !enabled || channelID <= 0 {
		return
	}
	circuit := mapleCircuitFor(channelID, false)
	if circuit == nil {
		return
	}
	now := mapleBreakerClock()
	circuit.mu.Lock()
	defer circuit.mu.Unlock()
	if circuit.state == mapleCircuitOpen && !now.Before(circuit.openedAt.Add(circuit.cooldown)) {
		circuit.state = mapleCircuitHalfOpen
		circuit.probeAt = now
	}
}

// MapleBreakerRecord adds one attempt outcome for a channel.
func MapleBreakerRecord(channelID int, failed bool) {
	cfg, enabled := mapleBreakerSettings()
	if !enabled || channelID <= 0 {
		return
	}
	circuit := mapleCircuitFor(channelID, failed)
	if circuit == nil {
		// A success on a channel that never failed needs no state.
		return
	}
	now := mapleBreakerClock()
	circuit.mu.Lock()
	defer circuit.mu.Unlock()
	if len(circuit.buckets) != cfg.window {
		circuit.buckets = make([]mapleCircuitBucket, cfg.window)
	}
	second := now.Unix()
	bucket := &circuit.buckets[second%int64(cfg.window)]
	if bucket.second != second {
		*bucket = mapleCircuitBucket{second: second}
	}
	bucket.total++
	if failed {
		bucket.failed++
		circuit.consecutive++
	} else {
		circuit.consecutive = 0
	}

	switch circuit.state {
	case mapleCircuitHalfOpen:
		if failed {
			circuit.state = mapleCircuitOpen
			circuit.openedAt = now
			circuit.cooldown = min(max(circuit.cooldown, cfg.cooldown)*2, cfg.maxCooldown)
			common.SysLog(common.LogText("maple shield: channel #%d circuit reopened after a failed probe, cooldown %s", channelID, circuit.cooldown))
			return
		}
		circuit.state = mapleCircuitClosed
		circuit.consecutive = 0
		circuit.cooldown = 0
		clear(circuit.buckets)
		common.SysLog(common.LogText("maple shield: channel #%d circuit closed after a successful probe", channelID))
	case mapleCircuitClosed:
		if !failed {
			return
		}
		total, failures := 0, 0
		for _, b := range circuit.buckets {
			if second-b.second < int64(cfg.window) {
				total += b.total
				failures += b.failed
			}
		}
		if circuit.consecutive >= cfg.consecutive || total >= cfg.minSamples && failures*100 >= total*cfg.ratePercent {
			circuit.state = mapleCircuitOpen
			circuit.openedAt = now
			circuit.cooldown = cfg.cooldown
			common.SysLog(common.LogText("maple shield: channel #%d circuit opened (%d consecutive failures, %d of %d in window), cooldown %s", channelID, circuit.consecutive, failures, total, circuit.cooldown))
		}
	}
}

// MapleResetChannelCircuit forgets a channel's circuit, for example after
// an administrator enabled it or a channel test passed.
func MapleResetChannelCircuit(channelID int) {
	mapleCircuits.Delete(channelID)
}

// MapleChannelCircuitStates lists the channels whose circuit is not closed,
// for read-only admin views: "open" or "half_open".
func MapleChannelCircuitStates() map[int]string {
	states := map[int]string{}
	mapleCircuits.Range(func(key, value any) bool {
		circuit := value.(*mapleChannelCircuit)
		circuit.mu.Lock()
		state := circuit.state
		circuit.mu.Unlock()
		switch state {
		case mapleCircuitOpen:
			states[key.(int)] = "open"
		case mapleCircuitHalfOpen:
			states[key.(int)] = "half_open"
		}
		return true
	})
	return states
}

// mapleBreakerRecordRelayError counts a failed attempt when it was the
// channel's fault.
func mapleBreakerRecordRelayError(channelID int, err *types.NewAPIError) {
	if err == nil || isModelScopedRelayError(err) {
		return
	}
	if MapleIsChannelFault(err) {
		MapleBreakerRecord(channelID, true)
	}
}

// mapleBreakerRecordSuccess counts a finished attempt. A stream the upstream
// broke off (read error or timeout) or ended with an error frame the fuse
// replaced counts as a failure; a client that went away does not count at
// all. Billing of the attempt is not affected.
func mapleBreakerRecordSuccess(c *gin.Context, stream *relaycommon.StreamStatus) {
	if c == nil {
		return
	}
	channelID := c.GetInt("channel_id")
	if c.GetBool(mapleStreamFaultKey) {
		MapleBreakerRecord(channelID, true)
		return
	}
	if stream != nil {
		switch stream.EndReason {
		case relaycommon.StreamEndReasonScannerErr, relaycommon.StreamEndReasonTimeout:
			MapleBreakerRecord(channelID, true)
			return
		case relaycommon.StreamEndReasonClientGone, relaycommon.StreamEndReasonPingFail:
			return
		}
	}
	MapleBreakerRecord(channelID, false)
}
