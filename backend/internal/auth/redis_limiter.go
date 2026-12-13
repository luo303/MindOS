package auth

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// redisEvaler 是 RedisLimiter 真正需要的最小接口。用窄接口而不是
// redis.Cmdable，测试可以用一个只实现 Eval 的 fake 模拟超时和故障。
type redisEvaler interface {
	Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd
}

// RedisLimiter 使用 ZSET 保存窗口内每次允许的尝试时间戳，
// 通过 Lua 脚本原子地清理过期成员、计数和写入新成员。
//
// 相比固定窗口，滑动窗口不会在窗口边界放行两倍额度：
// 任意 60 秒内最多 limit 次。ZSET 的成员用随机 UUID，
// 同一毫秒的多次尝试不会被覆盖成一条。
//
// Redis 故障时由共享熔断器切到 fallback。fallback 是冷备：
// 正常路径完全不写它，Redis 恢复后直接清空，不把旧计数合并回 Redis。
type RedisLimiter struct {
	client   redisEvaler
	prefix   string
	scope    string
	limit    int
	window   time.Duration
	fallback *MemoryLimiter
	breaker  *redisBreaker
	log      *zap.Logger

	// degraded 表示上一次使用的不是 Redis 结果。恢复后第一次成功调用
	// 会清空 fallback，避免下次故障沿用降级期间的旧窗口。
	degraded atomic.Bool
}

// NewRedisLimiter 创建 Redis 限流器。scope 用于区分登录、注册等不同额度。
func NewRedisLimiter(client redisEvaler, scope string, limit int, window time.Duration, breaker *redisBreaker, log *zap.Logger) *RedisLimiter {
	if log == nil {
		log = zap.NewNop()
	}
	if breaker == nil {
		breaker = newRedisBreaker(log)
	}
	return &RedisLimiter{
		client:   client,
		prefix:   rateLimitKeyPrefix,
		scope:    scope,
		limit:    limit,
		window:   window,
		fallback: NewMemoryLimiter(limit, window),
		breaker:  breaker,
		log:      log,
	}
}

// Allow 优先在 Redis 中执行滑动窗口计数；Redis 不可用或熔断打开时
// 退回当前进程的内存计数。
func (l *RedisLimiter) Allow(ctx context.Context, key string) (bool, time.Duration) {
	if l.limit <= 0 {
		return true, 0
	}
	if l.client == nil || l.breaker == nil || l.fallback == nil {
		return l.fallbackAllow(ctx, key)
	}

	if !l.breaker.allow() {
		l.degraded.Store(true)
		return l.fallback.Allow(ctx, key)
	}

	allowed, retryAfter, err := l.redisAllow(ctx, key)
	l.breaker.done(err)
	if err != nil {
		l.degraded.Store(true)
		return l.fallback.Allow(ctx, key)
	}

	if l.degraded.Swap(false) {
		l.fallback.Reset()
	}
	return allowed, retryAfter
}

func (l *RedisLimiter) fallbackAllow(ctx context.Context, key string) (bool, time.Duration) {
	if l.fallback == nil {
		return true, 0
	}
	return l.fallback.Allow(ctx, key)
}

func (l *RedisLimiter) redisAllow(ctx context.Context, key string) (bool, time.Duration, error) {
	evalCtx, cancel := context.WithTimeout(ctx, rateLimitRedisTimeout)
	defer cancel()

	values, err := l.client.Eval(
		evalCtx,
		slidingWindowScript,
		[]string{l.key(key)},
		l.window.Milliseconds(),
		l.limit,
		uuid.NewString(),
	).Slice()
	if err != nil {
		return false, 0, err
	}
	if len(values) != 2 {
		return false, 0, fmt.Errorf("unexpected rate limit result length: %d", len(values))
	}

	allowed, ok := int64Value(values[0])
	if !ok {
		return false, 0, fmt.Errorf("unexpected rate limit allow value: %T", values[0])
	}
	retryMS, ok := int64Value(values[1])
	if !ok {
		return false, 0, fmt.Errorf("unexpected rate limit retry value: %T", values[1])
	}
	if retryMS < 0 {
		retryMS = 0
	}
	return allowed == 1, time.Duration(retryMS) * time.Millisecond, nil
}

func (l *RedisLimiter) key(key string) string {
	if key == "" {
		key = "unknown"
	}
	return l.prefix + l.scope + ":" + key
}

func int64Value(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

// slidingWindowScript 是限流的原子操作：
//
//  1. 用 Redis 自己的 TIME 计算当前毫秒，避免多实例系统时钟不一致；
//  2. ZREMRANGEBYSCORE 删除窗口外的成员；
//  3. 未满则 ZADD 当前时间并刷新 Key 的 TTL；
//  4. 已满则不写入，返回最老成员还需多久过期。
//
// 只记录被允许的尝试：拒绝请求不会延长窗口，否则攻击者可以靠持续请求
// 把自己永远锁住，也会让正常用户恢复时间不可预期。
//
// TTL 只用于回收长期不再活跃的 Key，不参与滑动窗口判定。每次成功写入都
// 刷新为完整窗口：最老成员可能先于最新成员滑出，若按最老成员设置 TTL，
// 会连带删掉仍在窗口内的新记录，缩短实际限流窗口。
const slidingWindowScript = `
local key = KEYS[1]
local window = tonumber(ARGV[1])
local limit = tonumber(ARGV[2])
local member = ARGV[3]

local t = redis.call('TIME')
local now = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)

redis.call('ZREMRANGEBYSCORE', key, '-inf', now - window)
local count = redis.call('ZCARD', key)
if count >= limit then
  local oldest = redis.call('ZRANGE', key, 0, 0, 'WITHSCORES')
  local retry = window
  if #oldest == 2 then
    retry = tonumber(oldest[2]) + window - now
    if retry < 0 then retry = 0 end
  end
  return {0, retry}
end

redis.call('ZADD', key, now, member)
redis.call('PEXPIRE', key, window)
return {1, 0}
`
