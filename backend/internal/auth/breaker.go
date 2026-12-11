package auth

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"
)

type breakerState int

const (
	breakerClosed breakerState = iota
	breakerOpen
	breakerHalfOpen
)

// redisBreaker 是认证限流专用的轻量熔断器。
//
// 它只回答两个问题：本次请求能不能访问 Redis；刚才那次调用算成功还是失败。
// 状态机为 closed → open → half-open → closed/open：
//   - closed：正常访问 Redis，连续失败达到阈值后打开；
//   - open：冷却期内直接走内存兜底，不碰 Redis；
//   - half-open：冷却结束，只允许一个请求探测 Redis，其余仍走内存。
//
// 三个认证入口共享一个实例，因为 Redis 连接故障是全局的，不需要按 scope
// 分别累计。锁内只做状态读写，不跨网络调用持有锁。
type redisBreaker struct {
	mu       sync.Mutex
	state    breakerState
	failures int
	openedAt time.Time
	probing  bool
	now      func() time.Time
	log      *zap.Logger
}

func newRedisBreaker(log *zap.Logger) *redisBreaker {
	if log == nil {
		log = zap.NewNop()
	}
	return &redisBreaker{
		now: time.Now,
		log: log,
	}
}

// allow 返回本次是否可以访问 Redis。half-open 时只有一个调用方能拿到探测资格。
func (b *redisBreaker) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.state == breakerOpen {
		if b.now().Sub(b.openedAt) < breakerCooldown {
			return false
		}
		b.state = breakerHalfOpen
		b.probing = false
		b.log.Info("auth rate limiter probing redis")
	}

	if b.state == breakerHalfOpen {
		if b.probing {
			return false
		}
		b.probing = true
		return true
	}

	return true
}

// done 回报一次 Redis 调用的结果。每个 allow 返回 true 的调用都必须调用一次。
func (b *redisBreaker) done(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err == nil {
		if b.state != breakerClosed {
			b.state = breakerClosed
			b.log.Info("auth rate limiter redis recovered")
		}
		b.failures = 0
		b.probing = false
		return
	}

	// 客户端主动取消请求不代表 Redis 故障。释放探测资格，但保持当前状态，
	// 让下一个请求重新尝试。
	if errors.Is(err, context.Canceled) {
		if b.state == breakerHalfOpen {
			b.probing = false
		}
		return
	}

	switch b.state {
	case breakerHalfOpen:
		b.probing = false
		b.state = breakerOpen
		b.openedAt = b.now()
		b.log.Warn("auth rate limiter redis probe failed", zap.Error(err))
	case breakerClosed:
		b.failures++
		if b.failures >= breakerFailureThreshold {
			b.state = breakerOpen
			b.openedAt = b.now()
			b.log.Warn("auth rate limiter redis unavailable; using in-memory fallback",
				zap.Error(err))
		}
	case breakerOpen:
		// 已经由并发的失败请求打开，不重复累计，也不重复打日志。
	}
}
