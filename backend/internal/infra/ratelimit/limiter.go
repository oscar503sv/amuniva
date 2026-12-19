// Package ratelimit implements bounded in-memory fixed-window limiters.
package ratelimit

import (
	"container/list"
	"sync"
	"time"
)

// Bucket is the per-key fixed-window state. Its fields are private so callers
// interact through Limiter or Attempt.
type Bucket[K comparable] struct {
	key   K
	until time.Time
	count int
}

// Limiter enforces a fixed request window per key with a bounded number of
// active keys. It is safe for concurrent use.
type Limiter[K comparable] struct {
	mu          sync.Mutex
	buckets     map[K]*Bucket[K]
	expirations list.List
	limit       int
	window      time.Duration
	capacity    int
	now         func() time.Time
}

// New creates a limiter allowing limit attempts per window for each key and
// holding at most capacity live keys. A nil clock uses time.Now.
func New[K comparable](limit int, window time.Duration, capacity int, now func() time.Time) *Limiter[K] {
	if limit <= 0 || window <= 0 || capacity <= 0 {
		panic("ratelimit: limit, window and capacity must be positive")
	}
	if now == nil {
		now = time.Now
	}
	return &Limiter[K]{
		buckets:  make(map[K]*Bucket[K]),
		limit:    limit,
		window:   window,
		capacity: capacity,
		now:      now,
	}
}

// Attempt records an attempt for key using the configured clock. It returns
// zero when allowed, or the remaining time until the key's window resets.
func (l *Limiter[K]) Attempt(key K) time.Duration {
	return l.AttemptAt(key, l.now())
}

// AttemptAt records an attempt at the supplied instant. It is useful for
// deterministic tests and for sharing a clock with callers.
func (l *Limiter[K]) AttemptAt(key K, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Attempt(l.buckets, &l.expirations, l.limit, l.window, l.capacity, key, now)
}

// Attempt advances a fixed-window bucket store. Callers sharing the map and
// list must serialize access (for example with a mutex).
func Attempt[K comparable](buckets map[K]*Bucket[K], expirations *list.List, limit int, window time.Duration, capacity int, key K, now time.Time) time.Duration {
	for front := expirations.Front(); front != nil; front = expirations.Front() {
		bucket := front.Value.(*Bucket[K])
		if bucket.until.After(now) {
			break
		}
		delete(buckets, bucket.key)
		expirations.Remove(front)
	}
	if bucket, exists := buckets[key]; exists {
		if bucket.count >= limit {
			return bucket.until.Sub(now)
		}
		bucket.count++
		return 0
	}
	if len(buckets) == capacity {
		return expirations.Front().Value.(*Bucket[K]).until.Sub(now)
	}
	bucket := &Bucket[K]{key: key, until: now.Add(window), count: 1}
	buckets[key] = bucket
	expirations.PushBack(bucket)
	return 0
}
