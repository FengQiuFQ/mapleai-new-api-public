package requestcapture

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWebSocketNonTerminalErrorKeepsActiveTurn(t *testing.T) {
	m, _ := testManager(t)
	target := task(t, m, "user", 1, false)
	s := m.Begin(Meta{UserID: 1, Protocol: "websocket"})
	s.ClientFrame([]byte(`{"type":"response.create","model":"fixture"}`))
	n := s.WSRequest(3, []byte(`{"type":"response.create","model":"fixture"}`))
	s.Frame("upstream_control", n, []byte(`{"type":"response.cancel"}`))
	s.FrameNonTerminal("client_response", n, []byte(`{"type":"error","error":{"message":"control rejected"}}`))
	s.mu.Lock()
	ended := s.turnEnded
	s.mu.Unlock()
	require.False(t, ended)
	require.Equal(t, 1, s.LastAttempt())
	s.FrameNonTerminal("client_response", n, []byte(`{"type":"response.output_text.delta","delta":"still running"}`))
	s.Frame("client_response", n, []byte(`{"type":"response.failed","response":{"status":"failed"}}`))
	s.Finish(101)
	drain(t, m)
	rows, err := m.Records(context.Background(), target.ID, "", false, 10, 0)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Len(t, rows[0].Attempts, 1)
	require.Equal(t, 1, rows[0].Turn)
	var clientBytes int64
	for _, part := range rows[0].Parts {
		if part.Stage == "client_response" {
			clientBytes += part.Bytes
		}
	}
	require.Greater(t, clientBytes, int64(150))
}
