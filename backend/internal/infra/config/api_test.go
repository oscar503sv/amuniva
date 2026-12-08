package config

import (
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sampleURL = "postgres://app_runtime@localhost:5432/amuniva"

func lookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestLoadAPI(t *testing.T) {
	cfg, err := LoadAPI(lookup(map[string]string{
		"DB_RUNTIME_URL": sampleURL, "API_LOG_LEVEL": "warn", "API_SHUTDOWN_TIMEOUT": "2s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != sampleURL || cfg.Addr != "127.0.0.1:8080" ||
		cfg.MaxBodyBytes != 1<<20 || cfg.LogLevel != slog.LevelWarn || cfg.ShutdownTimeout != 2*time.Second ||
		cfg.ReadyTimeout != time.Second {
		t.Fatal("unexpected API configuration")
	}
}

func TestLoadAPIInvalid(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"DB_RUNTIME_URL", ""},
		{"DB_RUNTIME_URL", "postgres://app_runtime:sample-password@%junk/amuniva"},
		{"DB_RUNTIME_URL", "postgres://app_migrator:sample-password@localhost/amuniva"},
		{"API_LISTEN_ADDR", "localhost:private-input"},
		{"API_READ_HEADER_TIMEOUT", "private-input"},
		{"API_READ_TIMEOUT", "0s"},
		{"API_WRITE_TIMEOUT", "-1s"},
		{"API_IDLE_TIMEOUT", ""},
		{"API_SHUTDOWN_TIMEOUT", "0"},
		{"API_DB_CONNECT_TIMEOUT", "0s"},
		{"API_READY_TIMEOUT", "0s"},
		{"API_READY_TIMEOUT", "2.5s"},
		{"API_READY_TIMEOUT", "31s"},
		{"API_MAX_BODY_BYTES", "8388609"},
		{"API_LOG_LEVEL", "private-input"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			_, err := LoadAPI(lookup(map[string]string{"DB_RUNTIME_URL": sampleURL, tc.key: tc.value}))
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatal("expected configuration error naming the variable")
			}
			for _, secret := range []string{"sample-password", "private-input"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("configuration error leaked a value")
				}
			}
		})
	}
}

func TestLoadAPIPasswordFile(t *testing.T) {
	const password = "synthetic p@ss:/?#%"
	for _, tc := range []struct {
		name, dsn, contents string
		missing, wantError  bool
	}{
		{name: "escaped password", dsn: sampleURL + "?sslmode=disable", contents: password + "\r\n"},
		{name: "missing file", dsn: sampleURL, missing: true, wantError: true},
		{name: "empty file", dsn: sampleURL, contents: "\n", wantError: true},
		{name: "large file", dsn: sampleURL, contents: strings.Repeat(password, 4096), wantError: true},
		{name: "userinfo password", dsn: "postgres://app_runtime:synthetic@localhost/amuniva", wantError: true}, // #nosec G101 -- Synthetic password for rejection test.
		{name: "empty userinfo password", dsn: "postgres://app_runtime:@localhost/amuniva", wantError: true},
		{name: "query password", dsn: sampleURL + "?password=synthetic", wantError: true},
		{name: "query user", dsn: sampleURL + "?user=postgres", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "synthetic-secret")
			if !tc.missing {
				if err := os.WriteFile(path, []byte(tc.contents), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := LoadAPI(lookup(map[string]string{
				"DB_RUNTIME_URL": tc.dsn, "DB_RUNTIME_PASSWORD_FILE": path,
			}))
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "DB_RUNTIME_PASSWORD_FILE") || strings.Contains(err.Error(), "synthetic") {
					t.Fatal("expected a redacted password-file error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(cfg.DatabaseURL)
			if err != nil {
				t.Fatal("expected a valid database URL")
			}
			got, ok := u.User.Password()
			if !ok || got != password || u.Query().Get("sslmode") != "disable" {
				t.Fatal("expected decoded password and original query")
			}
		})
	}
}
