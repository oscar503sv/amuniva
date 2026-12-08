package config

import (
	"log/slog"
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
		cfg.MaxBodyBytes != 1<<20 || cfg.LogLevel != slog.LevelWarn || cfg.ShutdownTimeout != 2*time.Second {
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
