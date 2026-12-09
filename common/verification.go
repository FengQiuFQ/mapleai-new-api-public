package common

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type verificationValue struct {
	digest   string
	expires  time.Time
	attempts int
}

const (
	EmailVerificationPurpose = "v"
	PasswordResetPurpose     = "r"
	verificationMaxAttempts  = 5
)

var verificationMutex sync.Mutex
var verificationMap map[string]verificationValue
var verificationMapMaxSize = 10
var VerificationValidMinutes = 10

func GenerateVerificationCode(length int) string {
	code := uuid.New().String()
	code = strings.Replace(code, "-", "", -1)
	if length == 0 {
		return code
	}
	return code[:length]
}

func GenerateRegistrationVerificationCode() (string, error) {
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", number.Int64()), nil
}

func verificationDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

// VerificationKey binds a mailbox proof to its trusted tenant. Main-site keys
// keep their historic spelling so already issued main-site proofs still work.
func VerificationKey(email string, subsiteID int) string {
	if subsiteID == 0 {
		return email
	}
	return "tenant:" + strconv.Itoa(subsiteID) + ":" + email
}

func verificationRedisKey(key, purpose string) string {
	return "verification:" + verificationDigest(purpose+":"+key)
}

func RegisterVerificationCodeWithKey(key string, code string, purpose string) error {
	ttl := time.Duration(VerificationValidMinutes) * time.Minute
	if RedisEnabled {
		if RDB == nil {
			return errors.New("verification store is unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return RDB.Eval(ctx, `redis.call('DEL', KEYS[1]); if tonumber(ARGV[2]) > 0 then redis.call('HSET', KEYS[1], 'digest', ARGV[1], 'attempts', 0); redis.call('PEXPIRE', KEYS[1], ARGV[2]); end; return 1`, []string{verificationRedisKey(key, purpose)}, verificationDigest(code), ttl.Milliseconds()).Err()
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap[purpose+key] = verificationValue{
		digest:  verificationDigest(code),
		expires: time.Now().Add(ttl),
	}
	if len(verificationMap) > verificationMapMaxSize {
		removeExpiredPairs()
	}
	return nil
}

func VerifyCodeWithKey(key string, code string, purpose string) bool {
	return checkVerificationCode(key, code, purpose, false, false)
}

// ConsumeCodeWithKey atomically verifies and removes a single-use code so
// concurrent requests cannot replay the same token.
func ConsumeCodeWithKey(key string, code string, purpose string) bool {
	return checkVerificationCode(key, code, purpose, true, false)
}

// RevokeMatchingVerificationCode invalidates a failed delivery without
// spending an attempt or deleting a newer resend's different proof.
func RevokeMatchingVerificationCode(key, code, purpose string) {
	checkVerificationCode(key, code, purpose, true, true)
}

func checkVerificationCode(key, code, purpose string, consume, revokeOnly bool) bool {
	digest := verificationDigest(code)
	if RedisEnabled {
		if RDB == nil {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		result, err := RDB.Eval(ctx, `local digest = redis.call('HGET', KEYS[1], 'digest'); if not digest then return 0 end; if digest == ARGV[1] then if ARGV[2] == '1' then redis.call('DEL', KEYS[1]) end; return 1 end; if ARGV[3] ~= '1' then local attempts = redis.call('HINCRBY', KEYS[1], 'attempts', 1); if attempts >= tonumber(ARGV[4]) then redis.call('DEL', KEYS[1]) end end; return 0`, []string{verificationRedisKey(key, purpose)}, digest, boolInt(consume), boolInt(revokeOnly), verificationMaxAttempts).Int()
		return err == nil && result == 1
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	mapKey := purpose + key
	value, okay := verificationMap[mapKey]
	if !okay || !time.Now().Before(value.expires) {
		if okay {
			delete(verificationMap, mapKey)
		}
		return false
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(value.digest)) != 1 {
		if !revokeOnly {
			value.attempts++
			if value.attempts >= verificationMaxAttempts {
				delete(verificationMap, mapKey)
			} else {
				verificationMap[mapKey] = value
			}
		}
		return false
	}
	if consume {
		delete(verificationMap, mapKey)
	}
	return true
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func DeleteKey(key string, purpose string) {
	if RedisEnabled {
		if RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = RDB.Del(ctx, verificationRedisKey(key, purpose)).Err()
		}
		return
	}
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	delete(verificationMap, purpose+key)
}

// no lock inside, so the caller must lock the verificationMap before calling!
func removeExpiredPairs() {
	now := time.Now()
	for key := range verificationMap {
		if !now.Before(verificationMap[key].expires) {
			delete(verificationMap, key)
		}
	}
}

func init() {
	verificationMutex.Lock()
	defer verificationMutex.Unlock()
	verificationMap = make(map[string]verificationValue)
}
