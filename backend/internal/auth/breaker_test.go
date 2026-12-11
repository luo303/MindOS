package auth

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// testClock 供熔断器和内存限流器的测试推进时间。
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(now time.Time) *testClock {
	return &testClock{now: now}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// fakeEvaler 只实现 RedisLimiter 需要的 Eval，用来模拟连接失败、超时和异常返回值。
type fakeEvaler struct {
	mu     sync.Mutex
	calls  int
	err    error
	result []any
	delay  time.Duration
}

func (f *fakeEvaler) Eval(ctx context.Context, _ string, _ []string, _ ...any) *redis.Cmd {
	f.mu.Lock()
	f.calls++
	err := f.err
	result := f.result
	delay := f.delay
	f.mu.Unlock()

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			if err == nil {
				err = ctx.Err()
			}
		}
	}

	cmd := redis.NewCmd(ctx)
	switch {
	case err != nil:
		cmd.SetErr(err)
	case result != nil:
		cmd.SetVal(result)
	default:
		cmd.SetVal([]any{int64(1), int64(0)})
	}
	return cmd
}

func (f *fakeEvaler) set(err error, result []any) {
	f.mu.Lock()
	f.err, f.result = err, result
	f.mu.Unlock()
}

func (f *fakeEvaler) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (b *redisBreaker) stateSnapshot() (breakerState, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state, b.failures, b.probing
}

func TestRedisBreakerOpensHalfOpensAndRecovers(t *testing.T) {
	clock := newTestClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))
	breaker := newRedisBreaker(zap.NewNop())
	breaker.now = clock.Now
	down := errors.New("redis down")

	for i := 0; i < breakerFailureThreshold; i++ {
		if !breaker.allow() {
			t.Fatalf("call %d: closed breaker should allow", i+1)
		}
		breaker.done(down)
	}
	state, failures, _ := breaker.stateSnapshot()
	if state != breakerOpen || failures != breakerFailureThreshold {
		t.Fatalf("state = %v failures = %d, want open/%d", state, failures, breakerFailureThreshold)
	}
	if breaker.allow() {
		t.Fatal("open breaker must reject during cooldown")
	}

	clock.Advance(breakerCooldown - time.Second)
	if breaker.allow() {
		t.Fatal("breaker must stay open before cooldown ends")
	}

	clock.Advance(time.Second)
	if !breaker.allow() {
		t.Fatal("cooldown expiry should let one probe through")
	}
	if breaker.allow() {
		t.Fatal("half-open must allow only one probe at a time")
	}

	// 探测失败：重新打开并重新计时。
	breaker.done(down)
	state, _, _ = breaker.stateSnapshot()
	if state != breakerOpen {
		t.Fatalf("state = %v, want open after failed probe", state)
	}
	if breaker.allow() {
		t.Fatal("failed probe should restart the cooldown")
	}

	// 下一次探测成功：关闭熔断并清零失败计数。
	clock.Advance(breakerCooldown)
	if !breaker.allow() {
		t.Fatal("second cooldown should let a probe through")
	}
	breaker.done(nil)
	state, failures, probing := breaker.stateSnapshot()
	if state != breakerClosed || failures != 0 || probing {
		t.Fatalf("state = %v failures = %d probing = %v, want closed/0/false", state, failures, probing)
	}
	if !breaker.allow() {
		t.Fatal("closed breaker should allow requests")
	}
}

func TestRedisBreakerCanceledProbeDoesNotTrip(t *testing.T) {
	clock := newTestClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))
	breaker := newRedisBreaker(zap.NewNop())
	breaker.now = clock.Now
	down := errors.New("redis down")
	for i := 0; i < breakerFailureThreshold; i++ {
		breaker.allow()
		breaker.done(down)
	}

	clock.Advance(breakerCooldown)
	if !breaker.allow() {
		t.Fatal("cooldown should allow a probe")
	}
	breaker.done(context.Canceled)

	state, _, probing := breaker.stateSnapshot()
	if state != breakerHalfOpen || probing {
		t.Fatalf("state = %v probing = %v, want half-open/false", state, probing)
	}
	if !breaker.allow() {
		t.Fatal("canceled probe should release the slot for the next request")
	}
}

func TestRedisBreakerHalfOpenConcurrentProbeOnlyOne(t *testing.T) {
	clock := newTestClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))
	breaker := newRedisBreaker(zap.NewNop())
	breaker.now = clock.Now
	down := errors.New("redis down")
	for i := 0; i < breakerFailureThreshold; i++ {
		breaker.allow()
		breaker.done(down)
	}
	clock.Advance(breakerCooldown)

	const callers = 50
	var probes atomic.Int64
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer wg.Done()
			if breaker.allow() {
				probes.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := probes.Load(); got != 1 {
		t.Fatalf("half-open probes = %d, want 1", got)
	}
}
