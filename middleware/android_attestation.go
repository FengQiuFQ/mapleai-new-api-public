package middleware

import (
	"errors"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/androidattestation"
	"github.com/gin-gonic/gin"
)

const androidAttestationVerifiedScope = "maple_android_attestation_scope"

func AndroidAttestationBinding(c *gin.Context) androidattestation.Binding {
	return androidattestation.Binding{Host: c.Request.Host, IP: c.ClientIP(), TenantID: service.SubsiteTenantID(c.Request.Context())}
}

// androidAttestationCheck is an alternative admission proof for the same
// protected action, never a replacement for its account credentials.
func androidAttestationCheck(c *gin.Context, scope string) bool {
	token := c.GetHeader(androidattestation.TokenHeader)
	if token == "" {
		return false
	}
	if c.GetString(androidAttestationVerifiedScope) == scope {
		c.Next()
		return true
	}
	conflict := len(c.Request.Header.Values(androidattestation.TokenHeader)) != 1 || len(c.Request.URL.Query()["turnstile"]) > 0
	for _, header := range []string{TurnstileTokenHeader, CapTokenHeader, "X-Captcha-Token", "X-Captcha-Randstr"} {
		if _, present := c.Request.Header[header]; present {
			conflict = true
		}
	}
	if conflict {
		abortHumanCheck(c, "android_attestation", HumanCheckFailed, "Human verification failed, please try again")
		return true
	}
	err := androidattestation.Default.Take(c.Request.Context(), AndroidAttestationBinding(c), scope, token, time.Now())
	if err != nil {
		code, message := HumanCheckFailed, "Human verification failed, please try again"
		if errors.Is(err, androidattestation.ErrUnavailable) {
			code, message = HumanCheckUnavailable, humanCheckUnavailableMessage
		}
		abortHumanCheck(c, "android_attestation", code, message)
		return true
	}
	c.Set(androidAttestationVerifiedScope, scope)
	c.Next()
	return true
}

// AndroidAttestationRateLimit uses separate bounded per-IP buckets, grouping
// IPv6 by /64, without spending login's critical-request allowance.
func AndroidAttestationRateLimit(action string) gin.HandlerFunc {
	if action != "challenge" && action != "verify" {
		panic("unknown attestation rate limit")
	}
	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	return func(c *gin.Context) {
		bucket := capRateLimitBucket(c.ClientIP())
		mark := "MPAA-" + action
		allowed, retryAfter := false, int64(60)
		if common.RedisEnabled {
			var err error
			allowed, _, retryAfter, err = redisFixedWindowTake(c.Request.Context(), redisIPRateLimitKey(mark, bucket), 10, 60, common.RateLimitBan{})
			if err != nil {
				c.AbortWithStatusJSON(503, gin.H{"success": false, "code": HumanCheckUnavailable})
				return
			}
		} else {
			allowed = inMemoryRateLimiter.Request(mark+bucket, 10, 60)
		}
		if !allowed {
			c.Header("Retry-After", strconv.FormatInt(max(retryAfter, 1), 10))
			common.ApiErrorStatus(c, 429, common.NewMessage("Too many requests"), gin.H{"code": "ATTESTATION_RATE_LIMITED"})
			c.Abort()
			return
		}
		c.Next()
	}
}
