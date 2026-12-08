package androidattestation

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
)

type tokenRecord struct {
	Scope     string
	Nonce     string
	Challenge string
	Binding   string
	Expires   int64
}

type tokenStore interface {
	put(context.Context, string, tokenRecord, time.Time) error
	take(context.Context, string) (tokenRecord, bool, error)
}

type memoryStore struct {
	mu        sync.Mutex
	records   map[string]tokenRecord
	capacity  int
	lastSweep int64
}

func newMemoryStore(capacity int) *memoryStore {
	return &memoryStore{records: make(map[string]tokenRecord), capacity: capacity}
}

func (s *memoryStore) put(_ context.Context, key string, record tokenRecord, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) >= s.capacity && s.lastSweep != now.Unix() {
		s.lastSweep = now.Unix()
		for k, v := range s.records {
			if v.Expires <= now.Unix() {
				delete(s.records, k)
			}
		}
	}
	if len(s.records) >= s.capacity {
		return ErrUnavailable
	}
	s.records[key] = record
	return nil
}

func (s *memoryStore) take(_ context.Context, key string) (tokenRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, found := s.records[key]
	delete(s.records, key)
	return record, found, nil
}

type runtimeStore struct{ memory *memoryStore }

const takeScript = `local value = redis.call('GET', KEYS[1]); if value then redis.call('DEL', KEYS[1]); end; return value`
const redisPrefix = "mapleai:android-attestation:"

func (s *runtimeStore) put(ctx context.Context, key string, record tokenRecord, now time.Time) error {
	if !common.RedisEnabled {
		return s.memory.put(ctx, key, record, now)
	}
	if common.RDB == nil {
		return ErrUnavailable
	}
	data, err := common.Marshal(record)
	if err != nil {
		return err
	}
	return common.RDB.Set(ctx, redisPrefix+key, data, Lifetime).Err()
}

func (s *runtimeStore) take(ctx context.Context, key string) (tokenRecord, bool, error) {
	if !common.RedisEnabled {
		return s.memory.take(ctx, key)
	}
	if common.RDB == nil {
		return tokenRecord{}, false, ErrUnavailable
	}
	data, err := common.RDB.Eval(ctx, takeScript, []string{redisPrefix + key}).Text()
	if errors.Is(err, redis.Nil) {
		return tokenRecord{}, false, nil
	}
	if err != nil {
		return tokenRecord{}, false, err
	}
	var record tokenRecord
	if err := common.Unmarshal([]byte(data), &record); err != nil {
		return tokenRecord{}, false, ErrUnavailable
	}
	return record, true, nil
}
