package middleware

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMaplePublicHeadersKeepLocalIdentityWithoutLegacyBrandHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(Version(), RequestId())
	engine.GET("/api/status", func(c *gin.Context) {
		c.String(http.StatusOK, c.GetString(common.RequestIdKey))
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	requestID := recorder.Header().Get("X-Request-Id")
	require.NotEmpty(t, requestID)
	assert.Equal(t, requestID, recorder.Body.String(), "internal audit correlation keeps the same identifier")
	assert.Equal(t, common.Version, recorder.Header().Get("X-MapleAI-Version"))
	assert.Empty(t, recorder.Header().Get("X-New-Api-Version"))
	assert.Empty(t, recorder.Header().Get("X-Oneapi-Request-Id"))
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	assert.False(t, service.ShouldCopyUpstreamHeader(ctx, "X-Request-Id", []string{"provider-request"}))
	assert.Equal(t, "provider-request", ctx.GetString(common.UpstreamRequestIdKey))
	assert.True(t, service.MapleOwnResponseHeader("X-MapleAI-Version"))
	assert.True(t, service.MapleOwnResponseHeader("X-MapleAI-Other-Ratios"))
}

// mapleFuseServe runs handler behind the fuse on a relay route and returns
// the recorded response.
func mapleFuseServe(t *testing.T, path string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Next()
	})
	engine.Use(MapleResponseFuse())
	engine.POST(path, RouteTag("relay"), func(c *gin.Context) {
		c.Set(common.RequestIdKey, "req-fuse")
		c.Next()
	}, handler)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
	return recorder
}

func mapleFuseTestSetup(t *testing.T, mode string) {
	t.Helper()
	setting := system_setting.GetMapleShieldSetting()
	previous := *setting
	setting.Enabled = true
	setting.SuccessBodyMode = mode
	setting.ExtraDenyTerms = []string{"relay-a.test"}
	service.MapleRefreshLeakDetector()
	t.Cleanup(func() {
		*setting = previous
		service.MapleRefreshLeakDetector()
	})
}

func TestMapleFuseProviderCannotClaimLocalErrorProvenance(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeOff)
	system_setting.GetMapleShieldSetting().Enabled = false
	for _, stream := range []bool{false, true} {
		recorder := mapleFuseServe(t, "/v1/responses", func(c *gin.Context) {
			body := `{"type":"response.failed","response":{"id":"resp_1","error":{"code":"INVALID_REQUEST","message":"group balance is 73 credits"}}}`
			if stream {
				c.Data(http.StatusOK, "text/event-stream", []byte("event: response.failed\ndata: "+body+"\n\n"))
				return
			}
			c.Data(http.StatusBadRequest, "application/json", []byte(`{"error":{"code":"INVALID_REQUEST","message":"group balance is 73 credits"}}`))
		})
		assert.NotContains(t, recorder.Body.String(), "73 credits")
		assert.Contains(t, recorder.Body.String(), "UPSTREAM_UNAVAILABLE")
	}
}

func TestMapleFuseHeaderAllowList(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
	recorder := mapleFuseServe(t, "/v1/chat/completions", func(c *gin.Context) {
		for name, value := range map[string]string{
			"Server": "relay-edge", "X-Request-Id": "upstream-id", "X-Client-Request-Id": "c-1", "Set-Cookie": "sid=1",
			"Via": "1.1 relay", "Cf-Ray": "abc", "Msh-Trace": "t", "X-Openai-Processing-Ms": "12",
			"Access-Control-Allow-Origin": "https://relay-a.test", "Retry-After": "3",
			"X-Ratelimit-Remaining-Requests": "9", "Cache-Control": "no-cache",
		} {
			c.Writer.Header().Set(name, value)
		}
		c.Data(http.StatusOK, "application/json", []byte(`{"ok":true}`))
	})
	header := recorder.Header()
	for _, dropped := range []string{"Server", "X-Client-Request-Id", "Set-Cookie", "Via", "Cf-Ray", "Msh-Trace", "X-Openai-Processing-Ms"} {
		assert.Empty(t, header.Get(dropped), dropped)
	}
	assert.Equal(t, "req-fuse", header.Get("X-Request-Id"), "the request id is ours")
	assert.Equal(t, "*", header.Get("Access-Control-Allow-Origin"), "our CORS header wins")
	assert.Equal(t, "3", header.Get("Retry-After"))
	assert.Equal(t, "9", header.Get("X-Ratelimit-Remaining-Requests"))
	assert.Equal(t, "no-cache", header.Get("Cache-Control"))
	assert.Equal(t, `{"ok":true}`, recorder.Body.String())
}

