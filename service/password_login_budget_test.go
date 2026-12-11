package service

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPasswordLoginBudgetBackends(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			for _, scenario := range []string{"account aliases and tenants", "backoff does not renew", "unknown account reservations", "concurrent admission", "stale completion", "known and missing sixth admission"} {
				t.Run(scenario, func(t *testing.T) {
					now := time.Unix(1800000000, 0)
					store := passwordLoginStore{entries: make(map[string]*passwordLoginBucket)}
					var server *miniredis.Miniredis
					var client *redis.Client
					if backend == "redis" {
						server = miniredis.RunT(t)
						server.SetTime(now)
						client = redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
						t.Cleanup(func() { _ = client.Close() })
					}
					apply := func(action, identifier, account, reservation string, failed bool) (int64, error) {
						if backend == "memory" {
							return store.apply(now.UnixMilli(), action, identifier, account, reservation, failed), nil
						}
						return client.Eval(context.Background(), passwordLoginBudgetScript, []string{identifier, account}, action, reservation, failed,
							passwordLoginFailureLimit, passwordLoginWindow.Milliseconds(), passwordLoginBackoff.Milliseconds()).Int64()
					}
					advance := func(duration time.Duration) {
						now = now.Add(duration)
						if server != nil {
							server.FastForward(duration)
							server.SetTime(now)
						}
					}
					attempt := func(identifier, account string, failed bool) int64 {
						t.Helper()
						reservation := common.GetUUID()
						allowed, err := apply("begin", identifier, "", reservation, false)
						require.NoError(t, err)
						if allowed == 0 {
							return 0
						}
						allowed, err = apply("finish", identifier, account, reservation, failed)
						require.NoError(t, err)
						return allowed
					}
					switch scenario {
					case "known and missing sixth admission":
						for range passwordLoginFailureLimit {
							require.EqualValues(t, 1, attempt("known", "resolved-account", true))
							require.EqualValues(t, 1, attempt("missing", "", true))
						}
						for _, identifier := range []string{"known", "missing"} {
							allowed, err := apply("begin", identifier, "", "sixth", false)
							require.NoError(t, err)
							assert.Zero(t, allowed, "both paths must reject before credential comparison")
						}
					case "account aliases and tenants":
						account := passwordLoginKey(1, "account", "42")
						for _, alias := range []string{"Alice", "alice@example.com", "ALICE@EXAMPLE.COM", "alice", "Alice@Example.Com"} {
							require.EqualValues(t, 1, attempt(passwordLoginKey(1, "identifier", alias), account, true))
						}
						assert.Zero(t, attempt(passwordLoginKey(1, "identifier", "fresh-alias"), account, false))
						assert.EqualValues(t, 1, attempt(passwordLoginKey(2, "identifier", "Alice"), passwordLoginKey(2, "account", "42"), false), "tenant budgets must be isolated")
						assert.EqualValues(t, 1, attempt(passwordLoginKey(1, "identifier", "ALICE"), passwordLoginKey(1, "account", "43"), false), "a distinct case-sensitive account must keep its own budget")
						cleared, err := apply("reset", account, "", "", false)
						require.NoError(t, err)
						require.EqualValues(t, 1, cleared)
						assert.EqualValues(t, 1, attempt("login", account, false))
					case "backoff does not renew":
						for range passwordLoginFailureLimit {
							require.EqualValues(t, 1, attempt("login", "account", true))
						}
						advance(29 * time.Second)
						assert.Zero(t, attempt("login", "account", false))
						advance(time.Second)
						assert.EqualValues(t, 1, attempt("login", "account", false), "denials must not extend the 30-second backoff")
						require.EqualValues(t, 1, attempt("login", "account", true))
						advance(passwordLoginWindow - 30*time.Second)
						for range passwordLoginFailureLimit {
							require.EqualValues(t, 1, attempt("login", "account", true), "the fixed five-minute observation window must expire")
						}
					case "unknown account reservations":
						for index := range passwordLoginFailureLimit {
							allowed, err := apply("begin", "missing", "", strconv.Itoa(index), false)
							require.NoError(t, err)
							require.EqualValues(t, 1, allowed)
						}
						allowed, err := apply("begin", "missing", "", "overflow", false)
						require.NoError(t, err)
						assert.Zero(t, allowed)
						allowed, err = apply("cancel", "missing", "", "0", false)
						require.NoError(t, err)
						require.EqualValues(t, 1, allowed)
						allowed, err = apply("begin", "missing", "", "replacement", false)
						require.NoError(t, err)
						require.EqualValues(t, 1, allowed)
						allowed, err = apply("cancel", "missing", "", "0", false)
						require.NoError(t, err)
						assert.Zero(t, allowed, "a released reservation must not cancel another request")
						for _, reservation := range []string{"1", "2", "3", "4", "replacement"} {
							allowed, err = apply("finish", "missing", "", reservation, true)
							require.NoError(t, err)
							require.EqualValues(t, 1, allowed)
						}
						assert.Zero(t, attempt("missing", "", true))
						advance(passwordLoginBackoff)
						assert.EqualValues(t, 1, attempt("missing", "", true))
					case "concurrent admission":
						results := make(chan int64, passwordLoginFailureLimit+1)
						errors := make(chan error, passwordLoginFailureLimit+1)
						start := make(chan struct{})
						var workers sync.WaitGroup
						for index := range passwordLoginFailureLimit + 1 {
							workers.Go(func() {
								<-start
								allowed, err := apply("begin", "parallel", "", strconv.Itoa(index), false)
								results <- allowed
								errors <- err
							})
						}
						close(start)
						workers.Wait()
						admitted := int64(0)
						for range passwordLoginFailureLimit + 1 {
							require.NoError(t, <-errors)
							admitted += <-results
						}
						assert.EqualValues(t, passwordLoginFailureLimit, admitted)
					case "stale completion":
						allowed, err := apply("begin", "login", "", "old", false)
						require.NoError(t, err)
						require.EqualValues(t, 1, allowed)
						advance(passwordLoginWindow)
						allowed, err = apply("begin", "login", "", "fresh", false)
						require.NoError(t, err)
						require.EqualValues(t, 1, allowed)
						allowed, err = apply("finish", "login", "account", "old", true)
						require.NoError(t, err)
						assert.Zero(t, allowed)
						allowed, err = apply("finish", "login", "account", "fresh", false)
						require.NoError(t, err)
						assert.EqualValues(t, 1, allowed)
					}
				})
			}
		})
	}
}

