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

type ipBucket struct {
	host  netip.Addr
	until time.Time
	count int
}

type ipLimiter struct {
	mu          sync.Mutex
	buckets     map[netip.Addr]*ipBucket
	expirations list.List
}

func newIPLimiter() *ipLimiter {
	return &ipLimiter{buckets: make(map[netip.Addr]*ipBucket)}
}

func (l *ipLimiter) attempt(remote string, now time.Time) time.Duration {
	host, _, _ := net.SplitHostPort(remote)
	ip, _ := netip.ParseAddr(host)
	ip = ip.WithZone("").Unmap()
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for front := l.expirations.Front(); front != nil; front = l.expirations.Front() {
		bucket := front.Value.(*ipBucket)
		if bucket.until.After(now) {
			break
		}
		delete(l.buckets, bucket.host)
		l.expirations.Remove(front)
	}
	if bucket, exists := l.buckets[ip]; exists {
		if bucket.count >= ipLimit {
			return bucket.until.Sub(now)
		}
		bucket.count++
		return 0
	}
	if len(l.buckets) == ipCapacity {
		return l.expirations.Front().Value.(*ipBucket).until.Sub(now)
	}
	bucket := &ipBucket{host: ip, until: now.Add(ipWindow), count: 1}
	l.buckets[ip] = bucket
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
