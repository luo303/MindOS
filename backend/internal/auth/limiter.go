package auth

import (
	"context"
	"time"

	"go.uber.org/zap"
)

const (
	// 登录、注册和 GitHub 登录的默认额度。正常用户不可能点到这个量级。
	loginRateLimit    = 10
	registerRateLimit = 5
	githubRateLimit   = 10
	authRateWindow    = time.Minute

	// rateLimitKeyPrefix 是 Redis 中认证限流 key 的公共前缀。
	rateLimitKeyPrefix = "mindos:auth:rate:"

	// rateLimitRedisTimeout 限制单次 Redis 限流调用的等待时间。Redis
	// 网络异常时登录不能跟着卡住，超过这个时间就按失败处理并降级。
	rateLimitRedisTimeout = 500 * time.Millisecond

	// breakerFailureThreshold 和 breakerCooldown 控制 Redis 故障后的熔断：
	// 连续失败达到阈值就停止访问 Redis，冷却后只放一个请求探测。
	breakerFailureThreshold = 3
	breakerCooldown         = 10 * time.Second
)

// Limiter 按 key（当前是客户端 IP）判断是否允许本次尝试。
//
// 第二个返回值是建议的重试等待时间：拒绝时用于 Retry-After，允许时为 0。
// 内存实现忽略 ctx；Redis 实现会把 ctx 传给网络调用。
type Limiter interface {
	Allow(ctx context.Context, key string) (bool, time.Duration)
}

// Limiters 是认证入口使用的三个限流器。分开实例是为了让登录、注册和
// GitHub 登录拥有独立额度，互不挤占。
type Limiters struct {
	Login    Limiter
	Register Limiter
	GitHub   Limiter
}

// NewMemoryLimiters 返回进程内限流器，适用于单实例部署或测试。
func NewMemoryLimiters() Limiters {
	return Limiters{
		Login:    NewMemoryLimiter(loginRateLimit, authRateWindow),
		Register: NewMemoryLimiter(registerRateLimit, authRateWindow),
		GitHub:   NewMemoryLimiter(githubRateLimit, authRateWindow),
	}
}

// NewRedisLimiters 返回共享的 Redis 滑动窗口限流器。
//
// 三个入口共用同一个熔断状态：Redis 连接出问题时，没有必要让每个 scope
// 分别累计失败次数。每个限流器仍保留独立的进程内计数作为冷备。
func NewRedisLimiters(client redisEvaler, log *zap.Logger) Limiters {
	if log == nil {
		log = zap.NewNop()
	}
	breaker := newRedisBreaker(log.Named("breaker"))
	return Limiters{
		Login:    NewRedisLimiter(client, "login", loginRateLimit, authRateWindow, breaker, log),
		Register: NewRedisLimiter(client, "register", registerRateLimit, authRateWindow, breaker, log),
		GitHub:   NewRedisLimiter(client, "github", githubRateLimit, authRateWindow, breaker, log),
	}
}
