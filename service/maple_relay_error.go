package service

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// MapleErrorCode is the stable, public code of every error a relay client can
// receive. Clients see only scrubbed caller details and validated actionable
// error codes; account and transport diagnostics stay private.
//
//	Code                  HTTP  When
//	INVALID_API_KEY       401   our token check rejected the key
//	API_KEY_REQUIRED      401   no key was sent
//	ACCESS_DENIED         403   key, IP, group, model or user not allowed
//	INSUFFICIENT_BALANCE  403   the caller's balance or key quota is too low
//	MODEL_NOT_FOUND       404   the model is not configured for the caller
//	MODEL_UNAVAILABLE     503   no channel can serve the model right now
//	INVALID_REQUEST       4xx   caller fault: ours, or upstream 400/404/409/422
//	                            (upstream detail appended only when it is clean)
//	REQUEST_TOO_LARGE     413   request body over the limit (ours or upstream)
//	CONTENT_BLOCKED       400   content policy (our filter or upstream safety)
//	RATE_LIMITED          429   our rate limits, or upstream 429
//	UPSTREAM_UNAVAILABLE  503   our upstream account/config failed: upstream
//	                            401/402/403/407, upstream model_not_found,
//	                            channel:* errors, operator-side messages
//	UPSTREAM_ERROR        502   upstream 5xx/3xx/odd 4xx, error inside a 2xx,
//	                            malformed or empty response, transport failure
//	UPSTREAM_TIMEOUT      504   upstream 408/504/524 or a timed-out request
//	OVERLOADED            503   upstream 503/529/overloaded, or this node overloaded
//	INTERNAL_ERROR        500   any other failure of this gateway
//
// Our own local errors keep their status and (scrubbed) message; only 5xx
// local errors get the fixed message.
type MapleErrorCode string

const (
	MapleErrInvalidAPIKey       MapleErrorCode = "INVALID_API_KEY"
	MapleErrAPIKeyRequired      MapleErrorCode = "API_KEY_REQUIRED"
	MapleErrAccessDenied        MapleErrorCode = "ACCESS_DENIED"
	MapleErrInsufficientBalance MapleErrorCode = "INSUFFICIENT_BALANCE"
	MapleErrModelNotFound       MapleErrorCode = "MODEL_NOT_FOUND"
	MapleErrModelUnavailable    MapleErrorCode = "MODEL_UNAVAILABLE"
	MapleErrInvalidRequest      MapleErrorCode = "INVALID_REQUEST"
	MapleErrRequestTooLarge     MapleErrorCode = "REQUEST_TOO_LARGE"
	MapleErrContentBlocked      MapleErrorCode = "CONTENT_BLOCKED"
	MapleErrRateLimited         MapleErrorCode = "RATE_LIMITED"
	MapleErrUpstreamUnavailable MapleErrorCode = "UPSTREAM_UNAVAILABLE"
	MapleErrUpstreamError       MapleErrorCode = "UPSTREAM_ERROR"
	MapleErrUpstreamTimeout     MapleErrorCode = "UPSTREAM_TIMEOUT"
	MapleErrOverloaded          MapleErrorCode = "OVERLOADED"
	MapleErrInternal            MapleErrorCode = "INTERNAL_ERROR"
)

type mapleErrorSpec struct {
	status        int
	message       string
	openAIType    string
	anthropicType string
}

var mapleErrorCatalog = map[MapleErrorCode]mapleErrorSpec{
	MapleErrInvalidAPIKey:       {http.StatusUnauthorized, "Invalid API key", "authentication_error", "authentication_error"},
	MapleErrAPIKeyRequired:      {http.StatusUnauthorized, "API key is required in the Authorization header (Bearer scheme), x-api-key header, or x-goog-api-key header", "authentication_error", "authentication_error"},
	MapleErrAccessDenied:        {http.StatusForbidden, "Access denied", "permission_error", "permission_error"},
	MapleErrInsufficientBalance: {http.StatusForbidden, "Insufficient balance", "insufficient_quota", "permission_error"},
	MapleErrModelNotFound:       {http.StatusNotFound, "The requested model does not exist or is not available to this key", "invalid_request_error", "not_found_error"},
	MapleErrModelUnavailable:    {http.StatusServiceUnavailable, "The requested model is temporarily unavailable, please retry later", "api_error", "api_error"},
	MapleErrInvalidRequest:      {http.StatusBadRequest, "The request is invalid", "invalid_request_error", "invalid_request_error"},
	MapleErrRequestTooLarge:     {http.StatusRequestEntityTooLarge, "The request is too large", "invalid_request_error", "request_too_large"},
	MapleErrContentBlocked:      {http.StatusBadRequest, "The request was blocked by the content policy", "invalid_request_error", "invalid_request_error"},
	MapleErrRateLimited:         {http.StatusTooManyRequests, "Too many requests, please retry later", "rate_limit_error", "rate_limit_error"},
	MapleErrUpstreamUnavailable: {http.StatusServiceUnavailable, "The service is temporarily unavailable, please retry later", "api_error", "api_error"},
	MapleErrUpstreamError:       {http.StatusBadGateway, "The model service returned an error, please retry later", "api_error", "api_error"},
	MapleErrUpstreamTimeout:     {http.StatusGatewayTimeout, "The model service timed out, please retry later", "api_error", "api_error"},
	MapleErrOverloaded:          {http.StatusServiceUnavailable, "The service is overloaded, please retry later", "api_error", "overloaded_error"},
	MapleErrInternal:            {http.StatusInternalServerError, "Internal server error", "api_error", "api_error"},
}

// MaplePublicError is what a client may learn about a failure.
type MaplePublicError struct {
	Status  int
	Code    MapleErrorCode
	Message string
	// ChannelFault marks a failure the channel circuit breaker counts.
	ChannelFault bool
	// WireCode, when set, replaces Code on the wire: a standard code clients
	// act on (context_length_exceeded triggers compaction in coding agents).
	WireCode string
}

// mapleClientActionCodes are upstream caller-fault codes kept on the wire.
var mapleClientActionCodes = []string{"context_length_exceeded"}

func (p MaplePublicError) wireCode() string {
	if p.WireCode != "" {
		return p.WireCode
	}
	return string(p.Code)
}

func maplePublic(code MapleErrorCode, status int) MaplePublicError {
	spec := mapleErrorCatalog[code]
	if status < 400 || status > 599 {
		status = spec.status
	}
	return MaplePublicError{Status: status, Code: code, Message: spec.message}
}

