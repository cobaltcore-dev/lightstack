package cache

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// newTestCache connects to the local Redis the CI unit-tests job provides and
// skips when none is reachable. Each test gets its own key prefix, and its
// keys are removed afterwards.
func newTestCache(t *testing.T) *Cache {
	t.Helper()
	c, err := NewCache(Config{
		RedisURL:   "redis://127.0.0.1:6379",
		Enabled:    true,
		KeyPrefix:  fmt.Sprintf("cache-test-%s-%d:", t.Name(), time.Now().UnixNano()),
		DefaultTTL: time.Minute,
	})
	if err != nil {
		t.Skipf("no local Redis for the cache tests: %v", err)
	}
	t.Cleanup(func() {
		if err := c.FlushAll(context.Background()); err != nil {
			t.Errorf("cleanup: %v", err)
		}
		_ = c.Close()
	})
	return c
}

func TestSetGetMiss(t *testing.T) {
	c := newTestCache(t)
	ctx := context.Background()

	type value struct{ Name string }
	if err := c.Set(ctx, "k", value{Name: "x"}, 0); err != nil {
		t.Fatalf("Set: %v", err)
	}
	var got value
	if err := c.Get(ctx, "k", &got); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Name != "x" {
		t.Errorf("Get = %+v, want Name x", got)
	}
	if ttl, err := c.GetTTL(ctx, "k"); err != nil || ttl <= 0 || ttl > time.Minute {
		t.Errorf("GetTTL = %v, %v; want the default TTL", ttl, err)
	}
	if err := c.Get(ctx, "absent", &got); !errors.Is(err, ErrCacheMiss) {
		t.Errorf("Get(absent) = %v, want ErrCacheMiss", err)
	}
}

// TestDeletePatternAcrossScanPages: SCAN returns about ten keys a page, so
// 1,500 matching keys take many pages; every one of them must go, and a key
// outside the pattern must stay.
func TestDeletePatternAcrossScanPages(t *testing.T) {
	c := newTestCache(t)
	ctx := context.Background()

	const n = 1500
	pipe := c.client.Pipeline()
	for i := range n {
		pipe.Set(ctx, fmt.Sprintf("%simage:%d", c.prefix, i), "1", time.Minute)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatalf("seeding keys: %v", err)
	}
	if err := c.Set(ctx, "keep:1", "1", 0); err != nil {
		t.Fatalf("Set keep:1: %v", err)
	}

	if err := c.DeletePattern(ctx, "image:*"); err != nil {
		t.Fatalf("DeletePattern: %v", err)
	}

	left, err := c.client.Keys(ctx, c.prefix+"image:*").Result()
	if err != nil {
		t.Fatalf("KEYS: %v", err)
	}
	if len(left) != 0 {
		t.Errorf("DeletePattern left %d of %d matching keys", len(left), n)
	}
	if ok, err := c.Exists(ctx, "keep:1"); err != nil || !ok {
		t.Errorf("Exists(keep:1) = %v, %v; a key outside the pattern was deleted", ok, err)
	}
}

func TestDeletePatternReportsScanError(t *testing.T) {
	c := newTestCache(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := c.DeletePattern(ctx, "image:*")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("DeletePattern(cancelled) = %v, want context.Canceled", err)
	}
}
