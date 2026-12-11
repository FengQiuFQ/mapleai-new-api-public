package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	passwordLoginFailureLimit = 5
	passwordLoginWindow       = 5 * time.Minute
	passwordLoginBackoff      = 30 * time.Second
	passwordLoginMemoryLimit  = 10000
)

type passwordLoginBucket struct {
	expires, blockedUntil int64
	failures              int
	pending               map[string]struct{}
	accountKey            string
}

type passwordLoginStore struct {
	mu       sync.Mutex
	entries  map[string]*passwordLoginBucket
	accounts map[string]*passwordLoginBucket
	sweepAt  int64
}

var passwordLoginMemory = passwordLoginStore{entries: make(map[string]*passwordLoginBucket)}

// PasswordLoginAttempt reserves bounded work before the existing credential
// lookup. Complete binds its outcome to the resolved account, so all username
// and email aliases share a budget without another database query.
type PasswordLoginAttempt struct {
	ctx         context.Context
	key         string
	tenantID    int
	reservation string
	redis       bool
	completed   bool
}

func passwordLoginKey(tenantID int, kind, identity string) string {
	mac := hmac.New(sha256.New, []byte(common.SessionSecret))
	_, _ = mac.Write([]byte(strconv.Itoa(tenantID) + "\x00" + kind + "\x00" + identity))
	return "password_login:" + hex.EncodeToString(mac.Sum(nil))
}

func BeginPasswordLoginAttempt(ctx context.Context, tenantID int, identifier string) (*PasswordLoginAttempt, error) {
	attempt := &PasswordLoginAttempt{ctx: ctx, tenantID: tenantID, redis: common.RedisEnabled, reservation: common.GetUUID(),
		key: passwordLoginKey(tenantID, "identifier", strings.TrimSpace(identifier))}
	allowed, err := attempt.apply("begin", "", false)
	if err != nil {
		attempt.Cancel()
	}
	if err != nil || allowed == 0 {
		return nil, err
	}
	return attempt, nil
}

func (attempt *PasswordLoginAttempt) Complete(userID int, invalidCredentials bool) (bool, error) {
	if attempt.completed {
		return false, nil
	}
	accountKey := ""
	if userID > 0 {
		accountKey = passwordLoginKey(attempt.tenantID, "account", strconv.Itoa(userID))
	}
	attempt.ctx = context.WithoutCancel(attempt.ctx)
	allowed, err := attempt.apply("finish", accountKey, invalidCredentials)
	attempt.completed = err == nil
	return allowed != 0, err
}

// Cancel releases work when parsing, database access or request handling fails.
// Only invalid credentials consume the failure budget.
func (attempt *PasswordLoginAttempt) Cancel() {
	if !attempt.completed {
		attempt.completed = true
		attempt.ctx = context.WithoutCancel(attempt.ctx)
		_, _ = attempt.apply("cancel", "", false)
	}
}

// ClearPasswordLoginFailures is called only after a final authenticated session
// has been issued. A correct primary password with pending MFA must not call it.
func ClearPasswordLoginFailures(ctx context.Context, tenantID, userID int) error {
	key := passwordLoginKey(tenantID, "account", strconv.Itoa(userID))
	attempt := PasswordLoginAttempt{ctx: context.WithoutCancel(ctx), key: key, redis: common.RedisEnabled}
	_, err := attempt.apply("reset", "", false)
	return err
}

func (attempt *PasswordLoginAttempt) apply(action, accountKey string, failed bool) (int64, error) {
	if !attempt.redis {
		return passwordLoginMemory.apply(time.Now().UnixMilli(), action, attempt.key, accountKey, attempt.reservation, failed), nil
	}
	if common.RDB == nil {
		return 0, errors.New("password login budget unavailable")
	}
	ctx, cancel := context.WithTimeout(attempt.ctx, time.Second)
	defer cancel()
	return common.RDB.Eval(ctx, passwordLoginBudgetScript, []string{attempt.key, accountKey},
		action, attempt.reservation, failed, passwordLoginFailureLimit, passwordLoginWindow.Milliseconds(), passwordLoginBackoff.Milliseconds()).Int64()
}