func mapleChannelFault(code MapleErrorCode) MaplePublicError {
	pub := maplePublic(code, 0)
	pub.ChannelFault = true
	return pub
}

// MapleShieldEnabled reports the switch for optional success-body scanning
// and additional shield policies. Public error projection is always active.
func MapleShieldEnabled() bool {
	return system_setting.GetMapleShieldSetting().Enabled
}

var (
	mapleRequestIDPattern = regexp.MustCompile(`\s*\(request id: [^)]*\)`)
	mapleTimeoutPattern   = regexp.MustCompile(`(?i)timeout|timed out|deadline exceeded`)
	mapleModelGonePattern = regexp.MustCompile(`(?i)model_not_found|\(available:|\bmodel\b[^.\n]{0,120}?(?:not found|not available|does not exist|doesn't exist|is unavailable|no available)|(?:unknown|unsupported|invalid) model\b|no available (?:channel|model)`)
	// mapleOperatorPattern finds the upstream's own account and configuration
	// concepts: such an error is our problem even under a caller-fault status.
	mapleOperatorPattern = regexp.MustCompile(`(?i)api[ _-]?key|\bgroups?\b|\bplatform\b|\bchannels?\b|\baccounts?\b|\bbalance\b|\bquota\b|\bcredits?\b|subscription|insufficient|suspended|\bdisabled\b|organi[sz]ation|billing|token (?:has )?expired|expired token|unauthori[sz]ed|forbidden|permission|rate limit|令牌|余额|额度|渠道|分组|账户|账号|密钥|上游`)
	// mapleImplementationPattern finds implementation details: the detail is
	// dropped, the caller-fault status stays.
	mapleImplementationPattern = regexp.MustCompile(`(?i)json: cannot unmarshal|go struct field|\beof\b|scanner_error|stream relay failure|\brelay\b|\bproxy\b|\bupstream\b|dial tcp|context deadline|deadline exceeded|connection reset|broken pipe|goroutine|\bpanic\b|runtime error|nil pointer|bad response status code|traceback|\bexception\b|\.go:\d+|\.py\b`)
	// Text of Go's JSON decoder and runtime, which names internal types.
	mapleDecoderTextPattern    = regexp.MustCompile(`(?i)json: |go struct field|\bdto\.|invalid character .* (?:looking for|in |after )|unexpected end of json|unexpected eof|runtime error|nil pointer|goroutine|\.go:\d+`)
	mapleContentBlockedPattern = regexp.MustCompile(`(?i)content[_ ]?(?:policy|filter|management)|\bsafety\b|moderation|prompt_blocked|sensitive[_ ]words?|\bblocked\b`)
	mapleAccountTokenPattern   = regexp.MustCompile(`authentication|permission|api_key|apikey|quota|billing|account|unauthori[sz]ed|forbidden|balance|credit|subscription|organization|deactivated|suspended`)
	mapleCyberCodePattern      = regexp.MustCompile(`(?i)^(?:cyb|cyber(?:_[a-z0-9]{1,24}){0,3})$`)
)

// MapleClassifyRelayError maps a relay error to its public form. It needs no
// request: the raw error carries the source, status and upstream text.
func MapleClassifyRelayError(err *types.NewAPIError) MaplePublicError {
	if err == nil {
		return maplePublic(MapleErrInternal, 0)
	}
	status := err.StatusCode
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	switch RelayErrorSource(err) {
	case "channel":
		return mapleChannelFault(MapleErrUpstreamUnavailable)
	case "transport":
		if mapleTimeoutPattern.MatchString(err.Error()) {
			return mapleChannelFault(MapleErrUpstreamTimeout)
		}
		return mapleChannelFault(MapleErrUpstreamError)
	case "local":
		pub := mapleClassifyLocal(err, status)
		switch err.GetErrorCode() {
		case types.ErrorCode("token_disabled"), types.ErrorCode("insufficient_quota"):
			pub.WireCode = string(err.GetErrorCode())
		case types.ErrorCodeRequestRejected, types.ErrorCodeResponseRejected, types.ErrorCodeRequestPluginFailed:
			// These are host-owned actionable codes. Preserve them without
			// letting a plugin's arbitrary diagnostic payload onto the wire.
			pub.WireCode = string(err.GetErrorCode())
			message := strings.TrimSpace(mapleRequestIDPattern.ReplaceAllString(err.Error(), ""))
			if policy := maplePolicyCodeSuffix.FindStringSubmatch(message); len(policy) == 3 {
				pub.Message = MapleScrubMessage(policy[1]) + " (code: " + policy[2] + ")"
			} else {
				pub.Message = MapleScrubMessage(message)
			}
		}
		return pub
	}
	return mapleClassifyUpstream(err, status)
}

// MapleIsChannelFault reports whether a failed attempt counts against the
// channel's circuit.
func MapleIsChannelFault(err *types.NewAPIError) bool {
	return err != nil && MapleClassifyRelayError(err).ChannelFault
}

func mapleClassifyLocal(err *types.NewAPIError, status int) MaplePublicError {
	code := err.GetErrorCode()
	message := err.Error()
	switch {
	case code == types.ErrorCodeInsufficientUserQuota || code == types.ErrorCodePreConsumeTokenQuotaFailed:
		return mapleLocalPublic(MapleErrInsufficientBalance, status, message)
	case code == types.ErrorCodeAccessDenied:
		return mapleLocalPublic(MapleErrAccessDenied, status, message)
	case code == types.ErrorCodeGetChannelFailed:
		return maplePublic(MapleErrModelUnavailable, 0)
	case code == types.ErrorCodeModelNotFound && status == http.StatusNotFound:
		return mapleLocalPublic(MapleErrModelNotFound, status, message)
	case code == types.ErrorCodeModelNotFound:
		return mapleLocalPublic(MapleErrModelUnavailable, http.StatusServiceUnavailable, message)
	case code == types.ErrorCodeSensitiveWordsDetected || code == types.ErrorCodePromptBlocked || strings.HasPrefix(string(code), "violation_fee"):
		return mapleLocalPublic(MapleErrContentBlocked, status, message)
	}
	switch {
	case status == http.StatusUnauthorized:
		return mapleLocalPublic(MapleErrInvalidAPIKey, status, message)
	case status == http.StatusForbidden:
		return mapleLocalPublic(MapleErrAccessDenied, status, message)
	case status == http.StatusRequestEntityTooLarge:
		return mapleLocalPublic(MapleErrRequestTooLarge, status, message)
	case status == http.StatusTooManyRequests:
		return mapleLocalPublic(MapleErrRateLimited, status, message)
	case status >= 400 && status < 500:
		return mapleLocalPublic(MapleErrInvalidRequest, status, message)
	case status == http.StatusServiceUnavailable:
		return maplePublic(MapleErrOverloaded, status)
	}
	return maplePublic(MapleErrInternal, status)
}

