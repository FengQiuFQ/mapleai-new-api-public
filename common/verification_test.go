package common

import (
	"bytes"
	"context"
	"crypto/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistrationVerificationCodePreservesSixASCIIDigitsAndLeadingZeros(t *testing.T) {
	previous := rand.Reader
	t.Cleanup(func() { rand.Reader = previous })
	for _, test := range []struct {
		entropy byte
		code    string
	}{{0, "000000"}, {1, "065793"}} {
		rand.Reader = bytes.NewReader(bytes.Repeat([]byte{test.entropy}, 16))
		code, err := GenerateRegistrationVerificationCode()
		require.NoError(t, err)
		assert.Equal(t, test.code, code)
	}
}

func TestRegistrationVerificationCodeDoesNotIssueCodeWhenEntropyFails(t *testing.T) {
	previous := rand.Reader
	rand.Reader = bytes.NewReader(nil)
	t.Cleanup(func() { rand.Reader = previous })
	code, err := GenerateRegistrationVerificationCode()
	require.Error(t, err)
	assert.Empty(t, code)
}

func TestVerificationProofAttemptsSingleUseAndReplacement(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			previousEnabled, previousClient, previousMinutes := RedisEnabled, RDB, VerificationValidMinutes
			RedisEnabled, VerificationValidMinutes = backend == "redis", 10
			var server *miniredis.Miniredis
			if RedisEnabled {
				server = miniredis.RunT(t)
				RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
				client := RDB
				t.Cleanup(func() { _ = client.Close() })
			}
			t.Cleanup(func() { RedisEnabled, RDB, VerificationValidMinutes = previousEnabled, previousClient, previousMinutes })
			key := VerificationKey("proof@example.com", 7)
			purpose := EmailVerificationPurpose
			t.Cleanup(func() { DeleteKey(key, purpose) })
			require.NoError(t, RegisterVerificationCodeWithKey(key, "8c291a", purpose))
			for range verificationMaxAttempts - 1 {
				assert.False(t, VerifyCodeWithKey(key, "wrong", purpose))
			}
			assert.True(t, VerifyCodeWithKey(key, "8c291a", purpose))
			assert.False(t, ConsumeCodeWithKey(key, "wrong", purpose))
			assert.False(t, ConsumeCodeWithKey(key, "8c291a", purpose), "fifth wrong attempt permanently spends this proof")

			require.NoError(t, RegisterVerificationCodeWithKey(key, "new123", purpose))
			for range 10 {
				RevokeMatchingVerificationCode(key, "old123", purpose)
			}
			assert.True(t, VerifyCodeWithKey(key, "new123", purpose), "late failed deliveries spend no attempt against the replacement")
			assert.False(t, ConsumeCodeWithKey(VerificationKey("proof@example.com", 8), "new123", purpose))
			assert.False(t, ConsumeCodeWithKey(key, "new123", PasswordResetPurpose))
			var successes atomic.Int32
			var calls sync.WaitGroup
			for range 24 {
				calls.Go(func() {
					if ConsumeCodeWithKey(key, "new123", purpose) {
						successes.Add(1)
					}
				})
			}
			calls.Wait()
			assert.EqualValues(t, 1, successes.Load())

			require.NoError(t, RegisterVerificationCodeWithKey(key, "ttl123", purpose))
			if server != nil {
				stored := server.HGet(verificationRedisKey(key, purpose), "digest")
				assert.NotContains(t, stored, "ttl123")
				assert.NotContains(t, verificationRedisKey(key, purpose), "proof@example.com")
				server.FastForward(11 * time.Minute)
			} else {
				verificationMutex.Lock()
				value := verificationMap[purpose+key]
				value.expires = time.Now().Add(-time.Second)
				verificationMap[purpose+key] = value
				verificationMutex.Unlock()
			}
			assert.False(t, ConsumeCodeWithKey(key, "ttl123", purpose))
		})
	}
}

func TestVerificationProofSharedStoreFailureNeverFallsBackToMemory(t *testing.T) {
	previousEnabled, previousClient := RedisEnabled, RDB
	RedisEnabled, RDB = true, nil
	t.Cleanup(func() { RedisEnabled, RDB = previousEnabled, previousClient })
	assert.Error(t, RegisterVerificationCodeWithKey("store@example.com", "8c291a", EmailVerificationPurpose))
	assert.False(t, ConsumeCodeWithKey("store@example.com", "8c291a", EmailVerificationPurpose))
	server := miniredis.RunT(t)
	RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
	client := RDB
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, RegisterVerificationCodeWithKey("store@example.com", "8c291a", EmailVerificationPurpose))
	require.NoError(t, RDB.Del(context.Background(), verificationRedisKey("store@example.com", EmailVerificationPurpose)).Err())
	assert.False(t, VerifyCodeWithKey("store@example.com", "8c291a", EmailVerificationPurpose))
}