func TestPasswordLoginBudgetMemoryCapacityPreservesExistingFailures(t *testing.T) {
	now := time.Unix(1800000000, 0).UnixMilli()
	store := passwordLoginStore{entries: make(map[string]*passwordLoginBucket), accounts: make(map[string]*passwordLoginBucket)}
	for index := range passwordLoginMemoryLimit {
		store.accounts[strconv.Itoa(index)] = &passwordLoginBucket{expires: now + passwordLoginWindow.Milliseconds(), failures: passwordLoginFailureLimit, blockedUntil: now + passwordLoginBackoff.Milliseconds()}
		store.entries["unknown-"+strconv.Itoa(index)] = &passwordLoginBucket{expires: now + passwordLoginWindow.Milliseconds(), failures: passwordLoginFailureLimit, blockedUntil: now + passwordLoginBackoff.Milliseconds()}
	}
	assert.EqualValues(t, 1, store.apply(now, "begin", "new", "", "reservation", false), "idle unknown identifiers cannot deny unrelated credentials admission")
	assert.Zero(t, store.apply(now, "finish", "new", "0", "reservation", false), "capacity pressure must not evict an active failed account")
	assert.Len(t, store.entries, passwordLoginMemoryLimit)
	assert.Len(t, store.accounts, passwordLoginMemoryLimit)
	assert.EqualValues(t, 1, store.apply(now+passwordLoginWindow.Milliseconds(), "begin", "new", "", "reservation", false))
	assert.Len(t, store.entries, 1, "expired entries must actually leave memory")
}

