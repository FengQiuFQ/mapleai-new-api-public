package middleware

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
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

func TestModelRedisRateLimitUsesRedisClockAndLegacyUTC(t *testing.T) {
	redisServer, redisClient := useRateLimitMiniRedis(t)
	now := time.Date(2024, 3, 1, 0, 0, 0, 123000000, time.UTC)
	redisServer.SetTime(now)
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
	recordedAt, err := strconv.ParseInt(recorded, 10, 64)
	require.NoError(t, err)
	assert.Equal(t, now.UnixMilli(), recordedAt, "shared history uses Redis time, even when the node clock differs")

	checkKey := "rateLimit:model-utc-check"
	withinWindow := now.Add(-30 * time.Second).Format(modelRateLimitTimeFormat)
	_, err = redisServer.Push(checkKey, withinWindow, withinWindow)
	require.NoError(t, err)
	reservation, err = reserveRedisModelSuccess(ctx, redisClient, checkKey, 2, 60)
	require.NoError(t, err)
	assert.Nil(t, reservation, "an existing UTC timestamp inside the window must remain limited on a non-UTC host")

	multiDayKey := "rateLimit:model-multi-day"
	_, err = redisServer.Push(multiDayKey, now.Add(-36*time.Hour).Format(modelRateLimitTimeFormat))
	require.NoError(t, err)
	reservation, err = reserveRedisModelSuccess(ctx, redisClient, multiDayKey, 1, int64((48 * time.Hour).Seconds()))
	require.NoError(t, err)
	assert.Nil(t, reservation, "configured windows longer than one day retain their complete history")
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
			var releaseOnce sync.Once
			releaseWorker := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releaseWorker)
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
			select {
			case <-entered:
			case status := <-finished:
				t.Fatalf("first request returned HTTP %d before entering the relay", status)
			case <-time.After(2 * time.Second):
				t.Fatal("first request did not enter the relay")
			}
			secondStatus := performRateLimitRequest(router, "/completed", "127.0.0.1:1000").Code
			releaseWorker()
			select {
			case status := <-finished:
				assert.Equal(t, http.StatusOK, status)
			case <-time.After(2 * time.Second):
				t.Fatal("first request did not finish after release")
			}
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
	_, err = client.ZScore(ctx, reclaimed.pendingKey, reclaimed.id).Result()
	require.NoError(t, err, "late completion preserves the replacement request's exact lease")
	assert.EqualValues(t, 1, client.LLen(ctx, key).Val(), "a completed success is recorded even after lease expiry")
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
	_, err = renewModelSuccessScript.Load(ctx, client).Result()
	require.NoError(t, err)
	renewed := make(chan struct{}, 1)
	client.AddHook(&modelRateLimitRedisHook{after: func(_ context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "evalsha" && cmd.Args()[1] == renewModelSuccessScript.Hash() && cmd.Err() == nil {
			select {
			case renewed <- struct{}{}:
			default:
			}
		}
		return nil
	}})
	server.SetTime(now.Add(modelSuccessReservationLease / 2))
	select {
	case <-renewed:
	case <-time.After(25 * time.Second):
		t.Fatal("production renewal worker did not renew the active stream")
	}
	server.SetTime(now.Add(modelSuccessReservationLease + time.Second))
	blocked, err := reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "a renewed active stream must remain admitted across its window")
	reservation.Complete(true)
	blocked, err = reserveRedisModelSuccess(ctx, client, key, 1, 60)
	require.NoError(t, err)
	assert.Nil(t, blocked, "stream completion converts its lease to one success")
}

type modelRateLimitRedisHook struct {
	before func(context.Context, redis.Cmder) error
	after  func(context.Context, redis.Cmder) error
}

func (hook *modelRateLimitRedisHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if hook.before != nil {
		return ctx, hook.before(ctx, cmd)
	}
	return ctx, nil
}

func (hook *modelRateLimitRedisHook) AfterProcess(ctx context.Context, cmd redis.Cmder) error {
	if hook.after != nil {
		return hook.after(ctx, cmd)
	}
	return nil
}

func (*modelRateLimitRedisHook) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (*modelRateLimitRedisHook) AfterProcessPipeline(context.Context, []redis.Cmder) error {
	return nil
}

