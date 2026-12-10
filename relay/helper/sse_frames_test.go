package helper

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	appcommon "github.com/QuantumNous/new-api/common"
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

func TestIsStreamFirstResponse(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{"empty", "", false},
		{"done", "[DONE]", false},
		{"malformed", `{broken`, false},
		{"heartbeat", `{"type":"ping"}`, false},
		{"created", `{"type":"response.created","response":{"status":"in_progress"}}`, false},
		{"role only", `{"choices":[{"delta":{"role":"assistant","content":""}}]}`, false},
		{"whitespace output", `{"choices":[{"delta":{"content":" \n "}}]}`, true},
		{"empty content parts", `{"choices":[{"delta":{"content":[{"type":"text","text":""}]}}]}`, false},
		{"finish only", `{"choices":[{"delta":{},"finish_reason":"stop"}]}`, false},
		{"usage only", `{"choices":[],"usage":{"completion_tokens":1}}`, false},
		{"error", `{"error":{"message":"request failed"}}`, false},
		{"responses failed", `{"type":"response.failed","response":{"error":{"message":"failed"}}}`, false},
		{"responses empty terminal", `{"type":"response.completed","response":{"output":[]}}`, false},
		{"responses output metadata", `{"type":"response.output_item.added","item":{"type":"message","role":"assistant","content":[]}}`, false},
		{"claude start", `{"type":"message_start","message":{"role":"assistant"}}`, false},
		{"claude empty block", `{"type":"content_block_start","content_block":{"type":"text","text":""}}`, false},
		{"claude usage", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`, false},
		{"gemini empty", `{"candidates":[{"content":{"parts":[{"text":""}]},"finishReason":"STOP"}]}`, false},
		{"chat text", `{"choices":[{"delta":{"content":"answer"}}]}`, true},
		{"chat reasoning", `{"choices":[{"delta":{"reasoning_content":"thinking"}}]}`, true},
		{"chat content parts", `{"choices":[{"delta":{"content":[{"type":"text","text":"answer"}]}}]}`, true},
		{"chat tool", `{"choices":[{"delta":{"tool_calls":[{"function":{"name":"weather","arguments":"{"}}]}}]}`, true},
		{"responses text", `{"type":"response.output_text.delta","delta":"answer"}`, true},
		{"responses reasoning", `{"type":"response.reasoning_text.delta","delta":"thinking"}`, true},
		{"responses final fallback", `{"type":"response.completed","response":{"error":null,"output":[{"type":"message","content":[{"type":"output_text","text":"answer"}]}]}}`, true},
		{"claude delta", `{"type":"content_block_delta","delta":{"type":"text_delta","text":"answer"}}`, true},
		{"gemini text", `{"candidates":[{"content":{"parts":[{"text":"answer"}]}}]}`, true},
		{"provider-specific", `{"result":{"response":"answer"}}`, true},
		{"provider text and usage", `{"text":"answer","usage":{"completion_tokens":1}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, IsStreamFirstResponse(tc.data))
		})
	}
}

func TestStreamScannerFirstResponsePrecedesBlockedDownstreamHandler(t *testing.T) {
	c, resp, _ := setupStreamTest(t, strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: [DONE]\n\n"))
	appcommon.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now().Add(-time.Second))
	info := relaycommon.GenRelayInfoOpenAI(c, nil)
	info.DisablePing = true
	type observation struct{ first, handled time.Time }
	observed := make(chan observation, 1)
	release, finished := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		defer close(finished)
		StreamScannerHandler(c, resp, info, func(string, *StreamResult) {
			observed <- observation{info.FirstResponseTime, time.Now()}
			<-release
		})
	}()
	select {
	case got := <-observed:
		assert.True(t, got.first.After(info.StartTime), "recorded before forwarding enters the handler")
		assert.False(t, got.first.After(got.handled))
		select {
		case <-finished:
			t.Fatal("handler did not remain blocked")
		default:
		}
		// Releasing the downstream must not change the upstream receipt time.
		release <- struct{}{}
		select {
		case <-finished:
			assert.Equal(t, got.first, info.FirstResponseTime)
		case <-time.After(time.Second):
			t.Fatal("scanner did not finish")
		}
	case <-time.After(time.Second):
		t.Fatal("stream did not reach the handler")
	}
}

func TestStreamScannerNoOutputHasNoFirstResponse(t *testing.T) {
	for _, wire := range []string{
		"",
		": ping\n\ndata: {}\n\ndata: [DONE]\n\n",
		"data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"\"}}]}\n\ndata: {\"choices\":[],\"usage\":{\"completion_tokens\":0}}\n\ndata: [DONE]\n\n",
		"event: error\ndata: {\"error\":{\"message\":\"failed\"}}\n\n",
	} {
		c, resp, _ := setupStreamTest(t, strings.NewReader(wire))
		info := relaycommon.GenRelayInfoOpenAI(c, nil)
		info.DisablePing = true
		StreamScannerHandler(c, resp, info, func(string, *StreamResult) {})
		assert.False(t, info.HasSendResponse(), wire)
	}
}
