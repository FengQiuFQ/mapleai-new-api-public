package middleware

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	ModelRequestRateLimitCountMark        = "MRRL"
	ModelRequestRateLimitSuccessCountMark = "MRRLS"
	modelRateLimitTimeFormat              = "2006-01-02T15:04:05.000Z"
	modelSuccessReservationLease          = time.Minute
)

// Preserve the legacy success-list keys. New entries use Redis epoch millis;
// pruning also accepts the existing UTC timestamps during an in-place upgrade.
var reserveModelSuccessScript = redis.NewScript(`
local function timestamp(value)
    local numeric = tonumber(value)
    if numeric then return numeric end
    local y,m,d,h,n,s,ms = string.match(value, '^(%d+)%-(%d+)%-(%d+)T(%d+):(%d+):(%d+)%.(%d+)Z$')
    if not y then return nil end
    y,m,d,h,n,s,ms = tonumber(y),tonumber(m),tonumber(d),tonumber(h),tonumber(n),tonumber(s),tonumber(ms)
    local months = {0,31,59,90,120,151,181,212,243,273,304,334}
    if not months[m] then return nil end
    local days = 365*(y-1970) + math.floor((y-1)/4)-492 - math.floor((y-1)/100)+19 + math.floor((y-1)/400)-4 + months[m] + d-1
    if m > 2 and y%4 == 0 and (y%100 ~= 0 or y%400 == 0) then days = days+1 end
    return ((days*24+h)*60+n)*60000 + s*1000 + ms
end
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local cutoff = now - tonumber(ARGV[2])
local oldest = redis.call('LINDEX', KEYS[1], -1)
while oldest and (not timestamp(oldest) or timestamp(oldest) <= cutoff) do
    redis.call('RPOP', KEYS[1])
    oldest = redis.call('LINDEX', KEYS[1], -1)
end
redis.call('ZREMRANGEBYSCORE', KEYS[2], '-inf', now)
if redis.call('ZSCORE', KEYS[2], ARGV[3]) then return 1 end
if redis.call('LLEN', KEYS[1]) + redis.call('ZCARD', KEYS[2]) >= tonumber(ARGV[1]) then
    return 0
end
redis.call('ZADD', KEYS[2], now + tonumber(ARGV[4]), ARGV[3])
redis.call('PEXPIRE', KEYS[2], tonumber(ARGV[4]) * 2)
return 1
`)

var renewModelSuccessScript = redis.NewScript(`
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local expires = redis.call('ZSCORE', KEYS[1], ARGV[1])
if not expires or tonumber(expires) <= now then return 0 end
redis.call('ZADD', KEYS[1], 'XX', now + tonumber(ARGV[2]), ARGV[1])
redis.call('PEXPIRE', KEYS[1], tonumber(ARGV[2]) * 2)
return 1
`)

var completeModelSuccessScript = redis.NewScript(`
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[3], '-inf', now)
if redis.call('ZSCORE', KEYS[3], ARGV[1]) then return 2 end
local removed = redis.call('ZREM', KEYS[2], ARGV[1])
if ARGV[2] == '1' then
    redis.call('LPUSH', KEYS[1], tostring(now))
    redis.call('LTRIM', KEYS[1], 0, tonumber(ARGV[3]) - 1)
    redis.call('PEXPIRE', KEYS[1], ARGV[4])
end
redis.call('ZADD', KEYS[3], now + tonumber(ARGV[5]), ARGV[1])
redis.call('PEXPIRE', KEYS[3], ARGV[5])
if redis.call('ZCARD', KEYS[2]) == 0 then redis.call('DEL', KEYS[2]) end
return removed
`)

type redisModelSuccessReservation struct {
	rdb          *redis.Client
	key          string
	pendingKey   string
	completedKey string
	id           string
	maximum      int
	window       time.Duration
	stop         chan struct{}
	once         sync.Once
	ctx          context.Context
	cancel       context.CancelFunc
	deadline     *time.Timer
	leaseMu      sync.Mutex
	finished     bool
	lost         atomic.Bool
}

