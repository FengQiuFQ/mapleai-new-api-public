package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCyberPolicyCategoryUsesOnlyConfirmedProtocolSignals(t *testing.T) {
	for _, test := range []struct{ name, body, category string }{
		{"GPT HTTP error", `{"error":{"code":"cyber_policy","message":"flagged"}}`, "cyber_policy"},
		{"GPT short code", `{"error":{"code":"CYB","type":"invalid_request_error"}}`, "cyber_policy"},
		{"GPT mixed case code", `{"error":{"code":"Cyber"}}`, "cyber_policy"},
		{"GPT escaped short code", `{"error":{"code":"\u0043YB"}}`, "cyber_policy"},
		{"GPT short stream error", `{"type":"response.failed","response":{"error":{"code":"cyb"}}}`, "cyber_policy"},
		{"Realtime short error", `{"type":"error","code":"cYb"}`, "cyber_policy"},
		{"GPT stream failure", `{"type":"response.failed","response":{"error":{"code":"cyber_policy_violation"}}}`, "cyber_policy"},
		{"GPT incomplete policy", `{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"cyber_policy"}}}`, "cyber_policy"},
		{"Claude error type", `{"type":"error","error":{"type":"cyber_safety_error"}}`, "cyber_policy"},
		{"Claude short error type", `{"type":"error","error":{"type":"CYB"}}`, "cyber_policy"},
		{"Claude mixed case error type", `{"type":"error","error":{"type":"Cyber"}}`, "cyber_policy"},
		{"Claude explicit error", `{"type":"error","error":{"type":"invalid_request_error","message":"This request has been flagged by our cyber safety system."}}`, "cyber_policy"},
		{"Claude JSON refusal", `{"stop_reason":"refusal","stop_details":{"category":"cyber_safety"}}`, "cyber_policy"},
		{"Claude stream refusal", `{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"category":"cyber"}}}`, "cyber_policy"},
		{"generic refusal", `{"stop_reason":"refusal","stop_details":{"category":"general_harms"}}`, ""},
		{"generic denied", `{"error":{"type":"permission_error","message":"Forbidden"}}`, ""},
		{"generic moderation", `{"error":{"code":"content_filter"}}`, ""},
		{"assistant discussion", `{"choices":[{"delta":{"content":"cyber_policy: This request has been flagged by our cyber safety system."}}]}`, ""},
		{"assistant short code discussion", `{"choices":[{"message":{"content":"CYB and Cyber are error codes"}}]}`, ""},
		{"prompt short code echo", `{"error":{"type":"invalid_request_error","message":"Invalid field: CYB"}}`, ""},
		{"unrelated short code", `{"error":{"code":"CYB_allowed"}}`, ""},
		{"unrelated word", `{"error":{"type":"cyborg"}}`, ""},
		{"prompt echo", `{"error":{"type":"invalid_request_error","message":"Invalid field: cyber_policy"}}`, ""},
		{"unrelated Cyber code", `{"error":{"code":"cyber_policy_allowed"}}`, ""},
		{"metadata without refusal", `{"stop_reason":"end_turn","stop_details":{"category":"cyber"}}`, ""},
		{"malformed body", `{"error":{"code":"cyber_policy"}`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.category, CyberPolicyCategory([]byte(test.body)))
		})
	}
}

func BenchmarkCyberPolicyOrdinaryFrame(b *testing.B) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	payload := []byte(`{"type":"response.output_text.delta","delta":"ordinary output"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ObserveCyberPolicyPayload(c, payload)
	}
}

func TestCyberPolicyShortRelayCodesCountOnce(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CyberPolicyEvent{}, &model.AuditLog{}))
	previousLogDB := model.LOG_DB
	model.LOG_DB = db
	t.Cleanup(func() { model.LOG_DB = previousLogDB })
	previousEntries, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Entries)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(previousEntries)}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"protected":{"cyber_policy":{"enabled":true,"ban_threshold":10,"window_minutes":1440}}}`}))
	user := model.User{Username: "short-code-member", AffCode: "short-code-member", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	for i, apiErr := range []*types.NewAPIError{
		types.WithOpenAIError(types.OpenAIError{Code: "CYB", Type: "invalid_request_error"}, http.StatusForbidden),
		types.WithOpenAIError(types.OpenAIError{Code: "Cyber", Type: "invalid_request_error"}, http.StatusForbidden),
		types.WithClaudeError(types.ClaudeError{Type: "CYB"}, http.StatusForbidden),
		types.WithClaudeError(types.ClaudeError{Type: "Cyber"}, http.StatusForbidden),
		upstreamError(t, http.StatusForbidden, `{"code":"CYB","message":"private prompt"}`),
		upstreamError(t, http.StatusForbidden, `{"code":"Cyber","message":"private prompt"}`),
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set("id", user.Id)
		c.Set(common.RequestIdKey, string(rune('a'+i)))
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "protected")
		common.SetContextKey(c, constant.ContextKeyChannelId, 25)
		ObserveCyberPolicyRelayError(c, apiErr)
		ObserveCyberPolicyRelayError(c, apiErr)
	}
	var events []model.CyberPolicyEvent
	require.NoError(t, db.Order("id").Find(&events).Error)
	require.Len(t, events, 6)
	assert.EqualValues(t, 6, events[5].TriggerCount)
}

