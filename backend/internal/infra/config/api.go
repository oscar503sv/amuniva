package config

import (
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"time"
)

type API struct {
	Addr                                                      string
	ReadHeaderTimeout, ReadTimeout, WriteTimeout, IdleTimeout time.Duration
	ShutdownTimeout, DBConnectTimeout                         time.Duration
	MaxBodyBytes                                              int64
	DatabaseURL                                               string
	LogLevel                                                  slog.Level
}

func LoadAPI(lookup func(string) (string, bool)) (API, error) {
	value := func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			return v
		}
		return fallback
	}

	var cfg API
	cfg.Addr = value("API_LISTEN_ADDR", "127.0.0.1:8080")
	_, port, err := net.SplitHostPort(cfg.Addr)
	if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil {
		return API{}, errors.New("API_LISTEN_ADDR must be a host:port with a numeric port")
	}

	durations := []struct {
		key, fallback string
		dst           *time.Duration
	}{
		{"API_READ_HEADER_TIMEOUT", "5s", &cfg.ReadHeaderTimeout},
		{"API_READ_TIMEOUT", "15s", &cfg.ReadTimeout},
		{"API_WRITE_TIMEOUT", "30s", &cfg.WriteTimeout},
		{"API_IDLE_TIMEOUT", "60s", &cfg.IdleTimeout},
		{"API_SHUTDOWN_TIMEOUT", "10s", &cfg.ShutdownTimeout},
		{"API_DB_CONNECT_TIMEOUT", "5s", &cfg.DBConnectTimeout},
	}
	for _, setting := range durations {
		d, err := time.ParseDuration(value(setting.key, setting.fallback))
		if err != nil || d <= 0 {
			return API{}, errors.New(setting.key + " must be a positive duration")
		}
		*setting.dst = d
	}

	cfg.MaxBodyBytes, err = strconv.ParseInt(value("API_MAX_BODY_BYTES", "1048576"), 10, 64)
	if err != nil || cfg.MaxBodyBytes < 1 || cfg.MaxBodyBytes > 8<<20 {
		return API{}, errors.New("API_MAX_BODY_BYTES must be between 1 and 8388608")
	}

	switch value("API_LOG_LEVEL", "info") {
	case "debug":
		cfg.LogLevel = slog.LevelDebug
	case "info":
		cfg.LogLevel = slog.LevelInfo
	case "warn":
		cfg.LogLevel = slog.LevelWarn
	case "error":
		cfg.LogLevel = slog.LevelError
	default:
		return API{}, errors.New("API_LOG_LEVEL must be debug, info, warn or error")
	}

	cfg.DatabaseURL = value("DB_RUNTIME_URL", "")
	if cfg.DatabaseURL == "" {
		return API{}, errors.New("DB_RUNTIME_URL is required")
	}
	u, err := url.Parse(cfg.DatabaseURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.Hostname() == "" || u.User.Username() != "app_runtime" || len(u.Path) < 2 {
		return API{}, errors.New("DB_RUNTIME_URL must be a PostgreSQL URL for app_runtime")
	}
	return cfg, nil
}