func reserveRedisModelSuccess(ctx context.Context, rdb *redis.Client, key string, maximum int, duration int64) (*redisModelSuccessReservation, error) {
	window := time.Duration(min(duration, int64(math.MaxInt64/int64(time.Second)))) * time.Second
	started := time.Now()
	namespace := fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
	reservation := &redisModelSuccessReservation{
		rdb: rdb, key: key, id: common.GetUUID(), maximum: maximum, window: window, stop: make(chan struct{}),
		pendingKey:   "rateLimit:model-success:pending:" + namespace,
		completedKey: "rateLimit:model-success:completed:" + namespace,
	}
	reservation.ctx, reservation.cancel = context.WithCancel(ctx)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	admitted, err := reserveModelSuccessScript.Run(ctx, rdb, []string{key, reservation.pendingKey},
		maximum, window.Milliseconds(), reservation.id, modelSuccessReservationLease.Milliseconds()).Int()
	if err != nil || admitted == 0 {
		reservation.cancel()
		return nil, err
	}
	reservation.deadline = time.AfterFunc(time.Until(started.Add(modelSuccessReservationLease)), func() {
		reservation.lost.Store(true)
		reservation.cancel()
	})
	go reservation.maintainLease()
	return reservation, nil
}

func (reservation *redisModelSuccessReservation) maintainLease() {
	ticker := time.NewTicker(modelSuccessReservationLease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-reservation.stop:
			return
		case <-reservation.ctx.Done():
			return
		case <-ticker.C:
			started := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			renewed, err := renewModelSuccessScript.Run(ctx, reservation.rdb, []string{reservation.pendingKey}, reservation.id, modelSuccessReservationLease.Milliseconds()).Int()
			cancel()
			if err != nil {
				common.SysError("failed to renew the model success limit reservation")
				continue
			}
			reservation.leaseMu.Lock()
			if !reservation.finished {
				if renewed == 0 || reservation.lost.Load() {
					reservation.lost.Store(true)
					reservation.cancel()
				} else {
					reservation.deadline.Reset(time.Until(started.Add(modelSuccessReservationLease)))
				}
			}
			reservation.leaseMu.Unlock()
		}
	}
}

func (reservation *redisModelSuccessReservation) Complete(success bool) {
	if reservation == nil {
		return
	}
	reservation.once.Do(func() {
		reservation.leaseMu.Lock()
		reservation.finished = true
		reservation.deadline.Stop()
		reservation.leaseMu.Unlock()
		close(reservation.stop)
		reservation.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		completed := "0"
		if success {
			completed = "1"
		}
		for range 3 {
			attemptCtx, attemptCancel := context.WithTimeout(ctx, time.Second)
			_, err := completeModelSuccessScript.Run(attemptCtx, reservation.rdb, []string{reservation.key, reservation.pendingKey, reservation.completedKey},
				reservation.id, completed, reservation.maximum, reservation.window.Milliseconds(), 2*modelSuccessReservationLease.Milliseconds()).Result()
			attemptCancel()
			if err == nil {
				return
			}
			if ctx.Err() != nil {
				break
			}
		}
		common.SysError("failed to complete the model success limit reservation")
	})
}

// Redis限流处理器
func redisRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		rdb := common.RDB

		// Reserve success capacity before dispatch, including other instances'
		// active requests. Rejections and panics release the same reservation.
		successKey := fmt.Sprintf("rateLimit:%s:%s", ModelRequestRateLimitSuccessCountMark, subject)
		var reservation *redisModelSuccessReservation
		if successMaxCount > 0 && duration > 0 {
			var err error
			reservation, err = reserveRedisModelSuccess(ctx, rdb, successKey, successMaxCount, duration)
			if err != nil {
				fmt.Println(common.LogText("failed to check the successful request limit: %s", err.Error()))
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}
			if reservation == nil {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
				return
			}
			defer reservation.Complete(false)
			c.Request = c.Request.WithContext(reservation.ctx)
		}

		//2.检查总请求数限制并记录总请求（当totalMaxCount为0时会自动跳过，使用令牌桶限流器
		if totalMaxCount > 0 {
			totalKey := fmt.Sprintf("rateLimit:%s", subject)
			// 初始化
			tb := limiter.New(ctx, rdb)
			allowed, err := tb.Allow(
				ctx,
				totalKey,
				limiter.WithCapacity(rateLimitCapacity(totalMaxCount, duration)),
				limiter.WithRate(int64(totalMaxCount)),
				limiter.WithRequested(duration),
			)

			if err != nil {
				fmt.Println(common.LogText("failed to check the total request limit: %s", err.Error()))
				abortWithOpenAiMessage(c, http.StatusInternalServerError, "rate_limit_check_failed")
				return
			}

			if !allowed {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": totalMaxCount}))
				return
			}
		}

		// 4. 处理请求
		c.Next()

		// 5. 如果请求成功，记录成功请求
		reservation.Complete(modelRequestSucceeded(c))
	}
}

