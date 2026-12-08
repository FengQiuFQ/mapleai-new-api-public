package middleware

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/requestcapture"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type smallFixtureStore struct {
	saved chan requestcapture.PreparedSmallExchange
}

func (*smallFixtureStore) Ready(context.Context) bool { return true }
func (s *smallFixtureStore) Save(_ context.Context, e requestcapture.PreparedSmallExchange) error {
	s.saved <- e
	return nil
}
func (*smallFixtureStore) StoredBytes(context.Context) (int64, error)                 { return 0, nil }
func (*smallFixtureStore) AddSkipped(context.Context, time.Time, string, int64) error { return nil }
func (*smallFixtureStore) Cleanup(context.Context, time.Time) error                   { return nil }

type smallCountingBody struct {
	io.Reader
	reads int
}

func (b *smallCountingBody) Read(p []byte) (int, error) { b.reads++; return b.Reader.Read(p) }
func (*smallCountingBody) Close() error                 { return nil }
func TestSmallRequestCapturePreservesDecodedHTTPAndStreaming(t *testing.T) {
	for _, scenario := range []struct {
		name               string
		stream, compressed bool
	}{{"json", false, false}, {"sse", true, false}, {"gzip-json", false, true}, {"gzip-sse", true, true}} {
		t.Run(scenario.name, func(t *testing.T) {
			store := &smallFixtureStore{saved: make(chan requestcapture.PreparedSmallExchange, 1)}
			recorder := requestcapture.NewSmallRecorder(store, nil)
			defer recorder.Close()
			recorder.ApplyEnabled(true)
			require.Eventually(t, func() bool { return recorder.Enabled() && !recorder.QuotaFull() }, time.Second, time.Millisecond)
			input := `{"input":"fixture-prompt","api_key":"credential-fixture"}`
			output := `{"answer":"fixture-response"}`
			contentType := "application/json"
			if scenario.stream {
				output = "data: {\"text\":\"fixture-response\"}\n\ndata: [DONE]\n\n"
				contentType = "text/event-stream"
			}
			var wire io.Reader = strings.NewReader(input)
			if scenario.compressed {
				var compressed bytes.Buffer
				writer := gzip.NewWriter(&compressed)
				_, err := writer.Write([]byte(input))
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				wire = bytes.NewReader(compressed.Bytes())
			}
			body := &smallCountingBody{Reader: wire}
			readsBeforeCapture := 0
			router := gin.New()
			router.Use(DecompressRequestMiddleware(), func(c *gin.Context) {
				c.Set("id", 11)
				c.Set("token_id", 12)
				readsBeforeCapture = body.reads
				c.Next()
			}, SmallRequestCapture(recorder))
			router.POST("/v1/responses", func(c *gin.Context) {
				require.Equal(t, readsBeforeCapture, body.reads, "capture must not consume unread request bytes")
				defer common.CleanupBodyStorage(c)
				storage, err := common.GetBodyStorage(c)
				require.NoError(t, err)
				decoded, err := storage.Bytes()
				require.NoError(t, err)
				require.Equal(t, input, string(decoded))
				handle := requestcapture.SmallFromContext(c.Request.Context())
				require.NotNil(t, handle)
				c.Header("Content-Type", contentType)
				c.Status(200)
				_, err = c.Writer.WriteString(output)
				require.NoError(t, err)
				if scenario.stream {
					c.Writer.Flush()
				}
				handle.Usage(requestcapture.SmallUsage{InputTokens: 1, ActualCost: "0", RequestID: "fixture-request", Model: "fixture-model", Settlement: "settled"})
			})
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/v1/responses", body)
			request.Header.Set("Content-Type", "application/json")
			if scenario.compressed {
				request.Header.Set("Content-Encoding", "gzip")
			}
			request.Header.Set("Authorization", "Bearer credential-fixture")
			router.ServeHTTP(response, request)
			require.Equal(t, 200, response.Code)
			require.Equal(t, output, response.Body.String())
			require.Equal(t, contentType, response.Header().Get("Content-Type"))
			select {
			case saved := <-store.saved:
				require.NotContains(t, string(saved.RequestBody), "credential-fixture")
				require.Equal(t, int64(11), saved.UserID)
				require.Equal(t, int64(12), saved.APIKeyID)
				if scenario.stream {
					events := strings.Split(strings.TrimSuffix(string(saved.ResponseBody), "\n\n"), "\n\n")
					require.Len(t, events, 2)
					data, found := strings.CutPrefix(events[0], "data:")
					require.True(t, found)
					var payload struct {
						Text string `json:"text"`
					}
					require.NoError(t, common.UnmarshalJsonStr(strings.TrimPrefix(data, " "), &payload))
					require.Equal(t, "fixture-response", payload.Text)
					terminal, found := strings.CutPrefix(events[1], "data:")
					require.True(t, found)
					require.Equal(t, "[DONE]", strings.TrimPrefix(terminal, " "))
				} else {
					require.Equal(t, output, string(saved.ResponseBody))
				}
			case <-time.After(time.Second):
				t.Fatal("small request was not persisted")
			}
		})
	}
}
