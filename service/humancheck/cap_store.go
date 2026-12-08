package humancheck

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/go-redis/redis/v8"
)

// capStore holds the only Cap state: replay markers of redeemed challenges and
// issued verification tokens. Both expire on their own.
type capStore interface {
	// consumeOnce records key until ttl passes and reports whether it was new.
	consumeOnce(ctx context.Context, key string, ttl time.Duration, now time.Time) (bool, error)
	putToken(ctx context.Context, key string, record capTokenRecord, ttl time.Duration, now time.Time) error
	// takeToken atomically reads and deletes a token record.
	takeToken(ctx context.Context, key string) (capTokenRecord, bool, error)
}

type capTokenRecord struct {
	Scope string
	Exp   int64 // unix milliseconds
}

var errCapStoreFull = errors.New("cap memory store is full")

// memoryCapStore is a bounded in-process store. When a map is full of live
// entries it refuses new ones (callers fail closed) instead of evicting: an
// evicted replay marker would let a solved challenge be redeemed again.
// Entries are only added after a verified proof of work, so filling it costs
// real work, and the per-IP redeem rate limit bounds it further.
type memoryCapStore struct {
	mu        sync.Mutex
	capacity  int
	used      map[string]int64
	tokens    map[string]capTokenRecord
	lastSweep int64
}

func newMemoryCapStore(capacity int) *memoryCapStore {
	return &memoryCapStore{
		capacity: max(capacity, 1),
		used:     make(map[string]int64),
		tokens:   make(map[string]capTokenRecord),
	}
}

// sweepIfFull drops expired entries once a map has reached the capacity, at
// most once a second so a store full of live entries is not rescanned on
// every request.
func (s *memoryCapStore) sweepIfFull(size int, nowMs int64) {
	if size < s.capacity || nowMs-s.lastSweep < 1000 {
		return
	}
	s.lastSweep = nowMs
	for key, exp := range s.used {
		if exp <= nowMs {
			delete(s.used, key)
		}
	}
	for key, record := range s.tokens {
		if record.Exp <= nowMs {
			delete(s.tokens, key)
		}
	}
}

func (s *memoryCapStore) consumeOnce(_ context.Context, key string, ttl time.Duration, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := now.UnixMilli()
	if exp, found := s.used[key]; found && exp > nowMs {
		return false, nil
	}
	s.sweepIfFull(len(s.used), nowMs)
	if len(s.used) >= s.capacity {
		return false, errCapStoreFull
	}
	s.used[key] = now.Add(ttl).UnixMilli()
	return true, nil
}

func (s *memoryCapStore) putToken(_ context.Context, key string, record capTokenRecord, _ time.Duration, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepIfFull(len(s.tokens), now.UnixMilli())
	if len(s.tokens) >= s.capacity {
		return errCapStoreFull
	}
	s.tokens[key] = record
	return nil
}

func (s *memoryCapStore) takeToken(_ context.Context, key string) (capTokenRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, found := s.tokens[key]
	delete(s.tokens, key)
	return record, found, nil
}

const capRedisPrefix = "mapleai:cap:"

// capRedisTakeScript reads and deletes a key atomically on every Redis version.
const capRedisTakeScript = `
local value = redis.call('GET', KEYS[1])
if value then
  redis.call('DEL', KEYS[1])
end
return value
`

var errCapRedisUnavailable = errors.New("redis client is not initialized")

// redisCapStore shares Cap state between instances.
type redisCapStore struct{}

func (redisCapStore) consumeOnce(ctx context.Context, key string, ttl time.Duration, _ time.Time) (bool, error) {
	if common.RDB == nil {
		return false, errCapRedisUnavailable
	}
	return common.RDB.SetNX(ctx, capRedisPrefix+"used:"+key, "1", ttl).Result()
}

func (redisCapStore) putToken(ctx context.Context, key string, record capTokenRecord, ttl time.Duration, _ time.Time) error {
	if common.RDB == nil {
		return errCapRedisUnavailable
	}
	value := record.Scope + "|" + strconv.FormatInt(record.Exp, 10)
	return common.RDB.Set(ctx, capRedisPrefix+"tok:"+key, value, ttl).Err()
}

func (redisCapStore) takeToken(ctx context.Context, key string) (capTokenRecord, bool, error) {
	if common.RDB == nil {
		return capTokenRecord{}, false, errCapRedisUnavailable
	}
	value, err := common.RDB.Eval(ctx, capRedisTakeScript, []string{capRedisPrefix + "tok:" + key}).Text()
	if errors.Is(err, redis.Nil) {
		return capTokenRecord{}, false, nil
	}
	if err != nil {
		return capTokenRecord{}, false, err
	}
	scope, rawExp, _ := strings.Cut(value, "|")
	exp, err := strconv.ParseInt(rawExp, 10, 64)
	if err != nil {
		// An unreadable record cannot prove anything; treat it as absent.
		return capTokenRecord{}, false, nil
	}
	return capTokenRecord{Scope: scope, Exp: exp}, true, nil
}
