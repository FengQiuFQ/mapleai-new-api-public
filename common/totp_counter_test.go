package common

import (
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
)

func TestMatchTOTPCounterKeepsTheMatchedStepAcrossClockBoundary(t *testing.T) {
	secret := "JBSWY3DPEHPK3PXP"
	now := time.Unix(1800000029, 0)
	code, err := totp.GenerateCode(secret, now)
	require.NoError(t, err)
	for _, at := range []time.Time{now, now.Add(time.Second), now.Add(30 * time.Second)} {
		counter, valid := MatchTOTPCounter(secret, code, at)
		require.True(t, valid)
		require.Equal(t, now.Unix()/30, counter)
	}
	_, valid := MatchTOTPCounter(secret, code, now.Add(61*time.Second))
	require.False(t, valid)
	for _, invalid := range []string{"", "12345", "+12345", "abcdef", "1234567"} {
		_, valid := MatchTOTPCounter(secret, invalid, now)
		require.False(t, valid, invalid)
	}
}
