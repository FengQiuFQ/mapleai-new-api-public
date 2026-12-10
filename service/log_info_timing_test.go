package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
)

func TestRelayLogTimingUsesSharedOriginAndPreciseMilliseconds(t *testing.T) {
	started := time.Now()
	info := &relaycommon.RelayInfo{StartTime: started, FirstResponseTime: started.Add(1234*time.Millisecond + 560*time.Microsecond)}
	other := model.NewLogOther()
	appendRelayTiming(other, info, started.Add(2345*time.Millisecond+670*time.Microsecond))
	assert.InDelta(t, 1234.56, other.Snapshot()["frt"], 0.000001)
	assert.InDelta(t, 2345.67, other.Snapshot()["duration_ms"], 0.000001)
}

func TestRelayLogTimingDoesNotFabricateFirstToken(t *testing.T) {
	started := time.Now()
	for _, first := range []time.Time{time.Time{}, started.Add(-time.Second), started, started.Add(3 * time.Second)} {
		other := model.NewLogOther()
		appendRelayTiming(other, &relaycommon.RelayInfo{StartTime: started, FirstResponseTime: first}, started.Add(2*time.Second))
		assert.Equal(t, float64(2000), other.Snapshot()["duration_ms"])
		assert.NotContains(t, other.Snapshot(), "frt")
	}
}

func TestRelayLogTimingIgnoresInvalidStart(t *testing.T) {
	other := model.NewLogOther()
	appendRelayTiming(other, &relaycommon.RelayInfo{}, time.Now())
	assert.Empty(t, other.Snapshot())
	started := time.Now()
	appendRelayTiming(other, &relaycommon.RelayInfo{StartTime: started}, started.Add(-time.Second))
	assert.Empty(t, other.Snapshot())
}