// mapleLocalPublic keeps our own message of a 4xx error after scrubbing it;
// a 5xx gets the fixed message so no internal detail leaves.
func mapleLocalPublic(code MapleErrorCode, status int, message string) MaplePublicError {
	pub := maplePublic(code, status)
	if pub.Status >= 500 && code != MapleErrModelUnavailable {
		return pub
	}
	message = strings.TrimSpace(mapleRequestIDPattern.ReplaceAllString(message, ""))
	if message == "" {
		return pub
	}
	if mapleDecoderTextPattern.MatchString(message) {
		// The body could not be decoded: say so without Go type names.
		if code == MapleErrInvalidRequest {
			pub.Message = "The request body is not valid JSON or a field has the wrong type"
		}
		return pub
	}
	snapshot := mapleLeakDenylist()
	masked := snapshot.maskGeneric(message)
	if snapshot.findDenied([]byte(masked)) {
		return pub
	}
	pub.Message = mapleTruncate(masked, 2000)
	return pub
}

func mapleClassifyUpstream(err *types.NewAPIError, status int) MaplePublicError {
	// Preserve the machine-readable policy category, never the provider's
	// explanation or arbitrary error fields.
	for _, code := range strings.Fields(mapleUpstreamTokens(err)) {
		if mapleCyberCodePattern.MatchString(code) {
			if _, leak := MapleDetectLeak([]byte(code), true); !leak {
				pub := maplePublic(MapleErrContentBlocked, 0)
				pub.WireCode = code
				return pub
			}
		}
	}
	// The gateway may already have appended its own request id. Words in
	// that identifier are not upstream account or configuration evidence.
	text := strings.TrimSpace(mapleRequestIDPattern.ReplaceAllString(err.Error(), ""))
	tokens := mapleUpstreamTokens(err)
	switch {
	case status == http.StatusUnauthorized || status == http.StatusPaymentRequired ||
		status == http.StatusForbidden || status == http.StatusProxyAuthRequired:
		return mapleChannelFault(MapleErrUpstreamUnavailable)
	case mapleAccountTokenPattern.MatchString(tokens):
		return mapleChannelFault(MapleErrUpstreamUnavailable)
	case status < 500 && mapleModelGonePattern.MatchString(tokens+" "+text):
		// The gateway validated the model against its own catalogue, so an
		// upstream that does not know it means our channel mapping is wrong.
		return mapleChannelFault(MapleErrUpstreamUnavailable)
	case status == http.StatusTooManyRequests || strings.Contains(tokens, "rate_limit"):
		return mapleChannelFault(MapleErrRateLimited)
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout || status == 524 || strings.Contains(tokens, "timeout"):
		return mapleChannelFault(MapleErrUpstreamTimeout)
	case status == http.StatusServiceUnavailable || status == 529 || strings.Contains(tokens, "overloaded"):
		return mapleChannelFault(MapleErrOverloaded)
	case status >= 500 || status < 400:
		return mapleChannelFault(MapleErrUpstreamError)
	case status == http.StatusUnavailableForLegalReasons || mapleContentBlockedPattern.MatchString(tokens+" "+text):
		return maplePublic(MapleErrContentBlocked, 0)
	case mapleOperatorPattern.MatchString(text):
		// The upstream complains about its own key, group, platform or
		// account: our configuration is wrong. Counted by the breaker like the
		// status-based cases (see the handoff for the echo caveat).
		return mapleChannelFault(MapleErrUpstreamUnavailable)
	}
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		code := MapleErrInvalidRequest
		if status == http.StatusRequestEntityTooLarge {
			code = MapleErrRequestTooLarge
		}
		pub := maplePublic(code, status)
		for _, actionCode := range mapleClientActionCodes {
			if strings.Contains(tokens, actionCode) {
				pub.WireCode = actionCode
			}
		}
		// A message the shield rendered before (a re-checked event) keeps
		// its detail without a second prefix.
		detail, ok := mapleCallerDetail(strings.TrimPrefix(text, pub.Message+": "))
		if !ok && status == http.StatusNotFound {
			// A bare upstream 404 on a create endpoint means our route or
			// mapping is wrong, not the caller's request.
			return mapleChannelFault(MapleErrUpstreamUnavailable)
		}
		if ok {
			pub.Message = pub.Message + ": " + detail
		}
		return pub
	}
	return mapleChannelFault(MapleErrUpstreamError)
}

func mapleUpstreamTokens(err *types.NewAPIError) string {
	parts := []string{string(err.GetErrorCode()), string(err.GetErrorType())}
	switch relayErr := err.RelayError.(type) {
	case types.OpenAIError:
		parts = append(parts, relayErr.Type)
		if relayErr.Code != nil {
			parts = append(parts, fmt.Sprint(relayErr.Code))
		}
	case types.ClaudeError:
		parts = append(parts, relayErr.Type)
	}
	return strings.ToLower(strings.Join(parts, " "))
}

// mapleCallerDetail returns the part of an upstream validation message a
// caller may see: no request id of another gateway, no implementation or
// account detail, no URL, host, IP, e-mail or secret, no denied term, and at
// most MaxMessageLength characters. When in doubt it returns false.
func mapleCallerDetail(text string) (string, bool) {
	text = strings.TrimSpace(mapleRequestIDPattern.ReplaceAllString(text, ""))
	if text == "" || mapleImplementationPattern.MatchString(text) || mapleOperatorPattern.MatchString(text) {
		return "", false
	}
	snapshot := mapleLeakDenylist()
	masked := snapshot.maskGeneric(text)
	if strings.Trim(masked, "*. :") == "" || snapshot.findDenied([]byte(masked)) {
		return "", false
	}
	limit := system_setting.GetMapleShieldSetting().MaxMessageLength
	if limit <= 0 {
		limit = 300
	}
	return mapleTruncate(masked, limit), true
}

