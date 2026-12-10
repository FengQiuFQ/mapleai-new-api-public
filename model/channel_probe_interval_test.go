package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/require"
)

func TestChannelProbeIdentificationIntervalUsesSavedChannelSetting(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		seconds int64
	}{{0, 7200}, {1, 60}, {60, 3600}, {120, 7200}, {1440, 86400}, {-1, 7200}, {1441, 7200}} {
		channel := &Channel{}
		channel.SetOtherSettings(dto.ChannelOtherSettings{ModelDetectionIntervalMinutes: tc.minutes})
		require.Equal(t, tc.seconds, ChannelIntelligenceIntervalSeconds(channel))
	}
}

func TestChannelProbeIdentificationSlotsAlignToShanghaiTimeAndDoNotDrift(t *testing.T) {
	channel := &Channel{}
	channel.SetOtherSettings(dto.ChannelOtherSettings{ModelDetectionIntervalMinutes: 1440})
	boundary := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC).Unix()
	require.Equal(t, boundary, ChannelIntelligenceProbeSlot(channel, boundary+59))
	require.Equal(t, boundary-86400, ChannelIntelligenceProbeSlot(channel, boundary-1))
	channel.SetOtherSettings(dto.ChannelOtherSettings{ModelDetectionIntervalMinutes: 60})
	require.Equal(t, boundary, ChannelIntelligenceProbeSlot(channel, boundary+3599))
	require.Equal(t, boundary+3600, ChannelIntelligenceProbeSlot(channel, boundary+3600))
}