func (store *passwordLoginStore) apply(now int64, action, key, accountKey, reservation string, failed bool) int64 {
	store.mu.Lock()
	defer store.mu.Unlock()
	if now >= store.sweepAt {
		for key, bucket := range store.entries {
			if bucket.expires <= now {
				delete(store.entries, key)
			}
		}
		for key, bucket := range store.accounts {
			if bucket.expires <= now {
				delete(store.accounts, key)
			}
		}
		store.sweepAt = now + time.Minute.Milliseconds()
	}
	if action == "reset" {
		delete(store.accounts, key)
		return 1
	}
	bucket := store.entries[key]
	if bucket != nil && bucket.expires <= now {
		delete(store.entries, key)
		bucket = nil
	}
	if action == "begin" {
		if bucket == nil {
			if len(store.entries) >= passwordLoginMemoryLimit {
				// Unresolved names may evict only idle identifier records. Account
				// failures live in a separate bounded store and remain protected.
				for candidate, entry := range store.entries {
					if len(entry.pending) == 0 {
						delete(store.entries, candidate)
						break
					}
				}
				if len(store.entries) >= passwordLoginMemoryLimit {
					return 0
				}
			}
			bucket = &passwordLoginBucket{expires: now + passwordLoginWindow.Milliseconds()}
			store.entries[key] = bucket
		}
		failures, blockedUntil := bucket.failures, bucket.blockedUntil
		if bucket.accountKey != "" {
			failures, blockedUntil = 0, 0
			if account := store.accounts[bucket.accountKey]; account != nil && account.expires > now {
				failures, blockedUntil = account.failures, account.blockedUntil
			}
		}
		if blockedUntil > now || (failures < passwordLoginFailureLimit && failures+len(bucket.pending) >= passwordLoginFailureLimit) || (failures >= passwordLoginFailureLimit && len(bucket.pending) > 0) {
			return 0
		}
		if bucket.pending == nil {
			bucket.pending = make(map[string]struct{})
		}
		bucket.pending[reservation] = struct{}{}
		return 1
	}
	if bucket == nil {
		return 0
	}
	if _, ok := bucket.pending[reservation]; !ok {
		return 0
	}
	delete(bucket.pending, reservation)
	if action == "cancel" && bucket.accountKey == "" && bucket.failures == 0 && len(bucket.pending) == 0 {
		delete(store.entries, key)
	}
	if action == "cancel" {
		return 1
	}
	if accountKey != "" {
		bucket.accountKey = accountKey
		bucket = store.accounts[accountKey]
		if bucket != nil && bucket.expires <= now {
			delete(store.accounts, accountKey)
			bucket = nil
		}
		key = accountKey
	}
	if bucket != nil && bucket.blockedUntil > now {
		return 0
	}
	if failed {
		if bucket == nil {
			if accountKey != "" && len(store.accounts) >= passwordLoginMemoryLimit {
				return 0
			}
			bucket = &passwordLoginBucket{expires: now + passwordLoginWindow.Milliseconds()}
			if accountKey == "" {
				store.entries[key] = bucket
			} else {
				if store.accounts == nil {
					store.accounts = make(map[string]*passwordLoginBucket)
				}
				store.accounts[key] = bucket
			}
		}
		bucket.failures = min(bucket.failures+1, passwordLoginFailureLimit)
		if bucket.failures == passwordLoginFailureLimit {
			bucket.blockedUntil = now + passwordLoginBackoff.Milliseconds()
		}
	}
	return 1
}

// Redis TIME and a single script keep the check and failure record atomic across
// replicas. TTLs are fixed at creation; rejected requests never extend a lock.
const passwordLoginBudgetScript = `
local action, reservation, failed = ARGV[1], 'r:' .. ARGV[2], ARGV[3] == '1'
local limit, window, backoff = tonumber(ARGV[4]), tonumber(ARGV[5]), tonumber(ARGV[6])
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local function load(key)
  local value = redis.call('HMGET', key, 'expires', 'failures', 'pending', 'blocked')
  if not value[1] then return nil end
  if tonumber(value[1]) <= now then redis.call('DEL', key); return nil end
  return {tonumber(value[1]), tonumber(value[2]) or 0, tonumber(value[3]) or 0, tonumber(value[4]) or 0}
end
local function create(key)
  local expires = now + window
  redis.call('HSET', key, 'expires', expires, 'failures', 0, 'pending', 0, 'blocked', 0)
  redis.call('PEXPIRE', key, window)
  return {expires, 0, 0, 0}
end
if action == 'reset' then redis.call('DEL', KEYS[1]); return 1 end
local bucket = load(KEYS[1])
if action == 'begin' then
  if not bucket then bucket = create(KEYS[1]) end
  local target = redis.call('HGET', KEYS[1], 'account')
  local failures, blocked = bucket[2], bucket[4]
  if target then
    local account = load(target)
    failures, blocked = 0, 0
    if account then failures, blocked = account[2], account[4] end
  end
  if blocked > now or (failures < limit and failures + bucket[3] >= limit) or (failures >= limit and bucket[3] > 0) then return 0 end
  redis.call('HINCRBY', KEYS[1], 'pending', 1)
  redis.call('HSET', KEYS[1], reservation, 1)
  return 1
end
if not bucket or redis.call('HDEL', KEYS[1], reservation) == 0 then return 0 end
bucket[3] = redis.call('HINCRBY', KEYS[1], 'pending', -1)
if action == 'cancel' and not redis.call('HGET', KEYS[1], 'account') and bucket[2] == 0 and bucket[3] == 0 then redis.call('DEL', KEYS[1]) end
if action == 'cancel' then return 1 end
local target = KEYS[1]
if KEYS[2] ~= '' then
  redis.call('HSET', KEYS[1], 'account', KEYS[2])
  target = KEYS[2]; bucket = load(target)
end
if bucket and bucket[4] > now then return 0 end
if failed then
  if not bucket then bucket = create(target) end
  local failures = math.min(bucket[2] + 1, limit)
  redis.call('HSET', target, 'failures', failures)
  if failures == limit then redis.call('HSET', target, 'blocked', now + backoff) end
end
return 1
`
