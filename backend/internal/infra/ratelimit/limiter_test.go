package ratelimit

import (
	"testing"
	"time"
)

func TestLimiterWindowAndKeys(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	limiter := New[string](2, time.Minute, 4, clock)

	if delay := limiter.Attempt("alice"); delay != 0 {
		t.Fatalf("first attempt rejected: %v", delay)
	}
	if delay := limiter.Attempt("alice"); delay != 0 {
		t.Fatalf("second attempt rejected: %v", delay)
	}
	if delay := limiter.Attempt("alice"); delay != time.Minute {
		t.Fatalf("limited attempt delay = %v, want %v", delay, time.Minute)
	}
	if delay := limiter.Attempt("bob"); delay != 0 {
		t.Fatalf("isolated key was rejected: %v", delay)
	}
	now = now.Add(30 * time.Second)
	if delay := limiter.Attempt("alice"); delay != 30*time.Second {
		t.Fatalf("remaining window delay = %v, want 30s", delay)
	}
	now = now.Add(30 * time.Second)
	if delay := limiter.Attempt("alice"); delay != 0 {
		t.Fatalf("attempt after window reset rejected: %v", delay)
	}
	if delay := limiter.AttemptAt("alice", now); delay != 0 {
		t.Fatalf("second attempt in new window rejected: %v", delay)
	}
	if delay := limiter.AttemptAt("alice", now); delay != time.Minute {
		t.Fatalf("new window did not enforce limit: %v", delay)
	}
}

func TestLimiterCapacityAndExpiration(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	limiter := New[int](1, time.Minute, 2, clock)
	if limiter.Attempt(1) != 0 || limiter.Attempt(2) != 0 {
		t.Fatal("limiter rejected before capacity")
	}
	now = now.Add(15 * time.Second)
	if delay := limiter.Attempt(3); delay != 45*time.Second {
		t.Fatalf("capacity delay = %v, want 45s", delay)
	}
	if len(limiter.buckets) != 2 || limiter.expirations.Len() != 2 {
		t.Fatal("capacity was not bounded")
	}
	now = now.Add(45 * time.Second)
	if delay := limiter.Attempt(3); delay != 0 {
		t.Fatalf("expired buckets blocked new key: %v", delay)
	}
	if len(limiter.buckets) != 1 || limiter.expirations.Len() != 1 {
		t.Fatal("expired buckets were retained")
	}
	if delay := limiter.Attempt(1); delay != 0 {
		t.Fatalf("new key shared an expired bucket: %v", delay)
	}
}