func TestMapleFuseErrorBodies(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
	gzipped := func() []byte {
		var buffer bytes.Buffer
		writer := gzip.NewWriter(&buffer)
		_, _ = writer.Write([]byte(`{"error":"x"}`))
		_ = writer.Close()
		return buffer.Bytes()
	}()
	for _, tc := range []struct {
		name       string
		path       string
		status     int
		encoding   string
		body       []byte
		wantStatus int
		wantPath   string
		wantValue  string
		unchanged  bool
	}{
		{name: "clean caller error preserves its detail", path: "/v1/chat/completions", status: 400, body: []byte(`{"error":{"message":"bad input"}}`), wantStatus: 400, wantPath: "error.message", wantValue: "The request is invalid: bad input (request id: req-fuse)"},
		{name: "denied term in a 401 is replaced in the claude envelope", path: "/v1/messages", status: 401, body: []byte(`{"error":{"message":"key rejected by relay-a.test"}}`),
			wantStatus: 503, wantPath: "error.type", wantValue: "api_error"},
		{name: "ip in a 502 is replaced in the gemini envelope", path: "/v1beta/models/m:generateContent", status: 502, body: []byte(`upstream 203.0.113.5 refused`),
			wantStatus: 502, wantPath: "error.status", wantValue: "INTERNAL"},
		{name: "encoded error body fails closed", path: "/v1/chat/completions", status: 500, encoding: "gzip", body: gzipped,
			wantStatus: 502, wantPath: "error.code", wantValue: "UPSTREAM_ERROR"},
		{name: "oversized error body fails closed", path: "/v1/responses", status: 429, body: bytes.Repeat([]byte("a"), mapleFuseErrorBodyLimit+1),
			wantStatus: 429, wantPath: "error.code", wantValue: "RATE_LIMITED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := mapleFuseServe(t, tc.path, func(c *gin.Context) {
				if tc.encoding != "" {
					c.Header("Content-Encoding", tc.encoding)
				}
				c.Status(tc.status)
				_, _ = c.Writer.Write(tc.body[:len(tc.body)/2])
				assert.True(t, c.Writer.Written())
				_, _ = c.Writer.Write(tc.body[len(tc.body)/2:])
			})
			assert.Equal(t, tc.wantStatus, recorder.Code)
			if tc.unchanged {
				assert.Equal(t, string(tc.body), recorder.Body.String())
				return
			}
			assert.Equal(t, tc.wantValue, gjson.Get(recorder.Body.String(), tc.wantPath).String(), recorder.Body.String())
			assert.Empty(t, recorder.Header().Get("Content-Encoding"))
			assert.NotContains(t, recorder.Body.String(), "relay-a")
			assert.NotContains(t, recorder.Body.String(), "203.0.113.5")
		})
	}
}

