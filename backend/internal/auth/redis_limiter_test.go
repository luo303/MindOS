package auth

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

func newMiniredisClient(t *testing.T, server *miniredis.Miniredis) *redis.Client {
	t.Helper()
	client := redis.NewClient(&redis.Options{
		Addr:         server.Addr(),
		DialTimeout:  100 * time.Millisecond,
		ReadTimeout:  200 * time.Millisecond,
		WriteTimeout: 200 * time.Millisecond,
		MaxRetries:   0,
	})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestRedisLimiterSlidingWindow(t *testing.T) {
	server := miniredis.RunT(t)
	client := newMiniredisClient(t, server)
	limiter := NewRedisLimiter(client, "test-"+uuid.NewString(), 2, time.Minute, nil, zap.NewNop())
	key := limiter.key("1.2.3.4")

	for i := 0; i < 2; i++ {
		if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); !allowed {
			t.Fatalf("attempt %d should pass", i+1)
		}
	}
	if got := client.ZCard(t.Context(), key).Val(); got != 2 {
		t.Fatalf("zset size = %d, want 2 unique members", got)
	}
	if ttl := server.TTL(key); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("TTL = %v, want (0, 1m]", ttl)
	}

	allowed, retryAfter := limiter.Allow(t.Context(), "1.2.3.4")
	if allowed {
		t.Fatal("third attempt within the window should be rejected")
	}
	if retryAfter <= 0 || retryAfter > time.Minute {
		t.Fatalf("retryAfter = %v, want a duration within the window", retryAfter)
	}
	if got := client.ZCard(t.Context(), key).Val(); got != 2 {
		t.Fatalf("rejected attempt changed zset size to %d", got)
	}

	if allowed, _ := limiter.Allow(t.Context(), "5.6.7.8"); !allowed {
		t.Fatal("a different key should have its own window")
	}

	// 窗口尚未结束时仍拒绝。
	server.FastForward(30 * time.Second)
	if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); allowed {
		t.Fatal("attempt should still be rejected before the window empties")
	}

	// TTL 到期后 key 消失，下一次重新放行。
	server.FastForward(31 * time.Second)
	if server.Exists(key) {
		t.Fatal("rate limit key should expire with its TTL")
	}
	if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); !allowed {
		t.Fatal("attempt should pass after the window expires")
	}
}

func TestRedisLimiterRetainsNewerAttemptsWhenOldestExpires(t *testing.T) {
	server := miniredis.RunT(t)
	client := newMiniredisClient(t, server)
	limiter := NewRedisLimiter(client, "login", 2, time.Minute, nil, zap.NewNop())
	const ip = "192.0.2.10"
	const step = 30 * time.Second
	start := time.Unix(1_700_000_000, 0)

	for i := range 3 {
		elapsed := time.Duration(i) * step
		if i > 0 {
			server.FastForward(step) // 只推进键的 TTL，不改变 Redis TIME。
		}
		server.SetTime(start.Add(elapsed))
		if allowed, _ := limiter.Allow(t.Context(), ip); !allowed {
			t.Fatalf("attempt at t=%v should pass", elapsed)
		}
	}

	// t=60s 时 t=0s 的记录已滑出，但 t=30s 的记录仍占一个额度。
	if allowed, retryAfter := limiter.Allow(t.Context(), ip); allowed || retryAfter != step {
		t.Fatalf("second attempt at t=60s = (%v, %v), want (false, %v)", allowed, retryAfter, step)
	}
}

func TestRedisLimiterDoesNotWriteFallbackOnHappyPath(t *testing.T) {
	server := miniredis.RunT(t)
	client := newMiniredisClient(t, server)
	limiter := NewRedisLimiter(client, "login", 2, time.Minute, nil, zap.NewNop())

	for i := 0; i < 2; i++ {
		if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); !allowed {
			t.Fatalf("attempt %d should pass", i+1)
		}
	}
	// Redis 拒绝的请求同样不应写兜底窗口。
	if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); allowed {
		t.Fatal("third attempt should be rejected by Redis")
	}

	limiter.fallback.mu.Lock()
	fallbackKeys := len(limiter.fallback.hits)
	limiter.fallback.mu.Unlock()
	if fallbackKeys != 0 {
		t.Fatalf("fallback keys = %d, want 0 on the healthy path", fallbackKeys)
	}
}

