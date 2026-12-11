package auth

import (
	"context"
	"sync"
	"time"
)

const memoryLimiterSweepInterval = time.Minute

// MemoryLimiter 是进程内的滑动窗口限流器。
//
// 每个 key 保存窗口内最近若干次允许的时间戳，因此任意 window 内最多
// limit 次，不会像固定窗口那样在边界放行接近两倍额度。登录额度只有
// 10 次/分钟，单 key 最多存 10 个 time.Time，内存开销可以忽略。
//
// 它既是默认后端，也是 RedisLimiter 的冷备：正常路径不写它，只有 Redis
// 调用失败或熔断打开时才使用。冷备期间每个实例各自计数，全局额度会放大，
// 这是可用性优先的取舍，见 specs/archive/redis-auth-rate-limit/design.md。
type MemoryLimiter struct {
	mu        sync.Mutex
	limit     int
	window    time.Duration
	hits      map[string][]time.Time
	lastSweep time.Time
	// now 可在测试中替换，生产固定为 time.Now。
	now func() time.Time
}

// NewMemoryLimiter 创建限流器。limit <= 0 时恒放行（测试与"关掉限流"用）。
func NewMemoryLimiter(limit int, window time.Duration) *MemoryLimiter {
	return &MemoryLimiter{
		limit:  limit,
		window: window,
		hits:   make(map[string][]time.Time),
		now:    time.Now,
	}
}

// Allow 记录一次尝试并返回是否放行，以及拒绝时的建议等待时间。
func (l *MemoryLimiter) Allow(_ context.Context, key string) (bool, time.Duration) {
	if l.limit <= 0 {
		return true, 0
	}
	if key == "" {
		key = "unknown"
	}
	now := l.clock()

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.hits == nil {
		l.hits = make(map[string][]time.Time)
	}

	// 每分钟顺手清一次过期 key。清理是 O(窗口内活跃 IP 数)，很小；
	// 不做的话，长期运行会把每个扫过的 IP 永久留在内存里。
	if l.lastSweep.IsZero() || now.Sub(l.lastSweep) >= memoryLimiterSweepInterval {
		for k, hits := range l.hits {
			if len(hits) == 0 || now.Sub(hits[len(hits)-1]) >= l.window {
				delete(l.hits, k)
			}
		}
		l.lastSweep = now
	}

	hits := l.hits[key]

	// 丢掉滑出窗口的旧记录。
	first := 0
	for first < len(hits) && now.Sub(hits[first]) >= l.window {
		first++
	}
	if first > 0 {
		hits = hits[first:]
	}

	// 窗口内已满：拒绝，等待最老一条过期。
	if len(hits) >= l.limit {
		l.hits[key] = hits
		retry := hits[0].Add(l.window).Sub(now)
		if retry < 0 {
			retry = 0
		}
		return false, retry
	}

	// 未满：记录本次并放行。
	l.hits[key] = append(hits, now)
	return true, 0
}

// Reset 丢弃当前进程内的所有计数。
//
// Redis 恢复后调用：降级期间累积的旧窗口不应影响下一次故障后的额度。
func (l *MemoryLimiter) Reset() {
	l.mu.Lock()
	clear(l.hits)
	l.lastSweep = time.Time{}
	l.mu.Unlock()
}

func (l *MemoryLimiter) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}
