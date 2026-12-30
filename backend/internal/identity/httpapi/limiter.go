package httpapi

import (
	"container/list"
	"net/netip"
	"sync"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/ratelimit"
)

const (
	ipLimit    = 20
	ipWindow   = 15 * time.Minute
	ipCapacity = 4096
)

type keyedLimiter[K comparable] struct {
	limit       int
	mu          sync.Mutex
	buckets     map[K]*ratelimit.Bucket[K]
	expirations list.List
}

func newKeyedLimiter[K comparable]() *keyedLimiter[K] {
	return &keyedLimiter[K]{limit: ipLimit, buckets: make(map[K]*ratelimit.Bucket[K])}
}

type ipLimiter struct {
	*keyedLimiter[netip.Addr]
}

func newIPLimiter() *ipLimiter {
	return &ipLimiter{newKeyedLimiter[netip.Addr]()}
}

func (l *ipLimiter) attempt(ip netip.Addr, now time.Time) time.Duration {
	ip = ip.WithZone("").Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	return l.keyedLimiter.attempt(ip, now)
}

func (l *keyedLimiter[K]) attempt(key K, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return ratelimit.Attempt(l.buckets, &l.expirations, l.limit, ipWindow, ipCapacity, key, now)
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
