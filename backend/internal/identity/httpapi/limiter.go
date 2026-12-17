package httpapi

import (
	"container/list"
	"net"
	"net/netip"
	"sync"
	"time"
)

const (
	ipLimit    = 20
	ipWindow   = 15 * time.Minute
	ipCapacity = 4096
)

type rateBucket[K comparable] struct {
	key   K
	until time.Time
	count int
}

type keyedLimiter[K comparable] struct {
	mu          sync.Mutex
	buckets     map[K]*rateBucket[K]
	expirations list.List
}

func newKeyedLimiter[K comparable]() *keyedLimiter[K] {
	return &keyedLimiter[K]{buckets: make(map[K]*rateBucket[K])}
}

type ipLimiter struct {
	*keyedLimiter[netip.Addr]
}

func newIPLimiter() *ipLimiter {
	return &ipLimiter{newKeyedLimiter[netip.Addr]()}
}

func (l *ipLimiter) attempt(remote string, now time.Time) time.Duration {
	host, _, _ := net.SplitHostPort(remote)
	ip, _ := netip.ParseAddr(host)
	ip = ip.WithZone("").Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	return l.keyedLimiter.attempt(ip, now)
}

func (l *keyedLimiter[K]) attempt(key K, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	for front := l.expirations.Front(); front != nil; front = l.expirations.Front() {
		bucket := front.Value.(*rateBucket[K])
		if bucket.until.After(now) {
			break
		}
		delete(l.buckets, bucket.key)
		l.expirations.Remove(front)
	}
	if bucket, exists := l.buckets[key]; exists {
		if bucket.count >= ipLimit {
			return bucket.until.Sub(now)
		}
		bucket.count++
		return 0
	}
	if len(l.buckets) == ipCapacity {
		return l.expirations.Front().Value.(*rateBucket[K]).until.Sub(now)
	}
	bucket := &rateBucket[K]{key: key, until: now.Add(ipWindow), count: 1}
	l.buckets[key] = bucket
	l.expirations.PushBack(bucket)
	return 0
}

type globalLimiter struct {
	mu    sync.Mutex
	limit int
	count int
	until time.Time
}

func (l *globalLimiter) attempt(now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.until) {
		l.until = now.Add(ipWindow)
		l.count = 0
	}
	if l.count >= l.limit {
		return l.until.Sub(now)
	}
	l.count++
	return 0
}
