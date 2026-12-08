package httpx

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// PingChecker is the narrow dependency the readiness probe needs.
type PingChecker interface {
	Ping(context.Context) error
}

// HealthOptions bounds the readiness probe. Zero values use 1s.
type HealthOptions struct {
	// Timeout bounds each database ping.
	Timeout time.Duration
	// CacheTTL reuses the last result for this long. It also collapses
	// concurrent probes into a single in-flight ping.
	CacheTTL time.Duration
}

const defaultHealthInterval = time.Second

// RegisterHealth mounts GET /health/live and GET /health/ready on mux.
// They live outside /api because they are operational endpoints, not part of
// the public contract.
func RegisterHealth(mux *http.ServeMux, logger *slog.Logger, checker PingChecker, opts HealthOptions) {
	if opts.Timeout <= 0 {
		opts.Timeout = defaultHealthInterval
	}
	if opts.CacheTTL <= 0 {
		opts.CacheTTL = defaultHealthInterval
	}
	registerHealth(mux, logger, &readiness{
		checker: checker,
		timeout: opts.Timeout,
		ttl:     opts.CacheTTL,
		now:     time.Now,
	})
}

func registerHealth(mux *http.ServeMux, logger *slog.Logger, ready *readiness) {
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, _ *http.Request) {
		writeHealth(w, http.StatusOK)
	})
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		err, led := ready.check(r.Context())
		if err != nil {
			// The underlying error may contain a host, user or driver detail.
			// Only its type is safe to record, and only the request that ran
			// the probe reports it; cache hits and waiters stay quiet.
			if led {
				logger.Warn("readiness check failed", "error_type", fmt.Sprintf("%T", err),
					"request_id", h.Get("X-Request-ID"))
			}
			writeError(w, http.StatusServiceUnavailable, "NOT_READY", "Servicio no disponible.")
			return
		}
		writeHealth(w, http.StatusOK)
	})
}

func writeHealth(w http.ResponseWriter, status int) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
}

// readiness caches the last probe result for a short TTL. Concurrent probes
// share one in-flight ping through a channel, so a burst performs at most one
// database round trip and a cancelled waiter cannot abort the probe.
type readiness struct {
	checker PingChecker
	timeout time.Duration
	ttl     time.Duration
	now     func() time.Time

	mu       sync.Mutex
	checked  time.Time
	err      error
	valid    bool
	inflight *probe
}

// probe is a single shared ping. err is written once, before done is closed.
type probe struct {
	done chan struct{}
	err  error
}

func (p *probe) wait(ctx context.Context) error {
	select {
	case <-p.done:
		return p.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// check returns the probe result and whether this caller led the probe.
func (r *readiness) check(ctx context.Context) (error, bool) {
	r.mu.Lock()
	if r.valid && r.now().Sub(r.checked) < r.ttl {
		err := r.err
		r.mu.Unlock()
		return err, false
	}
	if pending := r.inflight; pending != nil {
		r.mu.Unlock()
		return pending.wait(ctx), false
	}
	pending := &probe{done: make(chan struct{})}
	r.inflight = pending
	r.mu.Unlock()

	go func() {
		// The probe outlives the request that triggered it: a cancelled
		// caller must not abort the shared ping or prevent caching.
		pingCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.timeout)
		defer cancel()
		err := r.checker.Ping(pingCtx)

		r.mu.Lock()
		r.err, r.checked, r.valid = err, r.now(), true
		r.inflight = nil
		r.mu.Unlock()

		pending.err = err
		close(pending.done)
	}()
	return pending.wait(ctx), true
}