// 内存限流处理器
func memoryRateLimitHandler(subject string, duration int64, totalMaxCount, successMaxCount int) gin.HandlerFunc {
	inMemoryRateLimiter.Init(time.Duration(setting.ModelRequestRateLimitDurationMinutes) * time.Minute)

	return func(c *gin.Context) {
		totalKey := ModelRequestRateLimitCountMark + subject
		successKey := ModelRequestRateLimitSuccessCountMark + subject

		// 1. 检查总请求数限制（当totalMaxCount为0时跳过）
		if totalMaxCount > 0 && !inMemoryRateLimiter.Request(totalKey, totalMaxCount, duration) {
			abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitTotalReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": totalMaxCount}))
			return
		}

		var reservation *common.RateLimitReservation
		if successMaxCount > 0 {
			reservation = inMemoryRateLimiter.Reserve(successKey, successMaxCount, duration)
			if reservation == nil {
				abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgRateLimitReached, map[string]any{"Minutes": setting.ModelRequestRateLimitDurationMinutes, "Max": successMaxCount}))
				return
			}
			defer reservation.Complete(false)
		}

		// 3. 处理请求
		c.Next()

		// 4. 如果请求成功，记录到实际的成功请求计数中
		reservation.Complete(modelRequestSucceeded(c))
	}
}

func modelRequestSucceeded(c *gin.Context) bool {
	status, _ := common.GetContextKeyType[*relaycommon.StreamStatus](c, constant.ContextKeyResponseStreamStatus)
	return c.Writer.Status() < 400 && !status.ResponseFailed()
}

// ModelRequestRateLimit 模型请求限流中间件
func ModelRequestRateLimit() func(c *gin.Context) {
	return func(c *gin.Context) {
		// 在每个请求时检查是否启用限流
		if !setting.ModelRequestRateLimitEnabled {
			c.Next()
			return
		}

		// 计算限流参数
		duration := rateLimitDurationSeconds(setting.ModelRequestRateLimitDurationMinutes)
		totalMaxCount := setting.ModelRequestRateLimitCount
		successMaxCount := setting.ModelRequestRateLimitSuccessCount

		// 获取分组
		group := common.GetContextKeyString(c, constant.ContextKeyTokenGroup)
		if group == "" {
			group = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		}

		// 获取分组的限流配置。配置了独立限流的分组按用户和分组单独计数，
		// 其余分组共用该用户的全局计数
		subject := strconv.Itoa(c.GetInt("id"))
		groupTotalCount, groupSuccessCount, found := setting.GetGroupRateLimit(group)
		if found {
			totalMaxCount = groupTotalCount
			successMaxCount = groupSuccessCount
			subject += ":" + group
		}

		// 根据存储类型选择并执行限流处理器
		if common.RedisEnabled {
			redisRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		} else {
			memoryRateLimitHandler(subject, duration, totalMaxCount, successMaxCount)(c)
		}
	}
}

func rateLimitDurationSeconds(durationMinutes int) int64 {
	if durationMinutes <= 0 {
		return 0
	}
	minutes := int64(durationMinutes)
	if minutes > math.MaxInt64/60 {
		return math.MaxInt64
	}
	return minutes * 60
}

func rateLimitCapacity(count int, durationSeconds int64) int64 {
	if count <= 0 || durationSeconds <= 0 {
		return 0
	}
	c := int64(count)
	if c > math.MaxInt64/durationSeconds {
		return math.MaxInt64
	}
	return c * durationSeconds
}
