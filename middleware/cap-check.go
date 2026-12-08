package middleware

import (
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/humancheck"

	"github.com/gin-gonic/gin"
)

// Stable codes of a protected route whose human verification did not pass.
// The "verifier" field of the response names the failing check.
const (
	HumanCheckRequired    = "HUMAN_CHECK_REQUIRED"
	HumanCheckFailed      = "HUMAN_CHECK_FAILED"
	HumanCheckUnavailable = "HUMAN_CHECK_UNAVAILABLE"
)

// CapTokenHeader carries the Cap verification token, which keeps it out of
// URLs and access logs.
const CapTokenHeader = "X-Cap-Token"

const humanCheckUnavailableMessage = "Human verification is temporarily unavailable, please try again later"

// abortHumanCheck answers in the web console envelope with HTTP 200, as the
// Turnstile check always has, plus a stable code for clients.
func abortHumanCheck(c *gin.Context, verifier, code, messageKey string) {
	common.ApiErrorStatus(c, http.StatusOK, common.NewMessage(messageKey), gin.H{"code": code, "verifier": verifier})
	c.Abort()
}

// CapCheck requires a Cap verification token solved for scope while Turnstile
// is disabled. Enabling both stored options still runs one challenge only.
func CapCheck(scope string) gin.HandlerFunc {
	return capCheck(humancheck.DefaultCap(), scope)
}

func capCheck(verifier *humancheck.Cap, scope string) gin.HandlerFunc {
	if !humancheck.IsCapScope(scope) {
		panic("unknown Cap scope: " + scope)
	}
	return func(c *gin.Context) {
		if c.GetString(androidAttestationVerifiedScope) == scope {
			c.Next()
			return
		}
		configuration, err := service.ResolveHumanVerification(c.Request.Context())
		if err != nil {
			abortHumanCheck(c, "cap", HumanCheckUnavailable, humanCheckUnavailableMessage)
			return
		}
		if !configuration.CapEnabled {
			c.Next()
			return
		}
		token := c.GetHeader(CapTokenHeader)
		if token == "" {
			abortHumanCheck(c, "cap", HumanCheckRequired, "Please complete the human verification")
			return
		}
		err = verifier.Take(c.Request.Context(), scope, token, time.Now())
		switch {
		case err == nil:
			c.Next()
		case errors.Is(err, humancheck.ErrCapUnavailable):
			logger.LogError(c.Request.Context(), common.LogText("cap verification unavailable (scope=%s): %v", scope, err))
			abortHumanCheck(c, "cap", HumanCheckUnavailable, humanCheckUnavailableMessage)
		default:
			logger.LogWarn(c.Request.Context(), common.LogText("cap verification failed (scope=%s, ip=%s): %v", scope, c.ClientIP(), err))
			abortHumanCheck(c, "cap", HumanCheckFailed, "Human verification failed, please try again")
		}
	}
}

// CapEndpointPolicy applies the trusted tenant's selected provider before the
// shared challenge handler runs. It never enables a disabled Cap endpoint.
func CapEndpointPolicy() gin.HandlerFunc {
	return func(c *gin.Context) {
		configuration, err := service.ResolveHumanVerification(c.Request.Context())
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "Verification is temporarily unavailable"})
			return
		}
		if !configuration.CapEnabled {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"success": false, "error": "Not found"})
			return
		}
		c.Set("cap_request_enabled", true)
		c.Next()
	}
}

type capRateLimit struct {
	num      int
	duration int64
	mark     string
}

// Cap endpoints have their own per-IP buckets so that challenge prefetches and
// refreshes do not use up the shared critical bucket of the login routes. A
// page view costs one challenge plus at most six idle refreshes.
var capRateLimits = map[string]capRateLimit{
	"challenge": {num: 60, duration: 60, mark: "MPCC"},
	"redeem":    {num: 20, duration: 60, mark: "MPCR"},
}

// CapRateLimit limits the "challenge" or "redeem" Cap endpoint per client IP
// (IPv6 per /64). Rejections are JSON, because the widget parses every
// response as JSON.
func CapRateLimit(action string) gin.HandlerFunc {
	limit, ok := capRateLimits[action]
	if !ok {
		panic("unknown Cap rate limit: " + action)
	}
	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	return func(c *gin.Context) {
		bucket := capRateLimitBucket(c.ClientIP())
		allowed, retryAfter := true, limit.duration
		if common.RedisEnabled {
			var err error
			allowed, _, retryAfter, err = redisFixedWindowTake(c.Request.Context(), redisIPRateLimitKey(limit.mark, bucket), limit.num, limit.duration, common.RateLimitBan{})
			if err != nil {
				logger.LogError(c.Request.Context(), common.LogText("rate limit check failed (mark=%s): %v", limit.mark, err))
				c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "Verification is temporarily unavailable"})
				return
			}
		} else {
			allowed = inMemoryRateLimiter.Request(limit.mark+bucket, limit.num, limit.duration)
		}
		if !allowed {
			c.Header("Retry-After", strconv.FormatInt(max(retryAfter, 1), 10))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"success": false, "error": "Too many requests"})
			return
		}
		c.Next()
	}
}

// capRateLimitBucket groups IPv6 clients by /64, the smallest block a single
// subscriber usually controls, so address rotation inside it does not reset
// the limit.
func capRateLimitBucket(clientIP string) string {
	addr, err := netip.ParseAddr(clientIP)
	if err != nil || addr.Unmap().Is4() {
		return clientIP
	}
	prefix, err := addr.Prefix(64)
	if err != nil {
		return clientIP
	}
	return prefix.String()
}