func mapleTruncate(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit]) + "…"
}

var maplePolicyCodeSuffix = regexp.MustCompile(`(?s)^(.*) \(code: ([a-z0-9_.-]{1,64})\)$`)

// MapleScrubMessage cleans a free-form failure text before a user sees it
// (task and Midjourney failure reasons, Midjourney descriptions). It returns
// the fixed upstream-error message when the text names an upstream account,
// an implementation detail or a denied term.
func MapleScrubMessage(text string) string {
	if strings.TrimSpace(text) == "" {
		return text
	}
	fallback := mapleErrorCatalog[MapleErrUpstreamError].message
	cleaned := strings.TrimSpace(mapleRequestIDPattern.ReplaceAllString(text, ""))
	if mapleOperatorPattern.MatchString(cleaned) || mapleImplementationPattern.MatchString(cleaned) {
		return fallback
	}
	snapshot := mapleLeakDenylist()
	masked := snapshot.maskGeneric(cleaned)
	if snapshot.findDenied([]byte(masked)) {
		return fallback
	}
	return masked
}

// MapleProtocolFromRequest infers the client protocol of a request from its
// path, for writers that do not know the relay format.
func MapleProtocolFromRequest(c *gin.Context) types.RelayFormat {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return types.RelayFormatOpenAI
	}
	path := c.Request.URL.Path
	switch {
	case strings.HasPrefix(path, "/v1/messages"):
		return types.RelayFormatClaude
	case strings.HasPrefix(path, "/v1beta/openai"):
		return types.RelayFormatOpenAI
	case strings.HasPrefix(path, "/v1beta/"):
		return types.RelayFormatGemini
	case c.Request.Method == http.MethodPost && (strings.HasPrefix(path, "/v1/models/") || strings.HasPrefix(path, "/v1/engines/")):
		return types.RelayFormatGemini
	case strings.HasPrefix(path, "/v1/responses"):
		return types.RelayFormatOpenAIResponses
	case strings.HasPrefix(path, "/mj/") || strings.Contains(path, "/mj/"):
		return types.RelayFormatMjProxy
	case strings.HasPrefix(path, "/v1/tasks") || strings.HasPrefix(path, "/v1/video/generations"):
		return types.RelayFormatTask
	}
	return types.RelayFormatOpenAI
}

func mapleGeminiStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "ABORTED"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case http.StatusNotImplemented:
		return "UNIMPLEMENTED"
	case http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	case http.StatusGatewayTimeout, http.StatusRequestTimeout:
		return "DEADLINE_EXCEEDED"
	}
	if status >= 400 && status < 500 {
		return "FAILED_PRECONDITION"
	}
	return "INTERNAL"
}

func (p MaplePublicError) anthropicType() string {
	if p.Code == MapleErrInvalidRequest && p.Status == http.StatusNotFound {
		return "not_found_error"
	}
	return mapleErrorCatalog[p.Code].anthropicType
}

type mapleOpenAIErrorObject struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    string  `json:"code"`
}

func (p MaplePublicError) openAIObject(message string) mapleOpenAIErrorObject {
	return mapleOpenAIErrorObject{Message: message, Type: mapleErrorCatalog[p.Code].openAIType, Code: p.wireCode()}
}

func mapleMarshal(value any) []byte {
	data, err := common.Marshal(value)
	if err != nil {
		return []byte(`{"error":{"message":"Internal server error","type":"api_error","param":null,"code":"INTERNAL_ERROR"}}`)
	}
	return data
}

// MaplePublicErrorBody renders the non-stream error body of a protocol.
func MaplePublicErrorBody(format types.RelayFormat, pub MaplePublicError, message string) []byte {
	switch format {
	case types.RelayFormatClaude:
		errorBody := map[string]any{"type": pub.anthropicType(), "message": message}
		if pub.Code == MapleErrInsufficientBalance {
			errorBody["code"] = pub.wireCode()
		}
		return mapleMarshal(map[string]any{"type": "error", "error": errorBody})
	case types.RelayFormatGemini:
		errorBody := map[string]any{"code": pub.Status, "message": message, "status": mapleGeminiStatus(pub.Status)}
		if pub.Code == MapleErrInsufficientBalance {
			errorBody["details"] = []map[string]any{{
				"@type":  "type.googleapis.com/google.rpc.ErrorInfo",
				"reason": pub.wireCode(),
				"domain": "mapleai.dev",
			}}
		}
		return mapleMarshal(map[string]any{"error": errorBody})
	case types.RelayFormatTask:
		return mapleMarshal(map[string]any{"code": pub.wireCode(), "message": message, "data": nil})
	case types.RelayFormatMjProxy:
		mjCode := constant.MjRequestError
		if pub.Status >= 500 {
			mjCode = constant.MjErrorUnknown
		}
		return mapleMarshal(map[string]any{"code": mjCode, "description": message, "type": pub.wireCode()})
	}
	return mapleMarshal(map[string]any{"error": pub.openAIObject(message)})
}

// MaplePublicStreamFrame renders the mid-stream error frame of a protocol;
// OpenAI chat streams also get their terminating [DONE].
func MaplePublicStreamFrame(format types.RelayFormat, pub MaplePublicError, message string) []byte {
	var frame bytes.Buffer
	switch format {
	case types.RelayFormatClaude:
		frame.WriteString("event: error\ndata: ")
		frame.Write(MaplePublicErrorBody(format, pub, message))
		frame.WriteString("\n\n")
	case types.RelayFormatGemini:
		frame.WriteString("data: ")
		frame.Write(MaplePublicErrorBody(format, pub, message))
		frame.WriteString("\n\n")
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		frame.WriteString("event: error\ndata: ")
		frame.Write(mapleMarshal(map[string]any{"type": "error", "code": pub.wireCode(), "message": message, "param": nil}))
		frame.WriteString("\n\n")
	default:
		frame.WriteString("data: ")
		frame.Write(MaplePublicErrorBody(types.RelayFormatOpenAI, pub, message))
		frame.WriteString("\n\ndata: [DONE]\n\n")
	}
	return frame.Bytes()
}

// MaplePublicWSEvent renders a WebSocket error event, valid for Realtime and
// Responses WebSocket clients.
func MaplePublicWSEvent(pub MaplePublicError, message, eventID string) []byte {
	event := map[string]any{"type": "error", "status": pub.Status, "error": pub.openAIObject(message)}
	if eventID != "" {
		event["event_id"] = eventID
	}
	return mapleMarshal(event)
}