func TestPasswordLoginBudgetRedisFailureAndCancellation(t *testing.T) {
	previousRedis, previousRDB := common.RedisEnabled, common.RDB
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1, DialTimeout: 20 * time.Millisecond})
	common.RedisEnabled, common.RDB = true, client
	t.Cleanup(func() { common.RedisEnabled, common.RDB = previousRedis, previousRDB; _ = client.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	attempt, err := BeginPasswordLoginAttempt(ctx, 0, "cancelled-login")
	require.NoError(t, err)
	require.NotNil(t, attempt)
	cancel()
	attempt.Cancel()
	assert.Empty(t, server.Keys(), "cancelling a disconnected request must release its reservation")
	ctx, cancel = context.WithCancel(context.Background())
	attempt, err = BeginPasswordLoginAttempt(ctx, 0, "computed-verdict")
	require.NoError(t, err)
	cancel()
	allowed, err := attempt.Complete(314, true)
	require.NoError(t, err)
	require.True(t, allowed)
	assert.Equal(t, "1", client.HGet(context.Background(), passwordLoginKey(0, "account", "314"), "failures").Val())
	require.NoError(t, ClearPasswordLoginFailures(ctx, 0, 314))
	assert.Zero(t, client.Exists(context.Background(), passwordLoginKey(0, "account", "314")).Val(), "session-issued reset survives response cancellation")
	server.Close()
	attempt, err = BeginPasswordLoginAttempt(context.Background(), 0, "no-fallback")
	require.Error(t, err)
	assert.Nil(t, attempt, "configured Redis failure must not fall back to an independent memory budget")
}

func TestPasswordLoginBudgetRealRedis(t *testing.T) {
	address := os.Getenv("TEST_PASSWORD_LOGIN_REDIS_ADDR")
	if address == "" {
		t.Skip("set TEST_PASSWORD_LOGIN_REDIS_ADDR to use an isolated Redis instance")
	}
	client := redis.NewClient(&redis.Options{Addr: address, MaxRetries: -1})
	ctx := context.Background()
	prefix := "password_login_test:" + common.GetUUID() + ":"
	t.Cleanup(func() {
		iterator := client.Scan(ctx, 0, prefix+"*", 100).Iterator()
		for iterator.Next(ctx) {
			assert.NoError(t, client.Del(ctx, iterator.Val()).Err())
		}
		assert.NoError(t, iterator.Err())
		_ = client.Close()
	})
	require.NoError(t, client.Ping(ctx).Err())
	version, err := client.Info(ctx, "server").Result()
	require.NoError(t, err)
	for line := range strings.SplitSeq(version, "\n") {
		if strings.HasPrefix(line, "redis_version:") {
			t.Log(strings.TrimSpace(line))
		}
	}
	apply := func(action, identifier, account, reservation string, failed bool) (int64, error) {
		accountKey := ""
		if account != "" {
			accountKey = prefix + account
		}
		return client.Eval(ctx, passwordLoginBudgetScript, []string{prefix + identifier, accountKey}, action, reservation, failed,
			passwordLoginFailureLimit, passwordLoginWindow.Milliseconds(), passwordLoginBackoff.Milliseconds()).Int64()
	}
	start := make(chan struct{})
	results := make(chan int64, passwordLoginFailureLimit+1)
	errors := make(chan error, passwordLoginFailureLimit+1)
	var workers sync.WaitGroup
	for index := range passwordLoginFailureLimit + 1 {
		workers.Go(func() {
			<-start
			identifier, reservation := "alias-"+strconv.Itoa(index), common.GetUUID()
			_, err := apply("begin", identifier, "", reservation, false)
			if err != nil {
				results <- 0
				errors <- err
				return
			}
			allowed, err := apply("finish", identifier, "account", reservation, true)
			results <- allowed
			errors <- err
		})
	}
	close(start)
	workers.Wait()
	admitted := int64(0)
	for range passwordLoginFailureLimit + 1 {
		require.NoError(t, <-errors)
		admitted += <-results
	}
	assert.EqualValues(t, passwordLoginFailureLimit, admitted, "different aliases must share an atomic account failure budget across replicas")
	before, err := client.HGetAll(ctx, prefix+"account").Result()
	require.NoError(t, err)
	allowed, err := apply("begin", "valid-password", "", "valid", false)
	require.NoError(t, err)
	require.EqualValues(t, 1, allowed)
	allowed, err = apply("finish", "valid-password", "account", "valid", false)
	require.NoError(t, err)
	assert.Zero(t, allowed)
	after, err := client.HGetAll(ctx, prefix+"account").Result()
	require.NoError(t, err)
	assert.Equal(t, before, after, "a blocked request must not renew the lock or observation window")
	ttl, err := client.PTTL(ctx, prefix+"account").Result()
	require.NoError(t, err)
	assert.Positive(t, ttl)
	assert.LessOrEqual(t, ttl, passwordLoginWindow)
	allowed, err = apply("reset", "account", "", "", false)
	require.NoError(t, err)
	require.EqualValues(t, 1, allowed)
	assert.False(t, client.Exists(ctx, prefix+"account").Val() > 0)
}