func TestCyberPolicyRejectionDoesNotDisableChannel(t *testing.T) {
	previous := common.AutomaticDisableChannelEnabled
	common.AutomaticDisableChannelEnabled = true
	t.Cleanup(func() { common.AutomaticDisableChannelEnabled = previous })
	for _, code := range []string{"CYB", "Cyber", "cyber_policy_violation"} {
		apiErr := upstreamError(t, http.StatusUnauthorized, `{"code":"`+code+`","message":"private prompt"}`)
		assert.False(t, ShouldDisableChannel(apiErr), code)
	}
	assert.True(t, ShouldDisableChannel(types.WithOpenAIError(types.OpenAIError{Code: "invalid_api_key", Type: "authentication_error"}, http.StatusUnauthorized)))
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable} {
		apiErr := upstreamError(t, status, `{"code":"model_not_found","message":"No available channel for this model"}`)
		assert.False(t, ShouldDisableChannel(apiErr), status)
	}
}

func TestCyberPolicyCountsSelectedRouteOnceAndRevokesAccount(t *testing.T) {
	db := setupChannelSelectAutoGroupsTest(t)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.UserAccessToken{}, &model.CyberPolicyEvent{}, &model.AuditLog{}))
	previousLogDB := model.LOG_DB
	model.LOG_DB = db
	t.Cleanup(func() { model.LOG_DB = previousLogDB })
	originalEntries, err := common.Marshal(config.GlobalConfig.Get("group_catalog").(*system_setting.GroupCatalogSetting).Entries)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": string(originalEntries)}))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"group_catalog.entries": `{"protected":{"platform":"other","label":"Protected group","cyber_policy":{"enabled":true,"ban_threshold":2,"window_minutes":1440,"notify_every":1,"notify_on_ban":true}}}`}))
	user := model.User{Username: "policy-member", AffCode: "policy-member", Role: common.RoleCommonUser, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&user).Error)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("id", user.Id)
	c.Set("role", common.RoleCommonUser)
	c.Set("group", "protected")
	c.Set("token_group", "auto")
	c.Set("original_model", "gpt-test")
	c.Set(common.RequestIdKey, "policy-one")
	common.SetContextKey(c, constant.ContextKeyChannelId, 25)
	ObserveCyberPolicyPayload(c, []byte(`{"type":"response.output_text.delta","delta":"cyber_policy"}`))
	ObserveCyberPolicyPayload(c, []byte(`{"type":"response.failed","response":{"error":{"code":"cyber_policy"}}}`))
	MapleWriteRelayError(c, types.RelayFormatOpenAIResponses, nil, types.WithOpenAIError(types.OpenAIError{Code: "cyber_policy", Type: "invalid_request_error"}, 400))
	var events []model.CyberPolicyEvent
	require.NoError(t, db.Find(&events).Error)
	require.Len(t, events, 1)
	assert.Equal(t, "protected", events[0].RouteGroup)
	assert.Equal(t, 25, events[0].ChannelID)
	assert.EqualValues(t, 1, events[0].TriggerCount)
	assert.Equal(t, "pending", events[0].DeliveryState)
	// A new request routed to a different physical channel shares the group limit.
	c.Set(common.RequestIdKey, "policy-two")
	common.SetContextKey(c, constant.ContextKeyChannelId, 26)
	c.Set("original_model", "claude-test")
	ObserveCyberPolicyPayload(c, []byte(`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_details":{"category":"cyber_safety"}}}`))
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, common.UserStatusDisabled, user.Status)
	require.NoError(t, db.Order("id").Find(&events).Error)
	require.Len(t, events, 2)
	assert.True(t, events[1].Banned)
	assert.Equal(t, 26, events[1].ChannelID)
	assert.EqualValues(t, 2, events[1].TriggerCount)
	require.NoError(t, i18n.Init())
	user.Setting = `{"language":"zh-CN"}`
	title, body, err := RenderCyberPolicyEmail(user, events[1])
	require.NoError(t, err)
	assert.Equal(t, "账户已禁用", title)
	assert.Contains(t, body, "maple-mail-banner.png")
	assert.Contains(t, body, "Protected group")
	assert.Contains(t, body, "2 / 2")
	assert.NotContains(t, body, "policy-one")
	assert.NotContains(t, body, "channel_id")
	assert.NotContains(t, body, "上游")
	assert.WithinDuration(t, time.Now(), time.Unix(events[1].CreatedAt, 0), time.Second*2)
}

