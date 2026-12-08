package helper

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamSSEFramesJoinMultilineAndNamedEvents(t *testing.T) {
	for _, tc := range []struct {
		name, wire string
		want       []string
	}{
		{"multiline", "event: response.output_text.delta\ndata: {\"delta\":\ndata: \"answer\"}\n\n", []string{"{\"delta\":\n\"answer\",\"type\":\"response.output_text.delta\"}"}},
		{"missing separators", "data: {\"delta\":\"a\"}\ndata: {\"delta\":\"b\"}\ndata: [DONE]\n", []string{"{\"delta\":\"a\"}", "{\"delta\":\"b\"}", "[DONE]"}},
		{"multiline missing separators", "data: {\ndata: \"delta\":\"a\"}\ndata: {\"delta\":\"b\"}\ndata: [DONE]\n", []string{"{\"delta\":\"a\"}", "{\"delta\":\"b\"}", "[DONE]"}},
		{"named error", "event: error\ndata: {\"error\":{\ndata: \"message\":\"broken\"}}\n\n", []string{"{\"error\":{\n\"message\":\"broken\"},\"type\":\"error\"}"}},
		{"comments and metadata", ": ping\nid: 1\nretry: 100\n\ndata: {\"a\":1}\n\n", []string{"{\"a\":1}"}},
		{"eof partial", "data: {\"a\":\ndata: 1}\n", []string{"{\"a\":\n1}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frames := streamSSEFrames{limit: 1024}
			var actual []string
			emit := func(data string) bool { actual = append(actual, data); return true }
			for _, line := range strings.Split(strings.TrimSuffix(tc.wire, "\n"), "\n") {
				more, err := frames.add(line, emit)
				require.NoError(t, err)
				require.True(t, more)
			}
			require.True(t, frames.finish(emit))
			require.Len(t, actual, len(tc.want))
			for i := range actual {
				if tc.want[i] == "[DONE]" {
					assert.Equal(t, tc.want[i], actual[i])
				} else {
					assert.JSONEq(t, tc.want[i], actual[i])
				}
			}
		})
	}
}

func TestStreamSSEFramesBoundWholeFrameAndHonorStop(t *testing.T) {
	frames := streamSSEFrames{limit: 12}
	emit := func(string) bool { t.Fatal("partial frame emitted"); return true }
	_, err := frames.add("data: {\"a\":", emit)
	require.NoError(t, err)
	_, err = frames.add("data: \"too long\"}", emit)
	require.ErrorIs(t, err, bufio.ErrTooLong)
	frames = streamSSEFrames{limit: 1024}
	more, err := frames.add("data: {}", func(string) bool { return false })
	require.NoError(t, err)
	assert.False(t, more)
}

func TestStreamScannerHeartbeatFloodCannotExtendIdleDeadline(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 1
	t.Cleanup(func() { constant.StreamingTimeout = previous })
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	c, resp, info := setupStreamTest(t, reader)
	// Keep the pipe's real Close method; io.NopCloser would leave its writer
	// blocked even after the production scanner closes the response body.
	resp.Body = reader
	info.DisablePing = true
	stop := make(chan struct{})
	go func() {
		defer close(stop)
		for {
			if _, err := fmt.Fprint(writer, ": heartbeat\n\ndata: { }\n\ndata: {\ndata: }\n\n"); err != nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	started := time.Now()
	StreamScannerHandler(c, resp, info, func(string, *StreamResult) {})
	assert.Less(t, time.Since(started), 3*time.Second)
	assert.Equal(t, relaycommon.StreamEndReasonTimeout, info.StreamStatus.EndReason)
	assert.Zero(t, info.ReceivedResponseCount)
	select {
	case <-stop:
	case <-time.After(time.Second):
		t.Fatal("upstream not closed after timeout")
	}
}

func TestStreamScannerMultilinePayloadAtEOF(t *testing.T) {
	c, _, info := setupStreamTest(t, strings.NewReader(""))
	resp := &http.Response{Body: io.NopCloser(strings.NewReader("event: response.output_text.delta\ndata: {\"delta\":\ndata: \"answer\"}"))}
	var got []string
	StreamScannerHandler(c, resp, info, func(data string, _ *StreamResult) { got = append(got, data) })
	require.Len(t, got, 1)
	assert.JSONEq(t, `{"type":"response.output_text.delta","delta":"answer"}`, got[0])
	assert.Equal(t, 1, info.ReceivedResponseCount)
}