func TestRedisLimiterFallsBackWhenRedisUnavailable(t *testing.T) {
	server := miniredis.RunT(t)
	client := newMiniredisClient(t, server)
	breaker := newRedisBreaker(zap.NewNop())
	limiter := NewRedisLimiter(client, "login", 2, time.Minute, breaker, zap.NewNop())

	server.Close()

	if allowed, _ := limiter.Allow(t.Context(), "9.9.9.9"); !allowed {
		t.Fatal("fallback should allow the first attempt")
	}
	if allowed, _ := limiter.Allow(t.Context(), "9.9.9.9"); !allowed {
		t.Fatal("fallback should allow the second attempt")
	}
	allowed, retryAfter := limiter.Allow(t.Context(), "9.9.9.9")
	if allowed {
		t.Fatal("fallback should still enforce the limit")
	}
	if retryAfter <= 0 {
		t.Fatalf("retryAfter = %v, want a positive duration", retryAfter)
	}

	state, _, _ := breaker.stateSnapshot()
	if state != breakerOpen {
		t.Fatalf("breaker state = %v, want open after repeated failures", state)
	}
}

func TestRedisLimiterRecoversAndResetsFallback(t *testing.T) {
	clock := newTestClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))
	breaker := newRedisBreaker(zap.NewNop())
	breaker.now = clock.Now
	client := &fakeEvaler{err: errors.New("redis down")}
	limiter := NewRedisLimiter(client, "login", 2, time.Minute, breaker, zap.NewNop())

	// 前两次失败后走内存兜底；第三次时熔断打开，内存也已满。
	for i := 0; i < 2; i++ {
		if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
			t.Fatalf("fallback attempt %d should pass", i+1)
		}
	}
	if allowed, _ := limiter.Allow(t.Context(), "ip"); allowed {
		t.Fatal("fallback should reject the third attempt")
	}
	if state, _, _ := breaker.stateSnapshot(); state != breakerOpen {
		t.Fatalf("breaker state = %v, want open", state)
	}
	if got := client.callCount(); got != 3 {
		t.Fatalf("redis calls = %d, want 3", got)
	}

	// 冷却后探测成功，关闭熔断并清空降级期间的旧计数。
	client.set(nil, []any{int64(1), int64(0)})
	clock.Advance(breakerCooldown)
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("probe request should pass")
	}
	if state, _, _ := breaker.stateSnapshot(); state != breakerClosed {
		t.Fatalf("breaker state = %v, want closed after successful probe", state)
	}

	// 再次故障时 fallback 应为空：旧计数没有被保留。
	client.set(errors.New("redis down again"), nil)
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("fallback should start from a clean window after recovery")
	}
}

func TestRedisLimiterRedisTimeoutFallsBack(t *testing.T) {
	client := &fakeEvaler{delay: 2 * time.Second}
	limiter := NewRedisLimiter(client, "login", 2, time.Minute, newRedisBreaker(zap.NewNop()), zap.NewNop())

	start := time.Now()
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("timeout should fall back to memory and allow the first attempt")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("limiter waited %v, want about the 500ms Redis timeout", elapsed)
	}
}

// TestRedisLimiterIntegration 使用真实 Redis 验证 Lua、TTL 和原子计数；
// 未设置 MINDOS_TEST_REDIS_ADDR 时跳过。
func TestRedisLimiterIntegration(t *testing.T) {
	addr := os.Getenv("MINDOS_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("MINDOS_TEST_REDIS_ADDR not set")
	}
	db := 0
	if raw := os.Getenv("MINDOS_TEST_REDIS_DB"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("MINDOS_TEST_REDIS_DB = %q: %v", raw, err)
		}
		db = n
	}
	client := redis.NewClient(&redis.Options{
		Addr:        addr,
		DB:          db,
		DialTimeout: time.Second,
	})
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("ping redis: %v", err)
	}

	scope := "integration-" + uuid.NewString()
	limiter := NewRedisLimiter(client, scope, 2, 300*time.Millisecond, nil, zap.NewNop())
	key := limiter.key("127.0.0.1")
	t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })

	for i := 0; i < 2; i++ {
		if allowed, _ := limiter.Allow(t.Context(), "127.0.0.1"); !allowed {
			t.Fatalf("attempt %d should pass", i+1)
		}
	}
	if allowed, retryAfter := limiter.Allow(t.Context(), "127.0.0.1"); allowed || retryAfter <= 0 {
		t.Fatalf("third attempt = (%v, %v), want rejected with positive retry", allowed, retryAfter)
	}
	time.Sleep(350 * time.Millisecond)
	if allowed, _ := limiter.Allow(t.Context(), "127.0.0.1"); !allowed {
		t.Fatal("attempt should pass after the real Redis window expires")
	}

	// 并发下 Lua 脚本必须保持原子性，放行数不能超过额度。
	limit := 5
	const callers = 40
	concurrent := NewRedisLimiter(client, scope+"-concurrent", limit, time.Minute, nil, zap.NewNop())
	concurrentKey := concurrent.key("127.0.0.1")
	t.Cleanup(func() { _ = client.Del(context.Background(), concurrentKey).Err() })

	var allowed atomic.Int64
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			if ok, _ := concurrent.Allow(context.Background(), "127.0.0.1"); ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != int64(limit) {
		t.Fatalf("concurrent allowed = %d, want %d", got, limit)
	}
}