// MapleResponsesWSError returns the sanitized error object and status of a
// Responses WebSocket error payload.
func MapleResponsesWSError(err *types.NewAPIError, requestID string) (types.OpenAIError, int) {
	pub := MapleClassifyRelayError(err)
	message := pub.Message
	if requestID != "" {
		message = common.MessageWithRequestId(message, requestID)
	}
	return types.OpenAIError{Message: message, Type: mapleErrorCatalog[pub.Code].openAIType, Code: pub.wireCode()}, pub.Status
}

func mapleRequestID(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(common.RequestIdKey)
}

func mapleWithRequestID(c *gin.Context, message string) string {
	if id := mapleRequestID(c); id != "" {
		return common.MessageWithRequestId(message, id)
	}
	return message
}

// MapleWriteRelayError answers a failed relay request in the client's own
// protocol: a JSON error body, a mid-stream error frame when the stream has
// started, or a WebSocket error event. The raw error was logged by the
// caller; nothing of it reaches the client except a clean caller-fault detail.
func MapleWriteRelayError(c *gin.Context, format types.RelayFormat, ws *websocket.Conn, err *types.NewAPIError) {
	ObserveCyberPolicyRelayError(c, err)
	pub := MapleClassifyRelayError(err)
	message := mapleWithRequestID(c, pub.Message)
	if !c.Writer.Written() && (pub.Status == http.StatusTooManyRequests || pub.Status == http.StatusServiceUnavailable) && c.Writer.Header().Get("Retry-After") == "" {
		retryAfter := "1"
		if err != nil && MapleUpstreamHeaderValuesAllowed("Retry-After", []string{err.RetryAfter}) {
			retryAfter = err.RetryAfter
		}
		c.Header("Retry-After", retryAfter)
	}
	if format == types.RelayFormatOpenAIRealtime {
		if ws != nil {
			_ = ws.WriteMessage(websocket.TextMessage, MaplePublicWSEvent(pub, message, "evt_"+mapleRequestID(c)))
		}
		return
	}
	if c.Writer.Written() && strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream") {
		status, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
		if status == nil {
			status = relaycommon.NewStreamStatus()
			common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
		}
		status.MarkFailed(string(err.GetErrorCode()), string(err.GetErrorType()), err.StatusCode)
		c.Set(MapleTrustedWriteKey, true)
		mapleWriteFrame(c, MaplePublicStreamFrame(format, pub, message))
		c.Set(MapleTrustedWriteKey, false)
		return
	}
	// An event stream that failed before its first byte answers with JSON;
	// c.Data alone would keep the event-stream content type.
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Set(MapleTrustedWriteKey, true)
	c.Data(pub.Status, "application/json; charset=utf-8", MaplePublicErrorBody(format, pub, message))
}

func mapleWriteFrame(c *gin.Context, frame []byte) {
	if c.Request != nil && c.Request.Context().Err() != nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	if _, err := c.Writer.Write(frame); err == nil {
		c.Writer.Flush()
	}
}

// MapleWriteLocalError answers a gateway error in the request's protocol.
func MapleWriteLocalError(c *gin.Context, status int, message string, code string) bool {
	if c.Writer.Written() {
		// A body already started (a panic mid-stream): appending JSON would
		// only corrupt it.
		return true
	}
	apiErr := types.NewErrorWithStatusCode(errors.New(message), types.ErrorCode(code), status)
	pub := MapleClassifyRelayError(apiErr)
	if status == http.StatusUnauthorized && !mapleRequestHasCredential(c) {
		pub = maplePublic(MapleErrAPIKeyRequired, status)
	}
	c.Header("Content-Type", "application/json; charset=utf-8")
	c.Set(MapleTrustedWriteKey, true)
	c.Data(pub.Status, "application/json; charset=utf-8", MaplePublicErrorBody(MapleProtocolFromRequest(c), pub, mapleWithRequestID(c, pub.Message)))
	return true
}

func mapleRequestHasCredential(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	header := c.Request.Header
	authorization := strings.TrimSpace(header.Get("Authorization"))
	if lower := strings.ToLower(authorization); strings.HasPrefix(lower, "bearer") {
		authorization = strings.TrimSpace(authorization[len("bearer"):])
	}
	return authorization != "" || header.Get("x-api-key") != "" || header.Get("x-goog-api-key") != "" ||
		header.Get("mj-api-secret") != "" || c.Query("key") != "" ||
		strings.Contains(header.Get("Sec-WebSocket-Protocol"), "openai-insecure-api-key.")
}

// MapleSanitizeTaskError returns the public copy of a task error. Local
// errors keep their status and scrubbed message; upstream ones are
// classified like relay errors.
func MapleSanitizeTaskError(taskErr *taskdto.TaskError) *taskdto.TaskError {
	if taskErr == nil {
		return taskErr
	}
	message := taskErr.Message
	if message == "" && taskErr.Error != nil {
		message = taskErr.Error.Error()
	}
	var pub MaplePublicError
	if taskErr.LocalError {
		pub = MapleClassifyRelayError(types.NewErrorWithStatusCode(errors.New(message), types.ErrorCode(taskErr.Code), taskErr.StatusCode))
	} else {
		pub = MapleClassifyRelayError(types.NewOpenAIError(errors.New(message), types.ErrorCode(taskErr.Code), taskErr.StatusCode))
	}
	sanitized := *taskErr
	sanitized.Data = nil
	sanitized.Error = nil
	sanitized.Code = pub.wireCode()
	sanitized.Message = pub.Message
	sanitized.StatusCode = pub.Status
	return &sanitized
}

// MapleProjectUserTask removes channel and upstream details from a task a
// non-admin reads. Failed tasks expose no raw result snapshot. Successful
// media results retain their retrieval URLs.
func MapleProjectUserTask(task *taskdto.TaskDto) {
	if task == nil {
		return
	}
	task.ChannelId = 0
	task.FailReason = MapleScrubMessage(task.FailReason)
	if task.Status == string(model.TaskStatusFailure) {
		task.FailReason = MapleFuseReplacement(http.StatusBadGateway).Message
		task.Data = nil
		task.Properties = nil
		task.ResultURL = ""
		task.AdminInfo = nil
		task.RootInfo = nil
		return
	}
	if task.ResultURL != "" && !strings.HasPrefix(task.ResultURL, "http://") && !strings.HasPrefix(task.ResultURL, "https://") && !strings.HasPrefix(task.ResultURL, "/") {
		task.ResultURL = MapleScrubMessage(task.ResultURL)
	}
}