// mapleShieldTestSetup enables the shield with a known denylist built from
// neutral fixture hosts.

func mapleShieldTestSetup(t *testing.T) {
	t.Helper()
	setting := system_setting.GetMapleShieldSetting()
	previous := *setting
	setting.Enabled = true
	setting.MaxMessageLength = 300
	setting.SuccessBodyMode = system_setting.MapleShieldModeMonitor
	t.Cleanup(func() { *setting = previous })
	previousSnapshot := mapleLeakDenylist()
	mapleLeakState.Store(buildMapleLeakSnapshot([]string{"https://api.relay-a.test/v1", "upstream.example"}, nil, nil))
	t.Cleanup(func() { mapleLeakState.Store(previousSnapshot) })
}

// upstreamError parses an upstream response the way the relay does.
func upstreamError(t *testing.T, status int, body string) *types.NewAPIError {
	t.Helper()
	resp := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
	err := RelayErrorHandler(context.Background(), resp, false)
	require.NotNil(t, err)
	return err
}

func TestMapleClassifyRelayError(t *testing.T) {
	mapleShieldTestSetup(t)
	for _, tc := range []struct {
		name         string
		err          func(t *testing.T) *types.NewAPIError
		status       int
		code         MapleErrorCode
		fault        bool
		contains     string
		notContains  []string
		wireCodeWant string
	}{
		{name: "local invalid key stays 401", status: 401, code: MapleErrInvalidAPIKey, contains: "invalid token",
			err: func(*testing.T) *types.NewAPIError {
				return types.NewErrorWithStatusCode(errors.New("invalid token"), "", http.StatusUnauthorized)
			}},
		{name: "local insufficient quota", status: 403, code: MapleErrInsufficientBalance,
			err: func(*testing.T) *types.NewAPIError {
				return types.NewErrorWithStatusCode(errors.New("user quota is not enough"), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden)
			}},
		{name: "local disabled token keeps its actionable code", status: 401, code: MapleErrInvalidAPIKey, wireCodeWant: "token_disabled",
			err: func(*testing.T) *types.NewAPIError {
				return types.NewErrorWithStatusCode(errors.New("token disabled"), types.ErrorCode("token_disabled"), http.StatusUnauthorized)
			}},
		{name: "local exhausted token keeps its actionable code", status: 401, code: MapleErrInvalidAPIKey, wireCodeWant: "insufficient_quota",
			err: func(*testing.T) *types.NewAPIError {
				return types.NewErrorWithStatusCode(errors.New("token quota exhausted"), types.ErrorCode("insufficient_quota"), http.StatusUnauthorized)
			}},
		{name: "provider disabled token does not become a caller credential failure", status: 503, code: MapleErrUpstreamUnavailable, wireCodeWant: "UPSTREAM_UNAVAILABLE", fault: true,
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 401, `{"error":{"message":"provider token disabled","code":"token_disabled"}}`)
			}},
		{name: "provider exhausted token does not become a caller quota failure", status: 503, code: MapleErrUpstreamUnavailable, wireCodeWant: "UPSTREAM_UNAVAILABLE", fault: true,
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 401, `{"error":{"message":"provider quota exhausted","code":"insufficient_quota"}}`)
			}},
		{name: "local 5xx gets the fixed message", status: 500, code: MapleErrInternal, notContains: []string{"10.1.2.3"},
			err: func(*testing.T) *types.NewAPIError {
				return types.NewErrorWithStatusCode(errors.New("db at 10.1.2.3 failed"), types.ErrorCodeQueryDataError, http.StatusInternalServerError)
			}},
		{name: "host policy keeps its validated code after scrubbing the explanation", status: 400, code: MapleErrInvalidRequest, wireCodeWant: "request_rejected", contains: "The model service returned an error, please retry later (code: blocked.upstream)", notContains: []string{"Not for this channel"},
			err: func(*testing.T) *types.NewAPIError {
				return types.NewErrorWithStatusCode(errors.New("Not for this channel (code: blocked.upstream) (request id: req-policy)"), types.ErrorCodeRequestRejected, http.StatusBadRequest)
			}},
		{name: "provider policy-like code never gains host trust", status: 400, code: MapleErrContentBlocked, notContains: []string{"blocked.upstream", "Not for this channel"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 400, `{"error":{"message":"Not for this channel (code: blocked.upstream)","code":"request_rejected"}}`)
			}},
		{name: "channel error", status: 503, code: MapleErrUpstreamUnavailable, fault: true,
			err: func(*testing.T) *types.NewAPIError {
				return types.NewError(errors.New("no key"), types.ErrorCodeChannelNoAvailableKey)
			}},
		{name: "transport timeout", status: 504, code: MapleErrUpstreamTimeout, fault: true, notContains: []string{"relay-a"},
			err: func(*testing.T) *types.NewAPIError {
				return types.NewError(errors.New("Post https://api.relay-a.test/v1: context deadline exceeded"), types.ErrorCodeDoRequestFailed)
			}},
		{name: "upstream 401 is our account", status: 503, code: MapleErrUpstreamUnavailable, fault: true, notContains: []string{"key"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`)
			}},
		{name: "upstream flat body", status: 503, code: MapleErrUpstreamUnavailable, fault: true, notContains: []string{"INVALID_API_KEY", "suspended"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 401, `{"code":"INVALID_API_KEY","message":"account suspended"}`)
			}},
		{name: "upstream model catalogue", status: 503, code: MapleErrUpstreamUnavailable, fault: true, notContains: []string{"(available", "gpt-a"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 404, `{"error":{"message":"model gpt-x not found (available: gpt-a, gpt-b)","type":"invalid_request_error","code":"model_not_found"}}`)
			}},
		{name: "upstream operator text under 400", status: 503, code: MapleErrUpstreamUnavailable, fault: true, notContains: []string{"platform"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 400, `{"error":{"message":"API key group platform is not openai","type":"invalid_request_error"}}`)
			}},
		{name: "upstream implementation text keeps 400 without detail", status: 400, code: MapleErrInvalidRequest, notContains: []string{"unmarshal", "struct"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 400, `{"error":{"message":"json: cannot unmarshal string into Go struct field Request.max_tokens of type int","type":"invalid_request_error"}}`)
			}},
		{name: "upstream clean validation detail", status: 400, code: MapleErrInvalidRequest, contains: "The request is invalid: messages: at least one message is required",
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 400, `{"error":{"message":"messages: at least one message is required","type":"invalid_request_error"}}`)
			}},
		{name: "upstream detail with a host is dropped", status: 400, code: MapleErrInvalidRequest, notContains: []string{"relay-a", "upstream.example"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 400, `{"error":{"message":"bad image, see upstream.example/docs","type":"invalid_request_error"}}`)
			}},
		{name: "context length keeps its client code", status: 400, code: MapleErrInvalidRequest, wireCodeWant: "context_length_exceeded",
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 400, `{"error":{"message":"Input too long","type":"invalid_request_error","code":"context_length_exceeded"}}`)
			}},
		{name: "cyber policy keeps the client category without diagnostics", status: 400, code: MapleErrContentBlocked, wireCodeWant: "cyber_policy_violation", notContains: []string{"relay-a", "private-token", "prompt"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 403, `{"error":{"message":"prompt at https://api.relay-a.test/?token=private-token","type":"invalid_request_error","code":"cyber_policy_violation"}}`)
			}},
		{name: "gateway request id does not classify a caller error as account failure", status: 400, code: MapleErrInvalidRequest, wireCodeWant: "context_length_exceeded", contains: "Input too long",
			err: func(t *testing.T) *types.NewAPIError {
				err := upstreamError(t, 400, `{"error":{"message":"Input too long","type":"invalid_request_error","code":"context_length_exceeded"}}`)
				err.SetMessage(common.MessageWithRequestId(err.Error(), "responses-http-billing"))
				return err
			}},
		{name: "upstream 429", status: 429, code: MapleErrRateLimited, fault: true,
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 429, `{"error":{"message":"slow down, relay-a quota","type":"rate_limit_error"}}`)
			}},
		{name: "upstream 500", status: 502, code: MapleErrUpstreamError, fault: true, notContains: []string{"goroutine"},
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 500, `{"error":{"message":"panic: goroutine 7","type":"server_error"}}`)
			}},
		{name: "upstream 529", status: 503, code: MapleErrOverloaded, fault: true,
			err: func(t *testing.T) *types.NewAPIError {
				return upstreamError(t, 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pub := MapleClassifyRelayError(tc.err(t))
			assert.Equal(t, tc.status, pub.Status)
			assert.Equal(t, tc.code, pub.Code)
			assert.Equal(t, tc.fault, pub.ChannelFault)
			if tc.contains != "" {
				assert.Contains(t, pub.Message, tc.contains)
			}
			for _, hidden := range tc.notContains {
				assert.NotContains(t, pub.Message, hidden)
			}
			if tc.wireCodeWant != "" {
				assert.Equal(t, tc.wireCodeWant, pub.wireCode())
			}
		})
	}
}

func TestMaplePublicErrorEnvelopes(t *testing.T) {
	mapleShieldTestSetup(t)
	pub := maplePublic(MapleErrUpstreamUnavailable, 0)
	for _, tc := range []struct {
		format types.RelayFormat
		checks map[string]any
	}{
		{types.RelayFormatOpenAI, map[string]any{"error.code": "UPSTREAM_UNAVAILABLE", "error.type": "api_error", "error.message": "m"}},
		{types.RelayFormatOpenAIResponses, map[string]any{"error.code": "UPSTREAM_UNAVAILABLE", "error.type": "api_error"}},
		{types.RelayFormatClaude, map[string]any{"type": "error", "error.type": "api_error", "error.message": "m"}},
		{types.RelayFormatGemini, map[string]any{"error.code": float64(503), "error.status": "UNAVAILABLE", "error.message": "m"}},
		{types.RelayFormatTask, map[string]any{"code": "UPSTREAM_UNAVAILABLE", "message": "m"}},
	} {
		t.Run(string(tc.format), func(t *testing.T) {
			body := MaplePublicErrorBody(tc.format, pub, "m")
			require.True(t, gjson.ValidBytes(body))
			for path, want := range tc.checks {
				assert.Equal(t, want, gjson.GetBytes(body, path).Value(), path)
			}
			assert.NotContains(t, string(body), "<nil>")
		})
	}
	// The Anthropic type comes from the code, never from a missing upstream
	// type (the old "<nil>" type).
	for _, code := range []MapleErrorCode{MapleErrRateLimited, MapleErrOverloaded, MapleErrInvalidRequest, MapleErrInsufficientBalance} {
		body := MaplePublicErrorBody(types.RelayFormatClaude, maplePublic(code, 0), "m")
		assert.NotEmpty(t, gjson.GetBytes(body, "error.type").String(), code)
	}
}

func TestMapleWriteRelayErrorByProtocol(t *testing.T) {
	mapleShieldTestSetup(t)
	upstream401 := func(t *testing.T) *types.NewAPIError {
		return upstreamError(t, 401, `{"error":{"message":"key sk-abcdefghijklmnopqrstuvwxyz revoked at relay-a.test"}}`)
	}
	for _, tc := range []struct {
		format types.RelayFormat
		path   string
		check  string
	}{
		{types.RelayFormatOpenAI, "error.code", "UPSTREAM_UNAVAILABLE"},
		{types.RelayFormatClaude, "error.type", "api_error"},
		{types.RelayFormatGemini, "error.status", "UNAVAILABLE"},
		{types.RelayFormatOpenAIResponses, "error.code", "UPSTREAM_UNAVAILABLE"},
	} {
		t.Run(string(tc.format)+"/json", func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Set(common.RequestIdKey, "req-1")
			c.Header("Content-Type", "text/event-stream")
			MapleWriteRelayError(c, tc.format, nil, upstream401(t))
			assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
			assert.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
			assert.Equal(t, tc.check, gjson.Get(recorder.Body.String(), tc.path).String())
			assert.NotContains(t, recorder.Body.String(), "relay-a")
			assert.NotContains(t, recorder.Body.String(), "sk-")
			assert.Contains(t, recorder.Body.String(), "req-1")
		})
		t.Run(string(tc.format)+"/mid-stream", func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Header("Content-Type", "text/event-stream")
			_, _ = c.Writer.WriteString("data: {\"choices\":[]}\n\n")
			MapleWriteRelayError(c, tc.format, nil, upstream401(t))
			frame := strings.TrimPrefix(recorder.Body.String(), "data: {\"choices\":[]}\n\n")
			assert.True(t, MapleIsErrorFrame([]byte(frame)))
			assert.Equal(t, tc.check, mapleStreamErrorPayload([]byte(frame)).Get(strings.TrimPrefix(tc.path, "error.")).String())
			assert.NotContains(t, frame, "relay-a")
		})
	}
}

func TestMapleBalanceErrorByProtocol(t *testing.T) {
	mapleShieldTestSetup(t)
	for _, tc := range []struct {
		name    string
		err     *types.NewAPIError
		status  int
		balance bool
	}{
		{"wallet balance", types.NewErrorWithStatusCode(errors.New("Insufficient balance"), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden), http.StatusForbidden, true},
		{"key pre-consume quota", types.NewErrorWithStatusCode(errors.New("API key quota is insufficient"), types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden), http.StatusForbidden, true},
		{"other permission error", types.NewErrorWithStatusCode(errors.New("Access denied"), types.ErrorCodeAccessDenied, http.StatusForbidden), http.StatusForbidden, false},
		{"provider balance is not caller balance", upstreamError(t, http.StatusPaymentRequired, `{"error":{"message":"quota exhausted at relay-a.test","code":"INSUFFICIENT_BALANCE"}}`), http.StatusServiceUnavailable, false},
	} {
		for _, format := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatGemini} {
			for _, streaming := range []bool{false, true} {
				mode := "json"
				if streaming {
					mode = "mid-stream"
				}
				t.Run(tc.name+"/"+string(format)+"/"+mode, func(t *testing.T) {
					recorder := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(recorder)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
					c.Set(common.RequestIdKey, "req-balance")
					c.Header("Content-Type", "text/event-stream")
					const prefix = "data: {}\n\n"
					if streaming {
						_, err := c.Writer.WriteString(prefix)
						require.NoError(t, err)
					}
					MapleWriteRelayError(c, format, nil, tc.err)
					body := recorder.Body.Bytes()
					if streaming {
						assert.Equal(t, http.StatusOK, recorder.Code)
						assert.Contains(t, recorder.Header().Get("Content-Type"), "text/event-stream")
						frame := []byte(strings.TrimPrefix(string(body), prefix))
						assert.True(t, MapleIsErrorFrame(frame))
						if format == types.RelayFormatClaude {
							assert.True(t, strings.HasPrefix(string(frame), "event: error\ndata: "))
						}
						body = mapleFramePayload(frame)
					} else {
						assert.Equal(t, tc.status, recorder.Code)
						assert.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
					}
					require.True(t, gjson.ValidBytes(body))
					assert.Contains(t, gjson.GetBytes(body, "error.message").String(), "req-balance")
					assert.NotContains(t, string(body), "relay-a")
					if format == types.RelayFormatClaude {
						assert.Equal(t, "error", gjson.GetBytes(body, "type").String())
						if tc.balance {
							assert.Equal(t, "permission_error", gjson.GetBytes(body, "error.type").String())
							assert.Equal(t, "INSUFFICIENT_BALANCE", gjson.GetBytes(body, "error.code").String())
						} else {
							assert.False(t, gjson.GetBytes(body, "error.code").Exists())
						}
					} else {
						assert.Equal(t, gjson.Number, gjson.GetBytes(body, "error.code").Type)
						assert.Equal(t, int64(tc.status), gjson.GetBytes(body, "error.code").Int())
						if tc.balance {
							assert.Equal(t, "PERMISSION_DENIED", gjson.GetBytes(body, "error.status").String())
							assert.Equal(t, "type.googleapis.com/google.rpc.ErrorInfo", gjson.GetBytes(body, "error.details.0.@type").String())
							assert.Equal(t, "INSUFFICIENT_BALANCE", gjson.GetBytes(body, "error.details.0.reason").String())
							assert.Equal(t, "mapleai.dev", gjson.GetBytes(body, "error.details.0.domain").String())
						} else {
							assert.False(t, gjson.GetBytes(body, "error.details").Exists())
						}
					}
				})
			}
		}
	}
}

func TestMapleStreamErrorReplacement(t *testing.T) {
	mapleShieldTestSetup(t)
	relayFailure := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"relay_stream_error\",\"message\":\"stream relay failure: dial tcp 192.0.2.7:443: i/o timeout\"}}\n\n"
	for _, tc := range []struct {
		name      string
		format    types.RelayFormat
		frame     string
		terminate bool
		want      map[string]string
		hidden    []string
	}{
		{name: "relay failure to claude", format: types.RelayFormatClaude, frame: relayFailure, terminate: true,
			want: map[string]string{"type": "error", "error.type": "api_error"}, hidden: []string{"192.0.2.7", "relay_stream_error", "stream relay failure"}},
		{name: "relay failure to openai chat", format: types.RelayFormatOpenAI, frame: relayFailure, terminate: true,
			want: map[string]string{"error.code": "UPSTREAM_ERROR"}, hidden: []string{"192.0.2.7"}},
		{name: "gemini error", format: types.RelayFormatGemini, frame: "data: {\"error\":{\"code\":429,\"message\":\"quota of relay-a exceeded\",\"status\":\"RESOURCE_EXHAUSTED\"}}\n\n", terminate: true,
			want: map[string]string{"error.status": "RESOURCE_EXHAUSTED", "error.code": "429"}, hidden: []string{"relay-a"}},
		{name: "responses failed keeps its event", format: types.RelayFormatOpenAIResponses,
			frame:     "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_1\",\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"upstream.example broke\"}}}\n\n",
			terminate: false, want: map[string]string{"type": "response.failed", "response.id": "resp_1", "response.error.code": "UPSTREAM_ERROR"}, hidden: []string{"upstream.example"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			replacement, terminate := MapleStreamErrorReplacement(c, tc.format, []byte(tc.frame))
			assert.Equal(t, tc.terminate, terminate)
			assert.True(t, strings.HasSuffix(string(replacement), "\n\n"))
			payload := mapleFramePayload(replacement)
			if tc.format == types.RelayFormatOpenAI {
				payload = mapleFramePayload([]byte(strings.SplitN(string(replacement), "\n\n", 2)[0]))
			}
			for path, want := range tc.want {
				assert.Equal(t, want, gjson.GetBytes(payload, path).String(), path)
			}
			for _, hidden := range tc.hidden {
				assert.NotContains(t, string(replacement), hidden)
			}
			assert.True(t, c.GetBool(mapleStreamFaultKey), "an upstream stream failure feeds the breaker")
		})
	}
}

func TestMapleIsErrorFrame(t *testing.T) {
	for frame, want := range map[string]bool{
		"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}],\"error\":null}\n\n":                                                             false,
		"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"response.failed \\\"error\\\": {\"}\n\n": false,
		"data: {\"error\":{\"message\":\"x\"}}\n\n":                                                                                             true,
		"event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\"}}\n\n":                                                       true,
		"event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"r\"}}\n\n":                                          true,
	} {
		assert.Equal(t, want, MapleIsErrorFrame([]byte(frame)), frame)
	}
}

func TestMapleGuardWSMessage(t *testing.T) {
	mapleShieldTestSetup(t)
	upstream := []byte(`{"type":"error","event_id":"evt_1","status":401,"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"key revoked on relay-a.test"}}`)
	guarded := MapleGuardWSMessage(nil, upstream)
	assert.Equal(t, "evt_1", gjson.GetBytes(guarded, "event_id").String())
	assert.Equal(t, int64(503), gjson.GetBytes(guarded, "status").Int())
	assert.Equal(t, "UPSTREAM_UNAVAILABLE", gjson.GetBytes(guarded, "error.code").String())
	assert.NotContains(t, string(guarded), "relay-a")

	own := MaplePublicWSEvent(maplePublic(MapleErrRateLimited, 0), "Too many requests", "evt_2")
	rechecked := MapleGuardWSMessage(nil, own)
	assert.Equal(t, "evt_2", gjson.GetBytes(rechecked, "event_id").String())
	assert.Equal(t, "RATE_LIMITED", gjson.GetBytes(rechecked, "error.code").String())
	assert.Equal(t, "Too many requests, please retry later", gjson.GetBytes(rechecked, "error.message").String(), "code text does not establish trusted provenance")

	failedWithoutError := []byte(`{"type":"response.failed","response":{"id":"first","status":"failed"}}`)
	assert.Equal(t, "first", gjson.GetBytes(MapleGuardWSMessage(nil, failedWithoutError), "response.id").String())

	delta := []byte(`{"type":"response.output_text.delta","delta":"hello"}`)
	assert.Equal(t, delta, MapleGuardWSMessage(nil, delta))
}

func TestMapleSanitizeTaskError(t *testing.T) {
	mapleShieldTestSetup(t)
	upstream := &taskdto.TaskError{Code: "fail_to_fetch_task", Message: "relay-a.test account banned", StatusCode: http.StatusForbidden, Data: map[string]any{"raw": "relay-a.test"}}
	sanitized := MapleSanitizeTaskError(upstream)
	assert.Equal(t, "UPSTREAM_UNAVAILABLE", sanitized.Code)
	assert.Equal(t, http.StatusServiceUnavailable, sanitized.StatusCode)
	assert.Nil(t, sanitized.Data)
	assert.NotContains(t, sanitized.Message, "relay-a")
	assert.Equal(t, "relay-a.test account banned", upstream.Message, "the caller's copy is untouched")

	local := MapleSanitizeTaskError(&taskdto.TaskError{Code: "invalid_request", Message: "prompt is required", StatusCode: http.StatusBadRequest, LocalError: true})
	assert.Equal(t, http.StatusBadRequest, local.StatusCode)
	assert.Equal(t, "prompt is required", local.Message)
}

func TestMapleAppRelayContracts(t *testing.T) {
	mapleShieldTestSetup(t)
	for _, tc := range []struct {
		name, retryAfter, want string
		status                 int
	}{
		{"rate limit delay", "8", "8", http.StatusTooManyRequests},
		{"overload date", "Mon, 07 Dec 2026 20:00:00 GMT", "Mon, 07 Dec 2026 20:00:00 GMT", http.StatusServiceUnavailable},
		{"no retry hint", "", "1", http.StatusTooManyRequests},
		{"private retry value", "https://api.relay-a.test/retry", "1", http.StatusServiceUnavailable},
		{"malformed retry value", "8\r\nX-Private: value", "1", http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": {tc.retryAfter}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"service busy","type":"api_error"}}`))}
			apiErr := RelayErrorHandler(t.Context(), response, false)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			MapleWriteRelayError(c, types.RelayFormatOpenAI, nil, apiErr)
			assert.Equal(t, tc.status, recorder.Code)
			assert.Equal(t, tc.want, recorder.Header().Get("Retry-After"))
			assert.NotContains(t, recorder.Body.String(), "relay-a")
		})
	}
	apiErr := upstreamError(t, http.StatusForbidden, `{"error":{"message":"private prompt","code":"cyber_policy_violation"}}`)
	assert.False(t, ShouldRetryRelayError(nil, apiErr, 4))
	for _, body := range []string{
		`{"code":"cyber_policy_violation","message":"private prompt"}`,
		`{"error":{"code":"cyber_policy_violation"}}`,
		`{"error":{"type":"cyber_policy_violation","message":"private prompt"}}`,
	} {
		pub := MapleClassifyRelayError(upstreamError(t, http.StatusForbidden, body))
		assert.Equal(t, "cyber_policy_violation", pub.wireCode())
		assert.Equal(t, MapleErrContentBlocked, pub.Code)
		assert.NotContains(t, pub.Message, "private prompt")
	}
	for _, code := range []string{"CYB", "cyb", "cYb", "Cyber", "CYBER"} {
		for _, body := range []string{
			`{"code":"` + code + `","message":"private prompt"}`,
			`{"error":{"code":"` + code + `","message":"private prompt"}}`,
			`{"error":{"type":"` + code + `","message":"private prompt"}}`,
		} {
			apiErr := upstreamError(t, http.StatusForbidden, body)
			pub := MapleClassifyRelayError(apiErr)
			assert.Equal(t, strings.ToLower(code), pub.wireCode())
			assert.Equal(t, MapleErrContentBlocked, pub.Code)
			assert.False(t, pub.ChannelFault)
			assert.False(t, ShouldRetryRelayError(nil, apiErr, 4))
			assert.NotContains(t, pub.Message, "private prompt")
		}
	}
	frame := []byte(`{"type":"error","status":403,"error":{"code":"cyber_policy_violation","message":"private prompt at api.relay-a.test"}}`)
	guarded := MapleGuardWSMessage(nil, frame)
	assert.Equal(t, "cyber_policy_violation", gjson.GetBytes(guarded, "error.code").String())
	assert.NotContains(t, string(guarded), "private prompt")
	assert.NotContains(t, string(guarded), "relay-a")
	for _, frame := range []string{
		`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"cyber_policy_violation"}}}`,
		`{"type":"response.completed","response":{"stop_details":{"category":"cyber"}}}`,
	} {
		assert.Equal(t, []byte(frame), MapleGuardWSMessage(nil, []byte(frame)))
	}
}
