package main

import (
	"errors"
	"path/filepath"
	"strconv"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type lookupEnv func(string) (string, bool)

type workerConfig struct {
	billing                        config.Billing
	unsubscribeKey                 [32]byte
	footer                         email.Footer
	options                        outbox.Options
	email                          config.Email
	databaseURL                    string
	heartbeatFile                  string
	emailTokenKey                  [32]byte
	webBaseURL                     string
	allowLocalHTTP                 bool
	ledgerVerifyInterval           time.Duration
	obligationMaterializeInterval  time.Duration
	obligationMaterializeBatchSize int32
}

func loadConfig(lookup lookupEnv) (workerConfig, error) {
	var cfg workerConfig
	var err error
	cfg.heartbeatFile, cfg.options.PollInterval, err = heartbeatConfig(lookup)
	if err != nil {
		return cfg, err
	}
	for _, item := range []struct {
		key             string
		target          *time.Duration
		fallback, limit time.Duration
	}{
		{"WORKER_HANDLER_TIMEOUT", &cfg.options.HandlerTimeout, 2 * time.Minute, 4 * time.Minute},
		{"WORKER_SHUTDOWN_TIMEOUT", &cfg.options.ShutdownTimeout, 30 * time.Second, 24 * time.Hour},
		{"WORKER_LAG_LOG_INTERVAL", &cfg.options.LagLogInterval, time.Minute, 0},
		{"WORKER_SESSION_PURGE_INTERVAL", &cfg.options.PurgeInterval, time.Hour, 0},
	} {
		*item.target, err = durationEnv(lookup, item.key, item.fallback, item.limit)
		if err != nil {
			return cfg, err
		}
	}
	for _, item := range []struct {
		key             string
		target          *int32
		fallback, limit int32
	}{
		{"WORKER_BATCH_SIZE", &cfg.options.BatchSize, 10, 100},
		{"WORKER_CONCURRENCY", &cfg.options.Concurrency, 4, 16},
		{"OBLIGATION_MATERIALIZE_BATCH_SIZE", &cfg.obligationMaterializeBatchSize, 50, 100},
	} {
		*item.target = item.fallback
		if value, set := lookup(item.key); set {
			size, err := strconv.ParseInt(value, 10, 32)
			if err != nil || size < 1 || size > int64(item.limit) {
				return cfg, errors.New(item.key + " is outside its allowed range")
			}
			*item.target = int32(size)
		}
	}
	cfg.ledgerVerifyInterval, err = durationEnvAllowZero(lookup, "LEDGER_VERIFY_INTERVAL", 24*time.Hour)
	if err != nil {
		return cfg, err
	}
	cfg.obligationMaterializeInterval, err = durationEnvAllowZero(lookup, "OBLIGATION_MATERIALIZE_INTERVAL", time.Hour)
	if err != nil {
		return cfg, err
	}
	cfg.email, err = config.LoadEmail(lookup)
	if err != nil {
		return cfg, err
	}
	cfg.footer.Support, _ = lookup("EMAIL_SUPPORT")
	cfg.footer.PrivacyURL, _ = lookup("EMAIL_PRIVACY_URL")
	cfg.footer.TermsURL, _ = lookup("EMAIL_TERMS_URL")
	cfg.footer.PostalAddress, _ = lookup("EMAIL_POSTAL_ADDRESS")
	if cfg.footer.Support == "" {
		cfg.footer.Support = email.DefaultSupport
	}

	cfg.emailTokenKey, err = config.LoadEmailTokenKey(lookup)
	if err != nil {
		return cfg, err
	}
	cfg.unsubscribeKey, err = config.LoadUnsubscribeKey(lookup)
	if err != nil {
		return cfg, err
	}
	if cfg.unsubscribeKey == cfg.emailTokenKey {
		return cfg, errors.New("EMAIL_UNSUBSCRIBE_KEY_FILE must use a separate key")
	}
	cfg.webBaseURL, cfg.allowLocalHTTP, err = config.LoadWebBaseURL(lookup)
	if err != nil {
		return cfg, err
	}
	cfg.billing, err = config.LoadBilling(lookup, cfg.webBaseURL)
	if err != nil {
		return cfg, err
	}
	if cfg.email.Driver == "resend" && cfg.allowLocalHTTP {
		return cfg, errors.New("WEB_BASE_URL must use HTTPS with Resend")
	}
	appEnv, _ := lookup("APP_ENV")
	cfg.footer = cfg.footer.WithBrand(cfg.webBaseURL, cfg.allowLocalHTTP && appEnv == "development")
	if !cfg.allowLocalHTTP {
		if cfg.footer.PrivacyURL == "" {
			cfg.footer.PrivacyURL = cfg.webBaseURL + "/privacy"
		}
		if cfg.footer.TermsURL == "" {
			cfg.footer.TermsURL = cfg.webBaseURL + "/terms"
		}
	}
	if err := cfg.footer.Validate(); err != nil {
		return cfg, err
	}
	cfg.databaseURL, err = config.DatabaseURL(lookup, "DB_WORKER_URL", "DB_WORKER_PASSWORD_FILE", "app_worker")
	return cfg, err
}

func heartbeatConfig(lookup lookupEnv) (string, time.Duration, error) {
	path := "/tmp/worker-heartbeat"
	if value, set := lookup("WORKER_HEARTBEAT_FILE"); set {
		if !filepath.IsAbs(value) {
			return "", 0, errors.New("WORKER_HEARTBEAT_FILE requires an absolute path")
		}
		path = value
	}
	poll, err := durationEnv(lookup, "WORKER_POLL_INTERVAL", time.Second, time.Duration(1<<63-1)/3)
	return path, poll, err
}

func durationEnv(lookup lookupEnv, key string, fallback, limit time.Duration) (time.Duration, error) {
	if value, set := lookup(key); set {
		duration, err := time.ParseDuration(value)
		if err != nil || duration <= 0 || (limit > 0 && duration > limit) {
			return 0, errors.New(key + " is outside its allowed duration range")
		}
		return duration, nil
	}
	return fallback, nil
}

func durationEnvAllowZero(lookup lookupEnv, key string, fallback time.Duration) (time.Duration, error) {
	if value, set := lookup(key); set {
		duration, err := time.ParseDuration(value)
		if err != nil || duration < 0 {
			return 0, errors.New(key + " is outside its allowed duration range")
		}
		return duration, nil
	}
	return fallback, nil
}