// MapleProjectUserMidjourney is MapleProjectUserTask for Midjourney rows.
func MapleProjectUserMidjourney(task *model.Midjourney) {
	if task == nil {
		return
	}
	task.ChannelId = 0
	task.FailReason = MapleScrubMessage(task.FailReason)
}

// mapleProjectErrorLog keeps the raw error of an error log row in admin-only
// fields and stores the public classification users read instead; the row's
// content stays raw for administrators (see model.mapleProjectUserLog).
func mapleProjectErrorLog(err *types.NewAPIError, other *model.LogOther, rawContent string) {
	pub := MapleClassifyRelayError(err)
	other.SetAdmin("upstream_error", rawContent)
	other.SetAdmin("raw_error_type", err.GetErrorType())
	other.SetAdmin("raw_error_code", err.GetErrorCode())
	other.SetAdmin("raw_status_code", err.StatusCode)
	other.SetPublic("error_type", mapleErrorCatalog[pub.Code].openAIType)
	other.SetPublic("error_code", pub.Code)
	other.SetPublic("status_code", pub.Status)
	other.SetPublic(model.MapleLogPublicErrorKey, fmt.Sprintf("%s: %s", pub.Code, pub.Message))
}

// mapleStreamErrorsToAdmin keeps the raw stream end error and the upstream
// error texts of a consume log for administrators only.
func mapleStreamErrorsToAdmin(streamInfo map[string]any, other *model.LogOther) {
	adminInfo := map[string]any{}
	for _, key := range []string{"end_error", "errors"} {
		if value, ok := streamInfo[key]; ok {
			adminInfo[key] = value
			delete(streamInfo, key)
		}
	}
	if len(adminInfo) > 0 {
		other.SetAdmin("stream_status", adminInfo)
	}
}

var mapleFuseHitCount atomic.Int64

// MapleFuseHitCount is the number of leaks the shield found since start.
func MapleFuseHitCount() int64 {
	return mapleFuseHitCount.Load()
}

const mapleFuseLoggedKey = "maple_shield_fuse_logged"

// MapleRecordLeak counts a finding and logs it once per request with the rule
// that fired, never the matched text.
func MapleRecordLeak(c *gin.Context, where, rule string, blocked bool) {
	mapleFuseHitCount.Add(1)
	if c != nil {
		if _, logged := c.Get(mapleFuseLoggedKey); logged {
			return
		}
		c.Set(mapleFuseLoggedKey, true)
	}
	action := "monitor"
	if blocked {
		action = "block"
	}
	path := ""
	if c != nil && c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	if c != nil {
		logger.LogWarn(c, common.LogText("maple shield: upstream trace in %s rule=%s action=%s path=%s", where, rule, action, path))
		return
	}
	common.SysLog(common.LogText("maple shield: upstream trace in %s rule=%s action=%s", where, rule, action))
}

func mapleSuccessMode() string {
	if !MapleShieldEnabled() {
		return system_setting.MapleShieldModeOff
	}
	switch mode := system_setting.GetMapleShieldSetting().SuccessBodyMode; mode {
	case system_setting.MapleShieldModeBlock, system_setting.MapleShieldModeOff:
		return mode
	}
	return system_setting.MapleShieldModeMonitor
}

var (
	mapleErrorFramePattern = regexp.MustCompile(`"error"\s*:\s*[\{\["]|"type"\s*:\s*"error"|(?m)^event:\s*error\b|response\.failed`)
	mapleErrorEventPattern = regexp.MustCompile(`(?m)^event:\s*error\b`)
)

// mapleIsErrorFrame reports an SSE frame or WebSocket event that carries an
// error: an error event, a failed response, or a non-null "error" field. The
// event type decides, so model output that merely mentions an error (an
// escaped string inside a delta) never counts.
func mapleIsErrorFrame(frame []byte) bool {
	if !bytes.Contains(frame, []byte("error")) && !bytes.Contains(frame, []byte("failed")) {
		return false
	}
	if !mapleErrorFramePattern.Match(frame) {
		return false
	}
	if mapleErrorEventPattern.Match(frame) {
		return true
	}
	payload := mapleFramePayload(frame)
	if !gjson.ValidBytes(payload) {
		return true
	}
	root := gjson.ParseBytes(payload)
	switch root.Get("type").String() {
	case "error", "response.failed", "response.error":
		return true
	}
	errObj := root.Get("error")
	return errObj.Exists() && errObj.Type != gjson.Null
}

// mapleFramePayload returns the JSON of an SSE frame (its data lines) or of a
// WebSocket message (the message itself).
func mapleFramePayload(frame []byte) []byte {
	if bytes.HasPrefix(bytes.TrimSpace(frame), []byte("{")) {
		return frame
	}
	var payload []byte
	for line := range bytes.SplitSeq(frame, []byte("\n")) {
		if data, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("data:")); ok {
			payload = append(payload, bytes.TrimSpace(data)...)
		}
	}
	return payload
}

// MapleSuccessBodyMode returns the effective fuse mode for 2xx bodies and
// ordinary stream frames.
func MapleSuccessBodyMode() string {
	return mapleSuccessMode()
}

// MapleIsErrorFrame reports an SSE frame or WebSocket event carrying an error.
func MapleIsErrorFrame(frame []byte) bool {
	return mapleIsErrorFrame(frame)
}

// MapleTrustedWriteKey marks, in the gin context, a write of an error the
// shield itself rendered, so the response fuse does not re-render it.
const MapleTrustedWriteKey = "maple_shield_trusted_write"

const mapleStreamFaultKey = "maple_shield_stream_upstream_fault"

// MapleResponseStartedKey marks, in the gin context, that the response fuse
// sent the client response data (keep-alive comments do not count). A retry
// after that would append a second response, so DecideRelayRetry stops.
const MapleResponseStartedKey = "maple_shield_response_started"

// mapleStreamErrorPayload extracts the error object of an upstream error
// frame or event: {"error":{...}}, a top-level {"type":"error",...}, or the
// error of a failed response.
func mapleStreamErrorPayload(frame []byte) gjson.Result {
	root := gjson.ParseBytes(mapleFramePayload(frame))
	if errObj := root.Get("error"); errObj.IsObject() {
		return errObj
	}
	if errObj := root.Get("response.error"); errObj.IsObject() {
		return errObj
	}
	return root
}

