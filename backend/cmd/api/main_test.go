package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

type fakePool struct {
	*pgxpool.Pool
	ping   func(context.Context) error
	closed bool
}

func (p *fakePool) Ping(ctx context.Context) error { return p.ping(ctx) }
func (p *fakePool) Close()                         { p.closed = true }

func (p *fakePool) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	return nil, errors.New("unexpected database transaction")
}

func TestRunDatabaseFailure(t *testing.T) {
	cfg := config.API{DBConnectTimeout: time.Second}
	pool := &fakePool{ping: func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("database check has no deadline")
		}
		return errors.New("private-database-secret")
	}}
	err := run(t.Context(), cfg, slog.New(slog.DiscardHandler), func(context.Context) (databasePool, error) {
		return pool, nil
	})
	if err == nil || !strings.Contains(err.Error(), "DB_RUNTIME_URL") ||
		strings.Contains(err.Error(), "private-database-secret") || !pool.closed {
		t.Fatal("startup did not safely report the failure and close the pool")
	}
}

func TestTrustedProxyStartupWarning(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.30.110.10/32")}
	for _, tc := range []struct {
		name        string
		addr        string
		trusted     []netip.Prefix
		wantWarning bool
	}{
		{name: "loopback IPv4", addr: "127.0.0.1:8080"},
		{name: "loopback IPv6", addr: "[::1]:8080"},
		{name: "localhost", addr: "localhost:8080"},
		{name: "non-loopback without CIDRs", addr: "0.0.0.0:8080", wantWarning: true},
		{name: "empty host without CIDRs", addr: ":8080", wantWarning: true},
		{name: "non-loopback with CIDRs", addr: "0.0.0.0:8080", trusted: trusted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			warnIfUntrustedProxyCIDRsMissing(config.API{Addr: tc.addr, TrustedProxyCIDRs: tc.trusted}, logger)
			got := strings.Contains(logs.String(), "API_TRUSTED_PROXY_CIDRS")
			if got != tc.wantWarning {
				t.Fatalf("warning=%t, want %t; logs=%s", got, tc.wantWarning, logs.String())
			}
		})
	}
}

func TestStartupLogsDoNotLeakDatabaseURL(t *testing.T) {
	const password = "synthetic-super-secret"
	const host = "private-db.internal"
	dsn := "postgres://app_runtime:" + password + "@" + host + ":5432/amuniva?sslmode=disable"
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	err := run(t.Context(), config.API{DBConnectTimeout: time.Second}, logger,
		func(context.Context) (databasePool, error) {
			// Simulate a driver error that embeds the connection string.
			return nil, errors.New("pool initialization failed: " + dsn)
		})
	if err == nil {
		t.Fatal("expected a startup error")
	}
	// main() logs the returned error as-is; mirror that here.
	logger.Error("api stopped", "error", err)
	for _, private := range []string{password, host, dsn, "postgres://"} {
		if strings.Contains(err.Error(), private) || strings.Contains(logs.String(), private) {
			t.Fatalf("startup output leaked %q", private)
		}
	}
}

type observedListener struct {
	net.Listener
	closed chan struct{}
}

func (l observedListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)
	return err
}

func TestGracefulShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	shutdown, stop := context.WithCancel(ctx)
	defer stop()
	raw, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	listener := observedListener{raw, make(chan struct{})}
	entered, release := make(chan struct{}), make(chan struct{})
	server := newServer(config.API{}, slog.New(slog.DiscardHandler), &fakePool{
		ping: func(context.Context) error { return nil },
	})
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-ctx.Done():
			w.WriteHeader(http.StatusGatewayTimeout)
		}
	})
	done := make(chan error, 1)
	go func() { done <- serve(shutdown, server, listener, 3*time.Second) }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+listener.Addr().String()+"/api/v1/ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	response := make(chan int, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			response <- 0
			return
		}
		_ = res.Body.Close()
		response <- res.StatusCode
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("request did not enter handler")
	}
	stop()
	select {
	case <-listener.closed:
	case <-ctx.Done():
		t.Fatal("listener remained open")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
	if err == nil {
		_ = conn.Close()
		t.Fatal("shutdown accepted a new connection")
	}
	select {
	case err := <-done:
		t.Fatalf("shutdown returned before request completed: %v", err)
	default:
	}
	close(release)
	if status := <-response; status != http.StatusNoContent {
		t.Fatalf("in-flight request status = %d", status)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
