package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
)

func env(values map[string]string) lookupEnv {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func workerTestEnv(t *testing.T, values map[string]string) lookupEnv {
	t.Helper()
	keyPath := filepath.Join(t.TempDir(), "email-token-key")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	values["EMAIL_TOKEN_KEY_FILE"] = keyPath
	values["EMAIL_UNSUBSCRIBE_KEY_FILE"] = unsubscribeTestKey(t)
	values["WEB_BASE_URL"] = "http://localhost:5173"
	if values["EMAIL_DRIVER"] == "resend" {
		values["WEB_BASE_URL"] = "https://public.test"
	}
	return env(values)
}

func TestWorkerConfig(t *testing.T) {
	const dsn = "postgres://app_worker@localhost/amuniva"
	cfg, err := loadConfig(workerTestEnv(t, map[string]string{"DB_WORKER_URL": dsn}))
	if err != nil {
		t.Fatal(err)
	}
	opts := cfg.options
	if opts.BatchSize != 10 || opts.Concurrency != 4 || opts.PollInterval != time.Second ||
		opts.HandlerTimeout != 2*time.Minute || opts.ShutdownTimeout != 30*time.Second ||
		opts.LagLogInterval != time.Minute || opts.PurgeInterval != time.Hour ||
		cfg.heartbeatFile != "/tmp/worker-heartbeat" || cfg.ledgerVerifyInterval != 24*time.Hour ||
		cfg.obligationMaterializeInterval != time.Hour || cfg.obligationMaterializeBatchSize != 50 {
		t.Fatal("unexpected worker defaults")
	}
	disabled, err := loadConfig(workerTestEnv(t, map[string]string{
		"DB_WORKER_URL": dsn, "LEDGER_VERIFY_INTERVAL": "0",
		"OBLIGATION_MATERIALIZE_INTERVAL": "0", "OBLIGATION_MATERIALIZE_BATCH_SIZE": "100",
	}))
	if err != nil || disabled.ledgerVerifyInterval != 0 || disabled.obligationMaterializeInterval != 0 ||
		disabled.obligationMaterializeBatchSize != 100 {
		t.Fatal("unexpected maintenance configuration")
	}

	for key, value := range map[string]string{
		"WORKER_BATCH_SIZE": "101", "WORKER_CONCURRENCY": "17", "WORKER_POLL_INTERVAL": "0s",
		"WORKER_HANDLER_TIMEOUT": "4m1s", "WORKER_SHUTDOWN_TIMEOUT": "-1s",
		"WORKER_LAG_LOG_INTERVAL": "invalid", "WORKER_SESSION_PURGE_INTERVAL": "",
		"LEDGER_VERIFY_INTERVAL": "-1s", "WORKER_HEARTBEAT_FILE": "relative", "DB_WORKER_URL": "postgres://app_runtime@localhost/amuniva",
		"DB_WORKER_PASSWORD_FILE":         "/missing/password",
		"OBLIGATION_MATERIALIZE_INTERVAL": "-1s", "OBLIGATION_MATERIALIZE_BATCH_SIZE": "101",
	} {
		t.Run(key, func(t *testing.T) {
			values := map[string]string{"DB_WORKER_URL": dsn}
			values[key] = value
			if _, err := loadConfig(workerTestEnv(t, values)); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatal("expected a validation error for", key)
			}
		})
	}
	secret := filepath.Join(t.TempDir(), "worker-password")
	if err := os.WriteFile(secret, []byte("fixture-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadConfig(workerTestEnv(t, map[string]string{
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

func TestEmailConfig(t *testing.T) {
	const key = "fixture-resend-key"
	path := filepath.Join(t.TempDir(), "resend-key")
	for _, tc := range []struct {
		name, driver, from, file, contents, wantError string
	}{
		{name: "default log ignores file", file: "/missing/resend-key"},
		{name: "invalid driver", driver: "sendgrid", wantError: "EMAIL_DRIVER"},
		{name: "smtp outside development", driver: "smtp", wantError: "APP_ENV"},
		{name: "invalid sender", driver: "resend", from: "invalid", file: path, contents: key, wantError: "EMAIL_FROM"},
		{name: "missing path", driver: "resend", wantError: "RESEND_API_KEY_FILE"},
		{name: "missing file", driver: "resend", file: "/missing/resend-key", wantError: "RESEND_API_KEY_FILE"},
		{name: "empty file", driver: "resend", file: path, contents: "  \n", wantError: "RESEND_API_KEY_FILE is empty"},
		{name: "large file", driver: "resend", file: path, contents: key + strings.Repeat("x", 4096), wantError: "RESEND_API_KEY_FILE exceeds 4096 bytes"},
		{name: "valid resend", driver: "resend", file: path, contents: " " + key + "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from := tc.from
			if from == "" {
				from = "Amuniva <no-reply@mail.amuniva.com>"
			}
			if tc.file == path {
				if err := os.WriteFile(path, []byte(tc.contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := loadConfig(workerTestEnv(t, map[string]string{
				"DB_WORKER_URL": "postgres://app_worker@localhost/amuniva",
				"EMAIL_DRIVER":  tc.driver, "EMAIL_FROM": from, "RESEND_API_KEY_FILE": tc.file,
			}))
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || strings.Contains(err.Error(), key) {
					t.Fatal("expected redacted email configuration error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.driver == "resend" {
				if cfg.footer.Support != "support@amuniva.com" || cfg.email.Driver != "resend" || cfg.email.From != from || cfg.email.APIKey != key {
					t.Fatal("unexpected Resend configuration")
				}
			} else if cfg.email.Driver != "log" || cfg.email.APIKey != "" {
				t.Fatal("unexpected default email configuration")
			}
		})
	}
}

func TestWorkerSupport(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"", "support@amuniva.com"}, {"help@example.test", "help@example.test"}, {"bad", ""},
		{"help@example.test\r\nBcc: other@example.test", ""},
	} {
		cfg, err := loadConfig(workerTestEnv(t, map[string]string{"DB_WORKER_URL": "postgres://app_worker@localhost/amuniva", "EMAIL_SUPPORT": tc.value}))
		if tc.want == "" {
			if err == nil || err.Error() != "invalid EMAIL_SUPPORT" {
				t.Fatal("invalid support address must prevent startup")
			}
		} else if err != nil || cfg.footer.Support != tc.want {
			t.Fatal("unexpected support address")
		}
	}
}

func TestWorkerSMTPConfig(t *testing.T) {
	values := map[string]string{
		"DB_WORKER_URL": "postgres://app_worker@localhost/amuniva",
		"EMAIL_DRIVER":  "smtp",
		"EMAIL_FROM":    "Amuniva <no-reply@mail.amuniva.com>",
		"APP_ENV":       "development",
		"SMTP_ADDR":     "mailpit:1025",
	}
	cfg, err := loadConfig(workerTestEnv(t, values))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.footer.Support != "support@amuniva.com" || cfg.email.Driver != "smtp" || cfg.email.SMTPAddr != "mailpit:1025" ||
		cfg.email.From != "Amuniva <no-reply@mail.amuniva.com>" {
		t.Fatal("unexpected SMTP email configuration")
	}
	values["APP_ENV"] = "production"
	if _, err := loadConfig(workerTestEnv(t, values)); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Fatal("expected SMTP to require development configuration")
	}
}

func TestTokenEmailConfig(t *testing.T) {
	for _, origin := range []string{"", "http://public.test", "http://localhost.evil.test", "http://[::1]:5173", "https://user@public.test", "https://public.test/", "https://public.test#token=x", "https://public.test?q=x"} {
		lookup := workerTestEnv(t, map[string]string{"DB_WORKER_URL": "postgres://app_worker@localhost/amuniva"})
		cfg, err := loadConfig(func(key string) (string, bool) {
			if key == "WEB_BASE_URL" {
				return origin, true
			}
			return lookup(key)
		})
		if err == nil || cfg.allowLocalHTTP || !strings.Contains(err.Error(), "WEB_BASE_URL") {
			t.Fatal("accepted an invalid web origin")
		}
	}
	for _, origin := range []string{"https://public.test", "http://localhost:5173", "http://127.0.0.1:5173"} {
		lookup := workerTestEnv(t, map[string]string{"DB_WORKER_URL": "postgres://app_worker@localhost/amuniva"})
		cfg, err := loadConfig(func(key string) (string, bool) {
			if key == "WEB_BASE_URL" {
				return origin, true
			}
			return lookup(key)
		})
		if err != nil || cfg.webBaseURL != origin || cfg.allowLocalHTTP != strings.HasPrefix(origin, "http:") {
			t.Fatal("rejected a valid web origin")
		}
		m, err := email.Render(email.KindPasswordChanged, email.LocaleEN, email.PasswordChangedData{Footer: cfg.footer, To: "test@example.test"})
		if err != nil || strings.Contains(m.HTML, origin+"/assets/email-logo-v1.png") == cfg.allowLocalHTTP {
			t.Fatal("expected images only on HTTPS outside development")
		}
		if !cfg.allowLocalHTTP && (cfg.footer.PrivacyURL != origin+"/privacy" || cfg.footer.TermsURL != origin+"/terms") {
			t.Fatal("missing legal links")
		}
		if cfg.allowLocalHTTP && (cfg.footer.PrivacyURL != "" || cfg.footer.TermsURL != "") {
			t.Fatal("insecure legal links")
		}
	}
	for _, value := range []string{"", strings.Repeat("ab", 31), strings.Repeat("zz", 32), strings.Repeat("s", 4097), " \t" + strings.Repeat("ab", 32) + "\r\n"} {
		path := filepath.Join(t.TempDir(), "test-key")
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := loadConfig(env(map[string]string{"EMAIL_TOKEN_KEY_FILE": path, "EMAIL_UNSUBSCRIBE_KEY_FILE": unsubscribeTestKey(t), "WEB_BASE_URL": "https://public.test", "DB_WORKER_URL": "postgres://app_worker@localhost/amuniva"}))
		if (err == nil) != strings.HasPrefix(value, " ") || (err != nil && !strings.Contains(err.Error(), "EMAIL_TOKEN_KEY_FILE")) {
			t.Fatal("unexpected email token key validation result")
		}
	}
}

func unsubscribeTestKey(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "unsubscribe-key")
	if err := os.WriteFile(path, []byte(strings.Repeat("cd", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDistinctUnsubscribeKey(t *testing.T) {
	values := map[string]string{"DB_WORKER_URL": "postgres://app_worker@localhost/amuniva"}
	lookup := workerTestEnv(t, values)
	values["EMAIL_UNSUBSCRIBE_KEY_FILE"] = values["EMAIL_TOKEN_KEY_FILE"]
	if _, err := loadConfig(lookup); err == nil || !strings.Contains(err.Error(), "EMAIL_UNSUBSCRIBE_KEY_FILE") {
		t.Fatal("reused key accepted")
	}
}