// MapleClassifyStreamError classifies an error an upstream wrote into a
// stream or socket after the response started. Without an HTTP status the
// numeric code of the error (Gemini) is used, else 400 for validation or
// content errors and 502 for everything else.
func MapleClassifyStreamError(frame []byte) MaplePublicError {
	errObj := mapleStreamErrorPayload(frame)
	message := errObj.Get("message").String()
	errType := errObj.Get("type").String()
	code := errObj.Get("code")
	tokens := strings.ToLower(errType + " " + code.String() + " " + errObj.Get("status").String())
	status := http.StatusBadGateway
	outerStatus := int(gjson.GetBytes(mapleFramePayload(frame), "status").Int())
	switch {
	case code.Type == gjson.Number && code.Int() >= 400 && code.Int() <= 599:
		status = int(code.Int())
	case outerStatus >= 400 && outerStatus <= 599:
		status = outerStatus
	case strings.Contains(tokens, "invalid_request") || strings.Contains(tokens, "invalid_argument") || mapleContentBlockedPattern.MatchString(tokens):
		status = http.StatusBadRequest
	}
	apiErr := types.WithOpenAIError(types.OpenAIError{Message: message, Type: errType, Code: code.String()}, status)
	return mapleClassifyUpstream(apiErr, status)
}

// MapleStreamErrorReplacement returns what replaces an upstream error frame
// and whether the stream ends with it, and remembers a channel fault for the
// circuit breaker. A Responses lifecycle event (response.failed) keeps its
// event line, ids and usage with a sanitized error object and the stream
// goes on; any other error frame becomes the client protocol's own error
// frame and ends the stream.
func MapleStreamErrorReplacement(c *gin.Context, format types.RelayFormat, frame []byte) ([]byte, bool) {
	var payload []byte
	for line := range bytes.SplitSeq(bytes.TrimRight(frame, "\r\n"), []byte("\n")) {
		if data, ok := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("data:")); ok {
			payload = append(payload, bytes.TrimSpace(data)...)
			continue
		}
	}
	if strings.HasPrefix(gjson.GetBytes(payload, "type").String(), "response.") {
		rewritten, pub := mapleRewriteErrorEvent(c, payload)
		if pub.ChannelFault && c != nil {
			c.Set(mapleStreamFaultKey, true)
		}
		// Event fields are provider-controlled too; never forward comments,
		// retry values or diagnostic ids from an error frame.
		return []byte("event: " + gjson.GetBytes(rewritten, "type").String() + "\ndata: " + string(rewritten) + "\n\n"), false
	}
	pub := MapleClassifyStreamError(frame)
	if pub.ChannelFault && c != nil {
		c.Set(mapleStreamFaultKey, true)
	}
	return MaplePublicStreamFrame(format, pub, mapleWithRequestID(c, pub.Message)), true
}

// mapleRewriteErrorEvent projects an error event onto its protocol envelope.
func mapleRewriteErrorEvent(c *gin.Context, event []byte) ([]byte, MaplePublicError) {
	root := gjson.ParseBytes(event)
	pub := MapleClassifyStreamError(event)
	errObj := mapleStreamErrorPayload(event)
	// This path receives provider bytes. Matching a host-owned code does
	// not give the provider the local-error message policy. Host writers use
	// MapleTrustedWriteKey at the actual write boundary instead.
	object := pub.openAIObject(mapleWithRequestID(c, pub.Message))
	var publicError any = object
	if eventID := errObj.Get("event_id").String(); mapleErrorCorrelationID(eventID) {
		publicError = map[string]any{"message": object.Message, "type": object.Type, "code": object.Code, "param": object.Param, "event_id": eventID}
	}
	// Rebuild the protocol envelope. Replacing only the error member leaves
	// raw bodies, headers and nested causes in arbitrary sibling members.
	result := map[string]any{"type": "error", "status": pub.Status, "error": publicError}
	for _, key := range []string{"event_id", "stream_id", "response_id"} {
		if id := root.Get(key).String(); mapleErrorCorrelationID(id) {
			result[key] = id
		}
	}
	if root.Get("type").String() == "response.failed" {
		response := map[string]any{"status": "failed", "error": object}
		if id := root.Get("response.id").String(); mapleErrorCorrelationID(id) {
			response["id"] = id
		}
		usage := map[string]any{}
		for _, key := range []string{"input_tokens", "output_tokens", "total_tokens"} {
			if value := root.Get("response.usage." + key); value.Type == gjson.Number && value.Float() >= 0 {
				usage[key] = value.Value()
			}
		}
		for _, category := range []struct{ name, key string }{{"input_tokens_details", "cached_tokens"}, {"output_tokens_details", "reasoning_tokens"}} {
			if value := root.Get("response.usage." + category.name + "." + category.key); value.Type == gjson.Number && value.Float() >= 0 {
				usage[category.name] = map[string]any{category.key: value.Value()}
			}
		}
		if len(usage) > 0 {
			response["usage"] = usage
		}
		result["type"], result["response"] = "response.failed", response
		delete(result, "error")
		delete(result, "status")
		if value := root.Get("sequence_number"); value.Type == gjson.Number && value.Float() >= 0 {
			result["sequence_number"] = value.Value()
		}
	}
	return mapleMarshal(result), pub
}

func mapleErrorCorrelationID(id string) bool {
	if id == "" || len(id) > 256 {
		return false
	}
	for _, char := range id {
		if char != '_' && char != '-' && (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') {
			return false
		}
	}
	_, leak := MapleDetectLeak([]byte(id), true)
	return !leak
}

// MapleFuseReplacement is the public error that replaces a non-2xx body in
// which the fuse found an upstream trace. The body is presumed upstream text,
// so an auth status means our upstream account, not the caller.
func MapleFuseReplacement(status int) MaplePublicError {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusPaymentRequired || status == http.StatusForbidden ||
		status == http.StatusProxyAuthRequired || status == http.StatusNotFound:
		return maplePublic(MapleErrUpstreamUnavailable, 0)
	case status == http.StatusTooManyRequests:
		return maplePublic(MapleErrRateLimited, 0)
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout || status == 524:
		return maplePublic(MapleErrUpstreamTimeout, 0)
	case status == http.StatusServiceUnavailable || status == 529:
		return maplePublic(MapleErrOverloaded, 0)
	case status == http.StatusRequestEntityTooLarge:
		return maplePublic(MapleErrRequestTooLarge, status)
	case status >= 400 && status < 500:
		return maplePublic(MapleErrInvalidRequest, status)
	}
	return maplePublic(MapleErrUpstreamError, 0)
}

