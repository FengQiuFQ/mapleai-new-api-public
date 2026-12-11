package limiter

import (
	"context"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useLimiterMiniRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()

	previousInstance := instance

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	require.NoError(t, redisClient.Ping(context.Background()).Err())

	instance = nil
	once = sync.Once{}

	t.Cleanup(func() {
		_ = redisClient.Close()
		instance = previousInstance
		once = sync.Once{}
		if previousInstance != nil {
			once.Do(func() {})
		}
	})

	return redisServer, redisClient
}

func TestAllowFallsBackToEvalAfterScriptFlush(t *testing.T) {
	ctx := context.Background()
	_, redisClient := useLimiterMiniRedis(t)

	redisLimiter := New(ctx, redisClient)

	allowed, err := redisLimiter.Allow(
		ctx,
		"rateLimit:test-before-flush",
		WithCapacity(60),
		WithRate(60),
		WithRequested(60),
	)
	require.NoError(t, err)
	assert.True(t, allowed)

	exists, err := redisClient.ScriptExists(ctx, redisLimiter.limitScriptSHA).Result()
	require.NoError(t, err)
	require.Len(t, exists, 1)
	assert.True(t, exists[0])

	require.NoError(t, redisClient.ScriptFlush(ctx).Err())

	exists, err = redisClient.ScriptExists(ctx, redisLimiter.limitScriptSHA).Result()
	require.NoError(t, err)
	require.Len(t, exists, 1)
	assert.False(t, exists[0])

	allowed, err = redisLimiter.Allow(
		ctx,
		"rateLimit:test-after-flush",
		WithCapacity(60),
		WithRate(60),
		WithRequested(60),
	)
	require.NoError(t, err)
	assert.True(t, allowed)

	exists, err = redisClient.ScriptExists(ctx, redisLimiter.limitScriptSHA).Result()
	require.NoError(t, err)
	require.Len(t, exists, 1)
	assert.True(t, exists[0])
}

func TestFirstCancelledCallerDoesNotPoisonScriptLoading(t *testing.T) {
	_, client := useLimiterMiniRedis(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limiter := New(ctx, client)
	require.NotEmpty(t, limiter.limitScriptSHA)
	allowed, err := limiter.Allow(context.Background(), "first-cancelled")
	require.NoError(t, err)
	assert.True(t, allowed)
}

func TestFailedScriptLoadRetainsExpectedHash(t *testing.T) {
	server, client := useLimiterMiniRedis(t)
	server.SetError("ERR temporary failure")
	limiter := New(context.Background(), client)
	require.Equal(t, redis.NewScript(rateLimitScript).Hash(), limiter.limitScriptSHA)
	server.SetError("")
	allowed, err := limiter.Allow(context.Background(), "after-load-failure")
	require.NoError(t, err)
	assert.True(t, allowed)
	exists, err := client.ScriptExists(context.Background(), limiter.limitScriptSHA).Result()
	require.NoError(t, err)
	assert.Equal(t, []bool{true}, exists, "the first successful fallback populates the expected SHA")
}
