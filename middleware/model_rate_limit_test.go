package middleware

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelRedisRateLimitUsesUTCRegardlessOfLocalTimezone(t *testing.T) {
	redisServer, redisClient := useRateLimitMiniRedis(t)
	previousLocation := time.Local
	time.Local = time.FixedZone("test-utc-plus-eight", 8*60*60)
	t.Cleanup(func() { time.Local = previousLocation })

	ctx := context.Background()
	recordKey := "rateLimit:model-utc-record"
	reservation, err := reserveRedisModelSuccess(ctx, redisClient, recordKey, 2, 60)
	require.NoError(t, err)
	require.NotNil(t, reservation)
	reservation.Complete(true)
	recorded, err := redisClient.LIndex(ctx, recordKey, 0).Result()
	require.NoError(t, err)
	recordedAt, err := time.Parse(modelRateLimitTimeFormat, recorded)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now().UTC(), recordedAt, 2*time.Second)

	checkKey := "rateLimit:model-utc-check"
	withinWindow := time.Now().UTC().Add(-30 * time.Second).Format(modelRateLimitTimeFormat)
	_, err = redisServer.Push(checkKey, withinWindow, withinWindow)
	require.NoError(t, err)
	reservation, err = reserveRedisModelSuccess(ctx, redisClient, checkKey, 2, 60)
	require.NoError(t, err)
	assert.Nil(t, reservation, "an existing UTC timestamp inside the window must remain limited on a non-UTC host")
}

var modelRateLimitTestUsers atomic.Int64

func TestModelRateLimitStreamFailuresDoNotConsumeSuccessLimit(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, backend := range []string{"memory", "redis"} {
		for _, totalLimit := range []int{0, 2} {
			t.Run(fmt.Sprintf("%s/total=%d", backend, totalLimit), func(t *testing.T) {
				subject := strconv.Itoa(7200000 + int(modelRateLimitTestUsers.Add(1)))
				handler := memoryRateLimitHandler(subject, 60, totalLimit, 1)
				if backend == "redis" {
					useRateLimitMiniRedis(t)
					handler = redisRateLimitHandler(subject, 60, totalLimit, 1)
				}
				router := gin.New()
				router.GET("/:outcome", handler, func(c *gin.Context) {
					status := relaycommon.NewStreamStatus()
					if c.Param("outcome") == "failed" {
						status.MarkFailed("server_error", "", 0)
					} else {
						status.MarkCompleted()
					}
					common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
					c.Status(http.StatusOK)
				})
				assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/failed", "127.0.0.1:1000").Code)
				if totalLimit > 0 {
					assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/failed", "127.0.0.1:1000").Code)
				} else {
					assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
				}
				assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
			})
		}
	}
}

func TestModelRateLimitReservesConcurrentSuccessAdmission(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			subject := strconv.Itoa(7200000 + int(modelRateLimitTestUsers.Add(1)))
			limiter := memoryRateLimitHandler(subject, 60, 0, 1)
			if backend == "redis" {
				useRateLimitMiniRedis(t)
				limiter = redisRateLimitHandler(subject, 60, 0, 1)
			}
			entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan int, 1)
			router := gin.New()
			router.GET("/:outcome", limiter, func(c *gin.Context) {
				if c.Param("outcome") == "failed" {
					close(entered)
					<-release
					status := relaycommon.NewStreamStatus()
					status.MarkFailed("server_error", "", 0)
					common.SetContextKey(c, constant.ContextKeyResponseStreamStatus, status)
				}
				c.Status(http.StatusOK)
			})
			go func() { finished <- performRateLimitRequest(router, "/failed", "127.0.0.1:1000").Code }()
			<-entered
			secondStatus := performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code
			close(release)
			assert.Equal(t, http.StatusOK, <-finished)
			assert.Equal(t, http.StatusTooManyRequests, secondStatus)
			assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
			assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
		})
	}
}