// MapleSanitizeErrorBody projects an untrusted failed HTTP response onto the
// client protocol. Unknown members never become public diagnostics.
func MapleSanitizeErrorBody(c *gin.Context, format types.RelayFormat, status int, body []byte) (int, []byte) {
	root := gjson.ParseBytes(body)
	object := root.Get("error")
	if !object.IsObject() {
		object = root
	}
	code, message := object.Get("code").String(), object.Get("message").String()
	pub := MapleClassifyRelayError(types.WithOpenAIError(types.OpenAIError{Message: message, Type: object.Get("type").String(), Code: code}, status))
	return pub.Status, MaplePublicErrorBody(format, pub, mapleWithRequestID(c, pub.Message))
}

// MapleWithRequestID appends this request's id to a public message.
func MapleWithRequestID(c *gin.Context, message string) string {
	return mapleWithRequestID(c, message)
}

// MapleGuardWSMessage checks one upstream-originated, client-bound WebSocket
// message (Realtime, Responses WebSocket). An upstream error event keeps its
// shape and correlation ids but gets a sanitized error object; an error
// object the shield already rendered only gets the leak detectors. Other
// events get the denylist and follow SuccessBodyMode.
func MapleGuardWSMessage(c *gin.Context, message []byte) []byte {
	if len(message) == 0 {
		return message
	}
	ObserveCyberPolicyPayload(c, message)
	if mapleIsErrorFrame(message) {
		rewritten, _ := mapleRewriteErrorEvent(c, message)
		return rewritten
	}
	mode := mapleSuccessMode()
	if mode == system_setting.MapleShieldModeOff {
		return message
	}
	rule, hit := MapleDetectLeak(message, false)
	if !hit {
		return message
	}
	block := mode == system_setting.MapleShieldModeBlock
	MapleRecordLeak(c, "websocket", rule, block)
	if !block {
		return message
	}
	pub := maplePublic(MapleErrUpstreamError, 0)
	return MaplePublicWSEvent(pub, mapleWithRequestID(c, pub.Message), "")
}

// mapleUpstreamPassHeaders are the upstream response headers a client may
// receive: content description, caching, media ranges, the Codex turn-state
// headers and Retry-After. Everything else (server, request ids, cookies,
// proxies, CDN, vendor usage and security headers) stays upstream.
var mapleUpstreamPassHeaders = map[string]struct{}{
	"Content-Type": {}, "Content-Encoding": {}, "Content-Disposition": {}, "Content-Language": {},
	"Content-Range": {}, "Accept-Ranges": {}, "Etag": {}, "Last-Modified": {}, "Cache-Control": {},
	"Expires": {}, "Retry-After": {}, "X-Codex-Turn-State": {}, "X-Reasoning-Included": {},
}

var mapleRateLimitHeaders = map[string]struct{}{
	"X-Ratelimit-Limit-Requests": {}, "X-Ratelimit-Limit-Tokens": {}, "X-Ratelimit-Remaining-Requests": {},
	"X-Ratelimit-Remaining-Tokens": {}, "X-Ratelimit-Reset-Requests": {}, "X-Ratelimit-Reset-Tokens": {},
}

// MapleUpstreamHeaderAllowed reports whether an upstream response header may
// be copied to the client.
func MapleUpstreamHeaderAllowed(name string) bool {
	name = http.CanonicalHeaderKey(name)
	if _, ok := mapleUpstreamPassHeaders[name]; ok {
		return true
	}
	if _, ok := mapleRateLimitHeaders[name]; ok {
		return system_setting.GetMapleShieldSetting().ForwardRateLimitHeaders
	}
	return false
}

// MapleUpstreamHeaderValuesAllowed also validates provider-controlled header
// values before copying them. Retry metadata keeps its protocol grammar.
func MapleUpstreamHeaderValuesAllowed(name string, values []string) bool {
	if !MapleUpstreamHeaderAllowed(name) || len(values) == 0 {
		return false
	}
	name = http.CanonicalHeaderKey(name)
	for _, value := range values {
		if _, leak := MapleDetectLeak([]byte(value), true); leak {
			return false
		}
		if name == "Retry-After" {
			if seconds, err := strconv.ParseUint(value, 10, 32); err == nil && seconds <= 86400*365 {
				continue
			}
			if _, err := http.ParseTime(value); err != nil {
				return false
			}
		}
		if _, limited := mapleRateLimitHeaders[name]; limited {
			if len(value) > 64 || strings.Trim(value, "0123456789.msuhd ") != "" {
				return false
			}
		}
	}
	return true
}

// mapleOwnResponseHeaders are headers only this gateway may set. The fuse
// restores the value they had before the handler ran, so an upstream copy
// cannot overwrite them.
var mapleOwnResponseHeaders = map[string]struct{}{
	"Vary": {}, "X-Request-Id": {}, "X-Oneapi-Request-Id": {}, "X-New-Api-Version": {}, "X-New-Api-Other-Ratios": {},
	"X-Mapleai-Version": {}, "X-Mapleai-Other-Ratios": {},
	"Content-Security-Policy": {}, "Content-Security-Policy-Report-Only": {}, "Permissions-Policy": {},
	"Referrer-Policy": {}, "X-Content-Type-Options": {}, "X-Frame-Options": {}, "Strict-Transport-Security": {},
	"Cross-Origin-Opener-Policy": {}, "Cross-Origin-Resource-Policy": {}, "Cross-Origin-Embedder-Policy": {},
	"Specific_channel_version": {}, "Pragma": {}, "Location": {}, "Connection": {}, "Transfer-Encoding": {},
	"X-Accel-Buffering": {}, "Content-Length": {},
}

// MapleOwnResponseHeader reports a header the gateway itself sets on relay
// responses (CORS, request id, security headers, streaming framing).
func MapleOwnResponseHeader(name string) bool {
	name = http.CanonicalHeaderKey(name)
	if strings.HasPrefix(name, "Access-Control-") {
		return true
	}
	_, ok := mapleOwnResponseHeaders[name]
	return ok
}
