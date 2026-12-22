package config

import (
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sampleURL = "postgres://app_runtime@localhost:5432/amuniva"
const sampleOrigin = "http://localhost:5173"

func lookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := values[key]
		return v, ok
	}
}

func TestLoadAPI(t *testing.T) {
	cfg, err := LoadAPI(lookup(map[string]string{
		"DB_RUNTIME_URL": sampleURL, "API_ALLOWED_ORIGIN": sampleOrigin, "API_LOG_LEVEL": "warn", "API_SHUTDOWN_TIMEOUT": "2s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != sampleURL || cfg.Addr != "127.0.0.1:8080" ||
		cfg.MaxBodyBytes != 1<<20 || cfg.LogLevel != slog.LevelWarn || cfg.ShutdownTimeout != 2*time.Second ||
		cfg.ReadyTimeout != time.Second || cfg.AllowedOrigin != sampleOrigin ||
		cfg.RegisterMinDuration != 250*time.Millisecond || cfg.RegisterGlobalLimit != 100 ||
		cfg.PasswordResetGlobalLimit != 100 || cfg.EmailVerificationGlobalLimit != 100 ||
		len(cfg.TrustedProxyCIDRs) != 0 {
		t.Fatal("unexpected API configuration")
	}
}

func TestLoadAPITrustedProxyCIDRs(t *testing.T) {
	cfg, err := LoadAPI(lookup(map[string]string{
		"DB_RUNTIME_URL": sampleURL, "API_ALLOWED_ORIGIN": sampleOrigin,
		"API_TRUSTED_PROXY_CIDRS": " 10.0.0.10/32, 2001:db8:ffff::/48, ::ffff:10.0.0.0/104 ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxyCIDRs) != 3 ||
		!cfg.TrustedProxyCIDRs[0].Contains(netip.MustParseAddr("10.0.0.10")) ||
		cfg.TrustedProxyCIDRs[0].Contains(netip.MustParseAddr("10.0.0.11")) ||
		!cfg.TrustedProxyCIDRs[1].Contains(netip.MustParseAddr("2001:db8:ffff::1")) ||
		cfg.TrustedProxyCIDRs[2] != netip.MustParsePrefix("10.0.0.0/8") {
		t.Fatal("unexpected trusted proxy CIDRs")
	}
}

func TestLoadAPIInvalid(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"DB_RUNTIME_URL", ""},
		{"DB_RUNTIME_URL", "postgres://app_runtime:sample-password@%junk/amuniva"},
		{"DB_RUNTIME_URL", "postgres://app_migrator:sample-password@localhost/amuniva"},
		{"API_LISTEN_ADDR", "localhost:private-input"},
		{"CONSOLE_ORIGIN", "http://console.example.test"},
		{"CONSOLE_ORIGIN", "https://LOCALHOST:8449"},
		{"CONSOLE_ORIGIN", "https://console.example.test/path"},
		{"CONSOLE_ORIGIN", "https://private-input@console.example.test"},
		{"API_ALLOWED_ORIGIN", "https://example.test/path"},
		{"API_ALLOWED_ORIGIN", "https://private-input@example.test"},
		{"API_ALLOWED_ORIGIN", "https://example.test?"},
		{"API_ALLOWED_ORIGIN", "https://example.test:65536"},
		{"API_ALLOWED_ORIGIN", "https://*.example.test"},
		{"API_ALLOWED_ORIGIN", "ftp://example.test"},
		{"API_ALLOWED_ORIGIN", "null"},
		{"API_ALLOWED_ORIGIN", ""},
		{"API_REGISTER_MIN_DURATION", "49ms"},
		{"API_REGISTER_MIN_DURATION", "2001ms"},
		{"API_REGISTER_MIN_DURATION", "invalid"},
		{"API_REGISTER_GLOBAL_LIMIT", "0"},
		{"API_REGISTER_GLOBAL_LIMIT", "-1"},
		{"API_REGISTER_GLOBAL_LIMIT", "invalid"},
		{"API_PASSWORD_RESET_GLOBAL_LIMIT", "0"},
		{"API_PASSWORD_RESET_GLOBAL_LIMIT", "-1"},
		{"API_PASSWORD_RESET_GLOBAL_LIMIT", "invalid"},
		{"API_EMAIL_VERIFICATION_GLOBAL_LIMIT", "0"},
		{"API_EMAIL_VERIFICATION_GLOBAL_LIMIT", "-1"},
		{"API_EMAIL_VERIFICATION_GLOBAL_LIMIT", "invalid"},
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
		{"API_TRUSTED_PROXY_CIDRS", "not-a-cidr"},
		{"API_TRUSTED_PROXY_CIDRS", "10.0.0.10"},
		{"API_TRUSTED_PROXY_CIDRS", "0.0.0.0/0"},
		{"API_TRUSTED_PROXY_CIDRS", "::/0"},
		{"API_TRUSTED_PROXY_CIDRS", "::ffff:0:0/96"},
		{"API_TRUSTED_PROXY_CIDRS", "::ffff:0:0/97"},
		{"API_TRUSTED_PROXY_CIDRS", "10.0.0.0/7"},
		{"API_TRUSTED_PROXY_CIDRS", "10.0.0.5/8"},
		{"API_TRUSTED_PROXY_CIDRS", "::ffff:10.0.0.5/104"},
		{"API_TRUSTED_PROXY_CIDRS", "2001:db8::/31"},
		{"API_TRUSTED_PROXY_CIDRS", "2001:db8::1/48"},
		{"API_TRUSTED_PROXY_CIDRS", "10.0.0.0/8,"},
		{"API_TRUSTED_PROXY_CIDRS", "10.0.0.0/8,,10.0.0.0/24"},
		{"API_TRUSTED_PROXY_CIDRS", "10.0.0.0/33"},
		{"API_LOG_LEVEL", "private-input"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			values := map[string]string{"DB_RUNTIME_URL": sampleURL, "API_ALLOWED_ORIGIN": sampleOrigin}
			values[tc.key] = tc.value
			_, err := LoadAPI(lookup(values))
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

func TestLoadAPIRequiresOrigin(t *testing.T) {
	_, err := LoadAPI(lookup(map[string]string{"DB_RUNTIME_URL": sampleURL}))
	if err == nil || !strings.Contains(err.Error(), "API_ALLOWED_ORIGIN is required") {
		t.Fatal("expected a missing origin to fail startup")
	}
}

func TestLoadAPIRejectsTrustedProxyHostBits(t *testing.T) {
	for _, value := range []string{"10.0.0.5/8", "::ffff:10.0.0.5/104"} {
		_, err := LoadAPI(lookup(map[string]string{
			"DB_RUNTIME_URL": sampleURL, "API_ALLOWED_ORIGIN": sampleOrigin,
			"API_TRUSTED_PROXY_CIDRS": value,
		}))
		if err == nil || !strings.Contains(err.Error(), "API_TRUSTED_PROXY_CIDRS") ||
			!strings.Contains(err.Error(), "host bits") {
			t.Fatalf("expected host-bits error for %q, got %v", value, err)
		}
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
				"DB_RUNTIME_URL": tc.dsn, "DB_RUNTIME_PASSWORD_FILE": path, "API_ALLOWED_ORIGIN": sampleOrigin,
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

func TestTOTPKeySeparation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if _, err := LoadTOTPKey(lookup(nil), [32]byte{}); err == nil {
		t.Fatal("missing key accepted")
	}
	env := lookup(map[string]string{"TOTP_KEY_FILE": path})
	for _, bad := range []string{"private-marker", strings.Repeat("00", 32), "01" + strings.Repeat("00", 31)} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadTOTPKey(env, [32]byte{1}); err == nil || strings.Contains(err.Error(), bad) {
			t.Fatal("unsafe key handling")
		}
	}
	if _, err := LoadTOTPKey(env, [32]byte{2}); err != nil {
		t.Fatal(err)
	}
}

func TestPlanLimitsEnforced(t *testing.T) {
	for _, v := range []string{"true", "false", "1", "", "TRUE", "other"} {
		cfg, err := LoadAPI(lookup(map[string]string{"DB_RUNTIME_URL": sampleURL, "API_ALLOWED_ORIGIN": sampleOrigin, "PLAN_LIMITS_ENFORCED": v}))
		if (err == nil) != (v == "true" || v == "false") || cfg.PlanLimitsEnforced != (v == "true") {
			t.Errorf("unexpected flag handling for %q", v)
		}
	}
}

func TestRegistrationPolicy(t *testing.T) {
	values := map[string]string{"DB_RUNTIME_URL": sampleURL, "API_ALLOWED_ORIGIN": sampleOrigin}
	cfg, err := LoadAPI(lookup(values))
	if err != nil || cfg.OpenRegistration || cfg.EmailSupport != "support@amuniva.com" {
		t.Fatal("expected private registration and support defaults", err)
	}
	values["EMAIL_SUPPORT"] = "help@example.test"
	for _, v := range []string{"true", "false", "", "TRUE", "0", " true"} {
		values["REGISTRATION_INVITE_REQUIRED"] = v
		cfg, err = LoadAPI(lookup(values))
		if (err == nil) != (v == "true" || v == "false") || err == nil && (cfg.OpenRegistration != (v == "false") || cfg.EmailSupport != "help@example.test") {
			t.Errorf("policy %q: %v", v, err)
		}
	}
}