func TestModelRedisSuccessReservationLifecycle(t *testing.T) {
	redisServer, client := useRateLimitMiniRedis(t)
	otherClient := redis.NewClient(client.Options())
	t.Cleanup(func() { require.NoError(t, otherClient.Close()) })
	ctx := context.Background()
	key := "rateLimit:MRRLS:lifecycle"

	first, err := reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	require.NotNil(t, first)
	blocked, err := reserveRedisModelSuccess(ctx, otherClient, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "another instance must see the in-flight admission")
	first.Complete(false)
	first.Complete(true)

	second, err := reserveRedisModelSuccess(ctx, otherClient, key, 1, 60)
	require.NoError(t, err)
	require.NotNil(t, second, "a failed request must release its slot exactly once")
	second.Complete(true)
	second.Complete(false)
	blocked, err = reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "replaying completion must not refund successful use")

	require.NoError(t, client.Del(ctx, key).Err())
	legacy := time.Now().UTC().Add(-2 * time.Minute).Format(modelRateLimitTimeFormat)
	require.NoError(t, client.LPush(ctx, key, legacy).Err())
	fresh, err := reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	require.NotNil(t, fresh, "expired legacy successes must not consume the new window")
	t.Cleanup(func() { fresh.Complete(false) })

	redisServer.SetTime(time.Now().Add(modelSuccessReservationLease + time.Second))
	reclaimed, err := reserveRedisModelSuccess(ctx, otherClient, key, 1, 60)
	require.NoError(t, err)
	require.NotNil(t, reclaimed, "a terminated process must not strand its lease")
	fresh.Complete(true)
	blocked, err = reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "late completion must not release another request's lease")
	reclaimed.Complete(false)
}

func TestModelRedisSuccessReservationRenewsLongStreams(t *testing.T) {
	server, client := useRateLimitMiniRedis(t)
	now := time.Now()
	server.SetTime(now)
	ctx := context.Background()
	key := "rateLimit:MRRLS:long-stream"
	reservation, err := reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	require.NotNil(t, reservation)
	t.Cleanup(func() { reservation.Complete(false) })
	server.SetTime(now.Add(modelSuccessReservationLease / 2))
	renewed, err := renewModelSuccessScript.Run(ctx, client, []string{key + ":pending"}, reservation.id, modelSuccessReservationLease.Milliseconds()).Int()
	require.NoError(t, err)
	require.Equal(t, 1, renewed)
	server.SetTime(now.Add(modelSuccessReservationLease + time.Second))
	blocked, err := reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "a renewed active stream must remain admitted across its window")
	reservation.Complete(true)
	blocked, err = reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "stream completion converts its lease to one success")
}

func TestModelRedisSuccessReservationFailsClosed(t *testing.T) {
	require.NoError(t, i18n.Init())
	_, client := useRateLimitMiniRedis(t)
	require.NoError(t, client.Close())
	router := gin.New()
	router.GET("/", redisRateLimitHandler("redis-unavailable", 60, 0, 1), func(c *gin.Context) {
		t.Error("business handler must not run when shared admission fails")
	})
	assert.Equal(t, http.StatusInternalServerError, performRateLimitRequest(router, "/", "127.0.0.1:1000").Code)
}

func TestModelRedisSuccessReservationReleasesAbortedRequests(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, outcome := range []string{"cancelled", "panic"} {
		t.Run(outcome, func(t *testing.T) {
			useRateLimitMiniRedis(t)
			router := gin.New()
			router.Use(gin.RecoveryWithWriter(io.Discard))
			router.GET("/:outcome", redisRateLimitHandler("aborted-"+outcome, 60, 0, 1), func(c *gin.Context) {
				switch c.Param("outcome") {
				case "cancelled":
					ctx, cancel := context.WithCancel(c.Request.Context())
					c.Request = c.Request.WithContext(ctx)
					cancel()
					c.Status(http.StatusServiceUnavailable)
				case "panic":
					panic("handler failed")
				default:
					c.Status(http.StatusOK)
				}
			})
			status := http.StatusServiceUnavailable
			if outcome == "panic" {
				status = http.StatusInternalServerError
			}
			assert.Equal(t, status, performRateLimitRequest(router, "/"+outcome, "127.0.0.1:1000").Code)
			assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
			assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code)
		})
	}
}

