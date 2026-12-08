package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type pinger struct {
	calls atomic.Int32
	ping  func(context.Context) error
}

func (p *pinger) Ping(ctx context.Context) error {
	p.calls.Add(1)
	return p.ping(ctx)
}

func TestHealthLiveDoesNotTouchDependencies(t *testing.T) {
	checker := &pinger{ping: func(context.Context) error {
		return errors.New("must not be called")
	}}
	mux := http.NewServeMux()
	RegisterHealth(mux, slog.New(slog.DiscardHandler), checker, HealthOptions{})
	var logs bytes.Buffer
	res := httptest.NewRecorder()
	Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 1<<20).
		ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/health/live", nil))

	if res.Code != http.StatusOK || res.Body.String() != "{\"status\":\"ok\"}\n" {
		t.Fatalf("live = %d %q", res.Code, res.Body)
	}
	if got := res.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := res.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := res.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if checker.calls.Load() != 0 {
		t.Fatal("liveness probe touched the database")
	}
	if logs.Len() != 0 {
		t.Fatalf("successful probe was access-logged: %s", &logs)
	}
}

func TestHealthReady(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pingErr    error
		wantStatus int
	}{
		{name: "ready", wantStatus: http.StatusOK},
		{name: "not ready", pingErr: errors.New("dial private-host:5432 user=app_runtime failed"), wantStatus: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checker := &pinger{ping: func(context.Context) error { return tc.pingErr }}
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			mux := http.NewServeMux()
			RegisterHealth(mux, logger, checker, HealthOptions{})
			res := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/health/ready?token=SECRET", nil)
			req.Header.Set("X-Request-ID", "probe_123")
			Handler(mux, logger, 1<<20).ServeHTTP(res, req)

			if res.Code != tc.wantStatus {
				t.Fatalf("ready = %d, want %d", res.Code, tc.wantStatus)
			}
			if res.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing Cache-Control: no-store")
			}
			if checker.calls.Load() != 1 {
				t.Fatalf("ping calls = %d, want 1", checker.calls.Load())
			}
			if tc.pingErr == nil {
				if res.Body.String() != "{\"status\":\"ok\"}\n" {
					t.Fatalf("ready body = %q", res.Body)
				}
				return
			}
			var payload struct {
				Error struct {
					Code, Message, RequestID string
					Details                  map[string]any
				}
			}
			if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Error.Code != "NOT_READY" || payload.Error.Message == "" ||
				payload.Error.RequestID != "probe_123" || payload.Error.Details == nil {
				t.Fatalf("unexpected error envelope: %s", res.Body)
			}
			for _, private := range []string{"private-host", "app_runtime", "dial ", "SECRET"} {
				if strings.Contains(res.Body.String(), private) || strings.Contains(logs.String(), private) {
					t.Fatalf("readiness failure leaked %q", private)
				}
			}
			if !strings.Contains(logs.String(), `"msg":"readiness check failed"`) ||
				!strings.Contains(logs.String(), `"error_type":"*errors.errorString"`) {
				t.Fatalf("missing generic readiness failure log: %s", &logs)
			}
			if !strings.Contains(logs.String(), `"status":503`) {
				t.Fatalf("failed probe was not access-logged: %s", &logs)
			}
		})
	}
}

