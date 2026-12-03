package service

import (
	"context"
	"testing"
	"time"
)

func TestLimiterBurstRefillCapacityAndEviction(t *testing.T) {
	limiter := newLimiter(2, 2, 2, 2*time.Second)
	start := time.Unix(0, 0)
	steps := []struct {
		client string
		after  time.Duration
		want   time.Duration
	}{
		{"a", 0, 0},
		{"a", 0, 0},
		{"a", 0, 500 * time.Millisecond},
		{"a", 250 * time.Millisecond, 250 * time.Millisecond},
		{"a", 500 * time.Millisecond, 0},
		{"b", 500 * time.Millisecond, 0},
		{"c", 500 * time.Millisecond, 2 * time.Second},
	}
	for i, step := range steps {
		if got := limiter.retryAfter(step.client, start.Add(step.after)); got != step.want {
			t.Fatalf("step %d for client %s got %s, want %s", i, step.client, got, step.want)
		}
	}
	limiter.evictIdle(start.Add(2500 * time.Millisecond))
	if got := limiter.retryAfter("c", start.Add(2500*time.Millisecond)); got != 0 {
		t.Fatalf("new client still blocked after eviction, retry after %s", got)
	}
}

func TestLimiterCleanupEvictsAndStops(t *testing.T) {
	limiter := newLimiter(1, 1, 1, 20*time.Millisecond)
	limiter.retryAfter("a", time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		limiter.cleanup(ctx)
	}()

	deadline := time.Now().Add(time.Second)
	for limiter.retryAfter("b", time.Now()) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("cleanup did not free an idle slot")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not stop")
	}
}
