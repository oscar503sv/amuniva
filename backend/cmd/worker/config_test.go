package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(values map[string]string) lookupEnv {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func TestWorkerConfig(t *testing.T) {
	const dsn = "postgres://app_worker@localhost/amuniva"
	cfg, err := loadConfig(env(map[string]string{"DB_WORKER_URL": dsn}))
	if err != nil {
		t.Fatal(err)
	}
	opts := cfg.options
	if opts.BatchSize != 10 || opts.Concurrency != 4 || opts.PollInterval != time.Second ||
		opts.HandlerTimeout != 2*time.Minute || opts.ShutdownTimeout != 30*time.Second ||
		opts.LagLogInterval != time.Minute || opts.PurgeInterval != time.Hour ||
		cfg.heartbeatFile != "/tmp/worker-heartbeat" {
		t.Fatal("unexpected worker defaults")
	}

	for key, value := range map[string]string{
		"WORKER_BATCH_SIZE": "101", "WORKER_CONCURRENCY": "17", "WORKER_POLL_INTERVAL": "0s",
		"WORKER_HANDLER_TIMEOUT": "4m1s", "WORKER_SHUTDOWN_TIMEOUT": "-1s",
		"WORKER_LAG_LOG_INTERVAL": "invalid", "WORKER_SESSION_PURGE_INTERVAL": "",
		"WORKER_HEARTBEAT_FILE": "relative", "DB_WORKER_URL": "postgres://app_runtime@localhost/amuniva",
		"DB_WORKER_PASSWORD_FILE": "/missing/password",
	} {
		t.Run(key, func(t *testing.T) {
			values := map[string]string{"DB_WORKER_URL": dsn}
			values[key] = value
			if _, err := loadConfig(env(values)); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatal("expected a validation error for", key)
			}
		})
	}
	secret := filepath.Join(t.TempDir(), "worker-password")
	if err := os.WriteFile(secret, []byte("fixture-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadConfig(env(map[string]string{
		"DB_WORKER_URL": dsn, "DB_WORKER_PASSWORD_FILE": secret, "WORKER_HANDLER_TIMEOUT": "4m",
	}))
	if err != nil || !strings.Contains(cfg.databaseURL, "fixture-secret@") || cfg.options.HandlerTimeout != 4*time.Minute {
		t.Fatal("could not load worker config with a mounted password")
	}
}

func TestHealthcheck(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, poll string
		age        time.Duration
		healthy    bool
	}{
		{"missing", "1s", 0, false},
		{"fresh", "1s", 29 * time.Second, true},
		{"stale", "1s", 30 * time.Second, false},
		{"slow poll", "20s", 45 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "heartbeat")
			if tc.age > 0 {
				if err := os.WriteFile(path, nil, 0600); err != nil {
					t.Fatal(err)
				}
				stamp := now.Add(-tc.age)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			err := checkHealth(env(map[string]string{"WORKER_HEARTBEAT_FILE": path, "WORKER_POLL_INTERVAL": tc.poll}), now)
			if (err == nil) != tc.healthy {
				t.Fatalf("unexpected health result: %v", err)
			}
		})
	}
}
