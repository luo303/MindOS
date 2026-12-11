package auth

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemoryLimiterSlidingWindow(t *testing.T) {
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	current := base
	limiter := NewMemoryLimiter(2, time.Minute)
	limiter.now = func() time.Time { return current }

	if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); !allowed {
		t.Fatal("first attempt should pass")
	}
	current = base.Add(10 * time.Second)
	if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); !allowed {
		t.Fatal("second attempt should pass")
	}

	// 第 3 次在窗口内被拒绝；最老一条在 t+60s 过期。
	current = base.Add(20 * time.Second)
	allowed, retryAfter := limiter.Allow(t.Context(), "1.2.3.4")
	if allowed {
		t.Fatal("third attempt within the window should be rejected")
	}
	if retryAfter != 40*time.Second {
		t.Fatalf("retryAfter = %v, want 40s", retryAfter)
	}

	// 另一个 IP 使用独立窗口。
	if allowed, _ := limiter.Allow(t.Context(), "5.6.7.8"); !allowed {
		t.Fatal("a different key should have its own window")
	}

	// 第一条滑出窗口后，重新放行。
	current = base.Add(60 * time.Second)
	if allowed, _ := limiter.Allow(t.Context(), "1.2.3.4"); !allowed {
		t.Fatal("an attempt should pass after the oldest one leaves the window")
	}
}

func TestMemoryLimiterBoundaryDoesNotDoubleAllow(t *testing.T) {
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	current := base
	limiter := NewMemoryLimiter(2, time.Minute)
	limiter.now = func() time.Time { return current }

	// t=0 和 t=59s 各一次。固定窗口在 t=60s 重置，t=61s 会再放行两次；
	// 滑动窗口只丢掉 t=0 那条，t=59s 仍在窗口内，所以 t=61s 只能再放行一次。
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("first attempt should pass")
	}
	current = base.Add(59 * time.Second)
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("second attempt should pass")
	}

	current = base.Add(61 * time.Second)
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("first attempt after the boundary should pass")
	}
	if allowed, _ := limiter.Allow(t.Context(), "ip"); allowed {
		t.Fatal("sliding window should reject a second attempt after the boundary")
	}
}

func TestMemoryLimiterDisabledNeverBlocks(t *testing.T) {
	limiter := NewMemoryLimiter(0, time.Minute)
	for i := 0; i < 100; i++ {
		if allowed, _ := limiter.Allow(t.Context(), "x"); !allowed {
			t.Fatal("limit 0 should never block")
		}
	}
}

func TestMemoryLimiterSweepsExpiredKeys(t *testing.T) {
	base := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	current := base
	limiter := NewMemoryLimiter(10, time.Minute)
	limiter.now = func() time.Time { return current }

	if allowed, _ := limiter.Allow(t.Context(), "old"); !allowed {
		t.Fatal("seed attempt should pass")
	}

	current = base.Add(61 * time.Second)
	if allowed, _ := limiter.Allow(t.Context(), "new"); !allowed {
		t.Fatal("new attempt should pass")
	}

	limiter.mu.Lock()
	_, oldExists := limiter.hits["old"]
	limiter.mu.Unlock()
	if oldExists {
		t.Fatal("expired key should be removed by the periodic sweep")
	}
}

func TestMemoryLimiterReset(t *testing.T) {
	limiter := NewMemoryLimiter(2, time.Minute)
	for i := 0; i < 2; i++ {
		if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
			t.Fatalf("attempt %d should pass", i+1)
		}
	}
	if allowed, _ := limiter.Allow(t.Context(), "ip"); allowed {
		t.Fatal("third attempt should be rejected before reset")
	}

	limiter.Reset()
	if allowed, _ := limiter.Allow(t.Context(), "ip"); !allowed {
		t.Fatal("reset should clear the window")
	}
}

func TestMemoryLimiterConcurrentAllowNeverExceedsLimit(t *testing.T) {
	const (
		limit   = 10
		callers = 100
	)
	limiter := NewMemoryLimiter(limit, time.Minute)

	var allowed atomic.Int64
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			if ok, _ := limiter.Allow(context.Background(), "ip"); ok {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != limit {
		t.Fatalf("allowed = %d, want %d", got, limit)
	}
}
