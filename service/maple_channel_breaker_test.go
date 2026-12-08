package service

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/stretchr/testify/assert"
)

// mapleBreakerTestSetup gives each test fresh circuits, a controllable clock
// and small thresholds.
func mapleBreakerTestSetup(t *testing.T) *time.Time {
	t.Helper()
	setting := system_setting.GetMapleShieldSetting()
	previous := *setting
	setting.Enabled = true
	setting.BreakerEnabled = true
	setting.BreakerConsecutiveFailures = 3
	setting.BreakerFailureRatePercent = 50
	setting.BreakerMinSamples = 10
	setting.BreakerWindowSeconds = 60
	setting.BreakerCooldownSeconds = 30
	setting.BreakerMaxCooldownSeconds = 100
	now := time.Unix(1_800_000_000, 0)
	previousClock := mapleBreakerClock
	mapleBreakerClock = func() time.Time { return now }
	mapleCircuits.Clear()
	t.Cleanup(func() {
		*setting = previous
		mapleBreakerClock = previousClock
		mapleCircuits.Clear()
	})
	return &now
}

func TestMapleBreakerOpensProbesAndCloses(t *testing.T) {
	now := mapleBreakerTestSetup(t)
	const channel = 41

	MapleBreakerRecord(channel, true)
	MapleBreakerRecord(channel, true)
	assert.False(t, MapleChannelCircuitOpen(channel))
	MapleBreakerRecord(channel, true)
	assert.True(t, MapleChannelCircuitOpen(channel), "three consecutive failures open the circuit")
	assert.Equal(t, map[int]string{channel: "open"}, MapleChannelCircuitStates())

	*now = now.Add(31 * time.Second)
	assert.False(t, MapleChannelCircuitOpen(channel), "a cooled-down circuit admits one probe")
	MapleBreakerBeginAttempt(channel)
	assert.True(t, MapleChannelCircuitOpen(channel), "no second request while the probe runs")
	assert.Equal(t, map[int]string{channel: "half_open"}, MapleChannelCircuitStates())

	MapleBreakerRecord(channel, true)
	assert.True(t, MapleChannelCircuitOpen(channel), "a failed probe reopens")
	*now = now.Add(31 * time.Second)
	assert.True(t, MapleChannelCircuitOpen(channel), "the cooldown doubled to 60s")
	*now = now.Add(30 * time.Second)
	assert.False(t, MapleChannelCircuitOpen(channel))
	MapleBreakerBeginAttempt(channel)
	MapleBreakerRecord(channel, false)
	assert.False(t, MapleChannelCircuitOpen(channel), "a successful probe closes")
	assert.Empty(t, MapleChannelCircuitStates())
}

func TestMapleBreakerFailureRate(t *testing.T) {
	mapleBreakerTestSetup(t)
	const channel = 42
	// Alternating outcomes never make three failures in a row; the rate is
	// checked when a failure arrives, here the 11th sample (6 of 11).
	for i := range 10 {
		MapleBreakerRecord(channel, i%2 == 0)
	}
	assert.False(t, MapleChannelCircuitOpen(channel))
	MapleBreakerRecord(channel, true)
	assert.True(t, MapleChannelCircuitOpen(channel))
}

func TestMapleBreakerCountsOnlyChannelFaults(t *testing.T) {
	mapleShieldTestSetup(t)
	mapleBreakerTestSetup(t)
	const channel = 43
	callerFault := types.WithOpenAIError(types.OpenAIError{Message: "messages: required", Type: "invalid_request_error"}, http.StatusBadRequest)
	local := types.NewErrorWithStatusCode(errors.New("quota"), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
	for range 5 {
		mapleBreakerRecordRelayError(channel, callerFault)
		mapleBreakerRecordRelayError(channel, local)
	}
	assert.False(t, MapleChannelCircuitOpen(channel))
	upstream := types.WithOpenAIError(types.OpenAIError{Message: "bad gateway", Type: "server_error"}, http.StatusBadGateway)
	for range 3 {
		mapleBreakerRecordRelayError(channel, upstream)
	}
	assert.True(t, MapleChannelCircuitOpen(channel))
}

func TestMapleBreakerHookAndReset(t *testing.T) {
	mapleBreakerTestSetup(t)
	for range 3 {
		MapleBreakerRecord(1, true)
		MapleBreakerRecord(2, true)
	}
	assert.True(t, MapleChannelCircuitOpen(1))
	assert.True(t, model.MapleChannelCircuitOpen(2), "the service installs the model hook")
	assert.False(t, model.MapleChannelCircuitOpen(3))

	MapleResetChannelCircuit(1)
	assert.False(t, MapleChannelCircuitOpen(1), "enabling or a passing test resets the circuit")

	system_setting.GetMapleShieldSetting().BreakerEnabled = false
	assert.False(t, MapleChannelCircuitOpen(2), "the switch turns the breaker off")
}