func TestMapleFuseStreamFrames(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
	first := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\"}}\n\n"
	recorder := mapleFuseServe(t, "/v1/messages", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.Status(http.StatusOK)
		_, _ = c.Writer.WriteString(": PING\n\n")
		// A frame split over writes, as the SSE helpers write it.
		_, _ = c.Writer.WriteString(first[:20])
		_, _ = c.Writer.WriteString(first[20:])
		c.Writer.Flush()
		n, err := c.Writer.WriteString("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"relay_stream_error\",\"message\":\"stream relay failure: relay-a.test reset\"}}\n\n")
		assert.NoError(t, err)
		assert.Positive(t, n)
		n, err = c.Writer.WriteString("event: message_stop\ndata: {}\n\n")
		assert.NoError(t, err, "writes after the end are swallowed, the handler keeps reading for billing")
		assert.Positive(t, n)
	})
	body := recorder.Body.String()
	require.True(t, strings.HasPrefix(body, ": PING\n\n"+first), body)
	rest := strings.TrimPrefix(body, ": PING\n\n"+first)
	assert.True(t, strings.HasPrefix(rest, "event: error\ndata: "), rest)
	assert.Equal(t, "api_error", gjson.Get(strings.TrimSuffix(strings.TrimPrefix(rest, "event: error\ndata: "), "\n\n"), "error.type").String())
	assert.NotContains(t, body, "relay")
	assert.NotContains(t, body, "message_stop", "the stream ends with the error")
	assert.True(t, recorder.Flushed)
}

func TestMapleFuseTrustedErrorFrameAndSuccessModes(t *testing.T) {
	own := "data: {\"error\":{\"message\":\"Insufficient balance\",\"type\":\"insufficient_quota\",\"param\":null,\"code\":\"INSUFFICIENT_BALANCE\"}}\n\ndata: [DONE]\n\n"
	t.Run("own error frame passes", func(t *testing.T) {
		mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
		recorder := mapleFuseServe(t, "/v1/chat/completions", func(c *gin.Context) {
			c.Header("Content-Type", "text/event-stream")
			c.Set(service.MapleTrustedWriteKey, true)
			_, _ = c.Writer.WriteString(own)
			c.Set(service.MapleTrustedWriteKey, false)
		})
		assert.Equal(t, own, recorder.Body.String())
	})
	success := `{"choices":[{"message":{"content":"served by relay-a.test"}}],"usage":{"prompt_tokens":3}}`
	t.Run("monitor passes success bodies byte for byte", func(t *testing.T) {
		mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
		recorder := mapleFuseServe(t, "/v1/chat/completions", func(c *gin.Context) {
			c.Data(http.StatusOK, "application/json", []byte(success))
		})
		assert.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, success, recorder.Body.String())
	})
	t.Run("block replaces a success body with a denied term", func(t *testing.T) {
		mapleFuseTestSetup(t, system_setting.MapleShieldModeBlock)
		recorder := mapleFuseServe(t, "/v1/chat/completions", func(c *gin.Context) {
			c.Data(http.StatusOK, "application/json", []byte(success))
		})
		assert.Equal(t, http.StatusBadGateway, recorder.Code)
		assert.NotContains(t, recorder.Body.String(), "relay-a")
	})
	t.Run("block keeps a clean success body", func(t *testing.T) {
		mapleFuseTestSetup(t, system_setting.MapleShieldModeBlock)
		recorder := mapleFuseServe(t, "/v1/chat/completions", func(c *gin.Context) {
			c.Data(http.StatusOK, "application/json", []byte(`{"ok":1}`))
		})
		assert.Equal(t, `{"ok":1}`, recorder.Body.String())
	})
}

func TestMapleFuseLeavesOtherRoutesAlone(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(MapleResponseFuse())
	engine.GET("/api/status", RouteTag("api"), func(c *gin.Context) {
		c.Header("Server", "kept")
		c.Status(http.StatusInternalServerError)
		assert.False(t, c.Writer.Written())
		_, _ = c.Writer.WriteString(`{"message":"relay-a.test"}`)
	})
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	assert.Equal(t, http.StatusInternalServerError, recorder.Code)
	assert.Equal(t, "kept", recorder.Header().Get("Server"))
	assert.Equal(t, `{"message":"relay-a.test"}`, recorder.Body.String())
}