// The memory limiter answers like the Redis limiter: an OpenAI error body
// naming the limit that was reached, not an empty 429.
func TestModelMemoryRateLimitRejectionsReturnOpenAIError(t *testing.T) {
	mapleShieldOff(t)
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name                     string
		totalLimit, successLimit int
		messageKey               string
	}{
		{name: "total", totalLimit: 1, messageKey: i18n.MsgRateLimitTotalReached},
		{name: "success", successLimit: 1, messageKey: i18n.MsgRateLimitReached},
	} {
		t.Run(tc.name, func(t *testing.T) {
			subject := strconv.Itoa(7200000 + int(modelRateLimitTestUsers.Add(1)))
			router := gin.New()
			router.GET("/", func(c *gin.Context) {
				c.Set(common.RequestIdKey, "req-limited")
			}, memoryRateLimitHandler(subject, 60, tc.totalLimit, tc.successLimit), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
			require.Equal(t, http.StatusOK, performRateLimitRequest(router, "/", "127.0.0.1:1000").Code)

			resp := performRateLimitRequest(router, "/", "127.0.0.1:1000")
			assert.Equal(t, http.StatusTooManyRequests, resp.Code)
			message := i18n.Translate("", tc.messageKey, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": 1})
			want, err := common.Marshal(gin.H{"error": gin.H{
				"message": common.MessageWithRequestId(message, "req-limited"),
				"type":    "rate_limit_error",
				"code":    "RATE_LIMITED",
				"param":   nil,
			}})
			require.NoError(t, err)
			assert.JSONEq(t, string(want), resp.Body.String())
		})
	}
}

// A group with its own limit counts each user's requests on its own; groups
// without one keep sharing the user's global limit.
func TestModelRateLimitCountsConfiguredGroupsSeparately(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousEnabled, previousMinutes := setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes
	previousTotal, previousSuccess := setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount
	previousGroups, previousRedisEnabled := setting.ModelRequestRateLimitGroup, common.RedisEnabled
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = previousEnabled, previousMinutes
		setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = previousTotal, previousSuccess
		setting.ModelRequestRateLimitGroup, common.RedisEnabled = previousGroups, previousRedisEnabled
	})
	setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = true, 1
	common.RedisEnabled = false

	// Groups a and b have their own limits; c and d have none and share the global one.
	steps := []struct {
		group string
		want  int
	}{
		{"a", http.StatusOK}, {"a", http.StatusTooManyRequests},
		{"b", http.StatusOK}, {"b", http.StatusTooManyRequests},
		{"c", http.StatusOK}, {"d", http.StatusTooManyRequests},
	}
	// The Redis token bucket binds to the first Redis client it sees and another
	// test already drives it, so the total limit runs on the memory backend only.
	for _, tc := range []struct {
		backend, limit string
		counts         [2]int // [total, success] for groups a and b and for the global limit
	}{
		{"memory", "success", [2]int{0, 1}},
		{"redis", "success", [2]int{0, 1}},
		{"memory", "total", [2]int{1, 1000}},
	} {
		t.Run(tc.backend+"/"+tc.limit, func(t *testing.T) {
			if tc.backend == "redis" {
				useRateLimitMiniRedis(t)
			}
			setting.ModelRequestRateLimitCount, setting.ModelRequestRateLimitSuccessCount = tc.counts[0], tc.counts[1]
			setting.ModelRequestRateLimitGroup = map[string][2]int{"a": tc.counts, "b": tc.counts}
			userID := 7200000 + int(modelRateLimitTestUsers.Add(1))
			router := gin.New()
			router.GET("/:group", func(c *gin.Context) {
				c.Set("id", userID)
				common.SetContextKey(c, constant.ContextKeyTokenGroup, c.Param("group"))
			}, ModelRequestRateLimit(), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})

			for _, step := range steps {
				assert.Equal(t, step.want, performRateLimitRequest(router, "/"+step.group, "127.0.0.1:1000").Code, "group %s", step.group)
			}
		})
	}
}