func TestHealthReadyBoundsPing(t *testing.T) {
	checker := &pinger{ping: func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("readiness ping has no deadline")
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	mux := http.NewServeMux()
	RegisterHealth(mux, slog.New(slog.DiscardHandler), checker, HealthOptions{Timeout: 25 * time.Millisecond})
	res := httptest.NewRecorder()
	start := time.Now()
	Handler(mux, slog.New(slog.DiscardHandler), 1<<20).
		ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("readiness probe was not bounded: %v", elapsed)
	}
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", res.Code)
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestReadinessCachesResult(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	checker := &pinger{ping: func(context.Context) error { return nil }}
	ready := &readiness{checker: checker, timeout: time.Second, ttl: time.Second, now: c.now}
	ctx := context.Background()
	if err, led := ready.check(ctx); err != nil || !led {
		t.Fatalf("first check = (%v, led=%t), want leader", err, led)
	}
	if err, led := ready.check(ctx); err != nil || led {
		t.Fatalf("cached check = (%v, led=%t), want cache hit", err, led)
	}
	if got := checker.calls.Load(); got != 1 {
		t.Fatalf("ping calls within TTL = %d, want 1", got)
	}
	c.advance(2 * time.Second)
	if err, led := ready.check(ctx); err != nil || !led {
		t.Fatalf("check after TTL = (%v, led=%t), want leader", err, led)
	}
	if got := checker.calls.Load(); got != 2 {
		t.Fatalf("ping calls after TTL = %d, want 2", got)
	}
}

func TestReadinessCallerCancellationDoesNotAbortProbe(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	checker := &pinger{ping: func(context.Context) error {
		once.Do(func() { close(entered) })
		<-release
		return nil
	}}
	ready := &readiness{checker: checker, timeout: time.Second, ttl: time.Second, now: c.now}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	err, led := ready.check(canceled)
	if !errors.Is(err, context.Canceled) || !led {
		t.Fatalf("cancelled leader = (%v, led=%t), want context.Canceled", err, led)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancelled leader did not return promptly: %v", elapsed)
	}

	<-entered
	close(release)
	if err, led := ready.check(context.Background()); err != nil || led {
		t.Fatalf("follow-up check = (%v, led=%t), want the cached probe result", err, led)
	}
	if got := checker.calls.Load(); got != 1 {
		t.Fatalf("ping calls = %d, want 1; cancellation aborted or uncached the probe", got)
	}
}

func TestReadinessCancelledWaiterReturnsPromptly(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	checker := &pinger{ping: func(context.Context) error {
		once.Do(func() { close(entered) })
		<-release
		return nil
	}}
	ready := &readiness{checker: checker, timeout: time.Second, ttl: time.Second, now: c.now}

	leader := make(chan error, 1)
	go func() {
		err, _ := ready.check(context.Background())
		leader <- err
	}()
	<-entered

	waiterCtx, cancelWaiter := context.WithCancel(context.Background())
	cancelWaiter()
	start := time.Now()
	err, led := ready.check(waiterCtx)
	if !errors.Is(err, context.Canceled) || led {
		t.Fatalf("cancelled waiter = (%v, led=%t), want context.Canceled", err, led)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("cancelled waiter did not return promptly: %v", elapsed)
	}

	close(release)
	if err := <-leader; err != nil {
		t.Fatal(err)
	}
	if got := checker.calls.Load(); got != 1 {
		t.Fatalf("ping calls = %d, want 1", got)
	}
}

func TestReadinessCollapsesConcurrentProbes(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	checker := &pinger{ping: func(context.Context) error {
		once.Do(func() { close(entered) })
		<-release
		return nil
	}}
	ready := &readiness{checker: checker, timeout: time.Second, ttl: time.Second, now: c.now}

	const probes = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	var leaders atomic.Int32
	for range probes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err, led := ready.check(context.Background())
			if err != nil {
				t.Error(err)
			}
			if led {
				leaders.Add(1)
			}
		}()
	}
	close(start)
	<-entered
	close(release)
	wg.Wait()
	if got := checker.calls.Load(); got != 1 {
		t.Fatalf("concurrent probes reached the database %d times, want 1", got)
	}
	if got := leaders.Load(); got != 1 {
		t.Fatalf("probe leaders = %d, want 1", got)
	}
}

func TestHealthReadyLogsOnlyProbeLeader(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	checker := &pinger{ping: func(context.Context) error {
		return errors.New("private failure detail")
	}}
	ready := &readiness{checker: checker, timeout: time.Second, ttl: time.Second, now: c.now}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	mux := http.NewServeMux()
	registerHealth(mux, logger, ready)
	handler := Handler(mux, logger, 1<<20)

	for range 2 {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
		if res.Code != http.StatusServiceUnavailable {
			t.Fatalf("ready = %d, want 503", res.Code)
		}
	}
	if got := strings.Count(logs.String(), "readiness check failed"); got != 1 {
		t.Fatalf("readiness WARN logs = %d, want 1 (leader only): %s", got, &logs)
	}
	if got := strings.Count(logs.String(), `"status":503`); got != 2 {
		t.Fatalf("failed access-log entries = %d, want 2: %s", got, &logs)
	}
}