func TestModelRedisSuccessReservationRetryAndGroupNamespace(t *testing.T) {
	_, client := useRateLimitMiniRedis(t)
	ctx := context.Background()
	first, err := reserveRedisModelSuccess(ctx, client, "rateLimit:MRRLS:42:team", 1, 60)
	require.NoError(t, err)
	require.NotNil(t, first)
	t.Cleanup(func() { first.Complete(false) })
	admitted, err := reserveModelSuccessScript.Run(ctx, client, []string{first.key, first.pendingKey},
		1, time.Minute.Milliseconds(), first.id, modelSuccessReservationLease.Milliseconds()).Int()
	require.NoError(t, err)
	assert.Equal(t, 1, admitted, "a replayed admission recognizes its existing lease")
	assert.EqualValues(t, 1, client.ZCard(ctx, first.pendingKey).Val())

	second, err := reserveRedisModelSuccess(ctx, client, "rateLimit:MRRLS:42:team:pending", 1, 60)
	require.NoError(t, err)
	require.NotNil(t, second, "valid group suffixes do not collide with reservation storage")
	t.Cleanup(func() { second.Complete(false) })
	second.Complete(true)
	assert.EqualValues(t, 1, client.ZCard(ctx, first.pendingKey).Val())
	assert.EqualValues(t, 1, client.LLen(ctx, second.key).Val())
}

func TestModelRedisSuccessCompletionRetriesSameOutcome(t *testing.T) {
	for _, lostReply := range []bool{false, true} {
		for _, success := range []bool{false, true} {
			t.Run(fmt.Sprintf("reply-lost=%t/success=%t", lostReply, success), func(t *testing.T) {
				_, client := useRateLimitMiniRedis(t)
				ctx := context.Background()
				_, err := completeModelSuccessScript.Load(ctx, client).Result()
				require.NoError(t, err)
				reservation, err := reserveRedisModelSuccess(ctx, client, "rateLimit:MRRLS:retry-completion", 2, 60)
				require.NoError(t, err)
				require.NotNil(t, reservation)
				t.Cleanup(func() { reservation.Complete(false) })
				var attempts atomic.Int32
				interrupt := func(_ context.Context, cmd redis.Cmder) error {
					if cmd.Name() == "evalsha" && cmd.Args()[1] == completeModelSuccessScript.Hash() && cmd.Err() == nil && attempts.Add(1) == 1 {
						return io.ErrUnexpectedEOF
					}
					return nil
				}
				hook := &modelRateLimitRedisHook{before: interrupt}
				if lostReply {
					hook.before, hook.after = nil, interrupt
				}
				client.AddHook(hook)
				reservation.Complete(success)
				reservation.Complete(!success)
				assert.EqualValues(t, 2, attempts.Load(), "a transient completion error retries the selected outcome")
				assert.EqualValues(t, 0, client.ZCard(ctx, reservation.pendingKey).Val())
				expected := int64(0)
				if success {
					expected = 1
				}
				assert.Equal(t, expected, client.LLen(ctx, reservation.key).Val(), "a lost reply neither duplicates nor replaces the outcome")
			})
		}
	}
}

func TestModelRedisLostLeaseCancelsRelay(t *testing.T) {
	require.NoError(t, i18n.Init())
	server, client := useRateLimitMiniRedis(t)
	now := time.Now()
	server.SetTime(now)
	entered, finished := make(chan struct{}), make(chan int, 1)
	router := gin.New()
	router.GET("/", redisRateLimitHandler("lease-lost", 60, 0, 1), func(c *gin.Context) {
		close(entered)
		<-c.Request.Context().Done()
		c.Status(http.StatusServiceUnavailable)
	})
	requestContext, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	request := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(requestContext)
	go func() {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		finished <- response.Code
	}()
	select {
	case <-entered:
	case status := <-finished:
		t.Fatalf("relay returned HTTP %d before entering", status)
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not start")
	}
	// The live worker must observe the missing lease, rather than extending it.
	server.SetTime(now.Add(modelSuccessReservationLease + time.Second))
	ctx := context.Background()
	replacement, err := reserveRedisModelSuccess(ctx, client, "rateLimit:MRRLS:lease-lost", 1, 60)
	require.NoError(t, err)
	require.NotNil(t, replacement)
	t.Cleanup(func() { replacement.Complete(false) })
	select {
	case status := <-finished:
		assert.Equal(t, http.StatusServiceUnavailable, status)
	case <-time.After(25 * time.Second):
		t.Fatal("relay continued after its lease was reclaimed")
	}
	_, err = client.ZScore(ctx, replacement.pendingKey, replacement.id).Result()
	assert.NoError(t, err, "cancelled relay cleanup leaves its replacement admitted")
}

func TestModelRedisUnconfirmedLeaseDeadlineCancels(t *testing.T) {
	_, client := useRateLimitMiniRedis(t)
	reservation, err := reserveRedisModelSuccess(context.Background(), client, "rateLimit:MRRLS:deadline", 1, 60)
	require.NoError(t, err)
	require.NotNil(t, reservation)
	t.Cleanup(func() { reservation.Complete(false) })
	require.NoError(t, client.Close())
	reservation.deadline.Reset(20 * time.Millisecond)
	select {
	case <-reservation.ctx.Done():
		assert.True(t, reservation.lost.Load())
	case <-time.After(time.Second):
		t.Fatal("an unconfirmed lease must cancel the relay at its local deadline")
	}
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