// Large events are forwarded whole and unchecked, and the first data byte
// (not a keep-alive comment) marks the response as started so no retry can
// append a second response.
func TestMapleFuseLargeEventsAndResponseStarted(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
	large := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"" + strings.Repeat("x", mapleFuseFrameLimit+10) + " response.failed\"}\n\n"
	var startedAfterPing, startedAfterData bool
	recorder := mapleFuseServe(t, "/v1/responses", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.WriteString(": PING\n\n")
		startedAfterPing = c.GetBool(service.MapleResponseStartedKey)
		for chunk := range slicesChunk(large, 4096) {
			_, _ = c.Writer.WriteString(chunk)
		}
		_, _ = c.Writer.WriteString("data: {\"type\":\"response.completed\"}\n\n")
		startedAfterData = c.GetBool(service.MapleResponseStartedKey)
	})
	assert.Equal(t, ": PING\n\n"+large+"data: {\"type\":\"response.completed\"}\n\n", recorder.Body.String())
	assert.False(t, startedAfterPing)
	assert.True(t, startedAfterData)
}

func slicesChunk(text string, size int) func(func(string) bool) {
	return func(yield func(string) bool) {
		for len(text) > 0 {
			n := min(size, len(text))
			if !yield(text[:n]) {
				return
			}
			text = text[n:]
		}
	}
}

// mapleShieldOff runs a test with the shield disabled, for tests that pin the
// legacy error bodies; TestMapleLocalAbortUsesStableEnvelope covers the
// default.
func mapleShieldOff(t *testing.T) {
	t.Helper()
	setting := system_setting.GetMapleShieldSetting()
	wasEnabled := setting.Enabled
	setting.Enabled = false
	t.Cleanup(func() { setting.Enabled = wasEnabled })
}

// Errors the gateway raises before a channel is chosen (bad key, unknown
// model, unreadable body) leave in the stable envelope too, without the
// legacy error type or Go type names.
func TestMapleLocalAbortUsesStableEnvelope(t *testing.T) {
	mapleFuseTestSetup(t, system_setting.MapleShieldModeMonitor)
	for _, tc := range []struct {
		name       string
		path       string
		status     int
		message    string
		code       types.ErrorCode
		wantStatus int
		wantCode   string
	}{
		{name: "invalid key", path: "/v1/chat/completions", status: http.StatusUnauthorized, message: "Invalid token", wantStatus: http.StatusUnauthorized, wantCode: `"code":"INVALID_API_KEY"`},
		{name: "unknown model", path: "/v1/chat/completions", status: http.StatusNotFound, message: "Model nope is not configured for any group available to this request", code: types.ErrorCodeModelNotFound, wantStatus: http.StatusNotFound, wantCode: `"code":"MODEL_NOT_FOUND"`},
		{name: "wrong field type", path: "/v1/chat/completions", status: http.StatusBadRequest, message: "json: cannot unmarshal string into Go struct field GeneralOpenAIRequest.messages of type []dto.Message", wantStatus: http.StatusBadRequest, wantCode: `"code":"INVALID_REQUEST"`},
		{name: "messages protocol", path: "/v1/messages", status: http.StatusBadRequest, message: "invalid character 'x' looking for beginning of value", wantStatus: http.StatusBadRequest, wantCode: `"type":"invalid_request_error"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := mapleFuseServe(t, tc.path, func(c *gin.Context) {
				c.Request.Header.Set("Authorization", "Bearer sk-test")
				if tc.code != "" {
					abortWithOpenAiMessage(c, tc.status, tc.message, tc.code)
					return
				}
				abortWithOpenAiMessage(c, tc.status, tc.message)
			})
			body := recorder.Body.String()
			assert.Equal(t, tc.wantStatus, recorder.Code)
			assert.Contains(t, body, tc.wantCode)
			assert.Contains(t, body, "request id: req-fuse")
			for _, internal := range []string{"new_api_error", "Go struct", "dto.", "GeneralOpenAIRequest", "cannot unmarshal", "looking for beginning"} {
				assert.NotContains(t, body, internal)
			}
		})
	}
}
