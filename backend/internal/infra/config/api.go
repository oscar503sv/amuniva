package config

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
)

type API struct {
	Billing                                                   Billing
	OpenRegistration                                          bool
	EmailSupport                                              string
	PlanLimitsEnforced                                        bool
	TOTPKey, UnsubscribeKey                                   [32]byte
	Addr, AllowedOrigin, ConsoleOrigin                        string
	ReadHeaderTimeout, ReadTimeout, WriteTimeout, IdleTimeout time.Duration
	ShutdownTimeout, DBConnectTimeout, ReadyTimeout           time.Duration
	RegisterMinDuration                                       time.Duration
	RegisterGlobalLimit, PasswordResetGlobalLimit             int
	EmailVerificationGlobalLimit                              int
	MaxBodyBytes                                              int64
	TrustedProxyCIDRs                                         []netip.Prefix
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
	switch value("REGISTRATION_INVITE_REQUIRED", "true") {
	case "true":
	case "false":
		cfg.OpenRegistration = true
	default:
		return API{}, errors.New("REGISTRATION_INVITE_REQUIRED must be true or false")
	}
	cfg.EmailSupport = value("EMAIL_SUPPORT", "")
	if cfg.EmailSupport == "" {
		cfg.EmailSupport = email.DefaultSupport
	}
	if err := (email.Footer{Support: cfg.EmailSupport}).Validate(); err != nil {
		return API{}, err
	}
	switch value("PLAN_LIMITS_ENFORCED", "false") {
	case "true":
		cfg.PlanLimitsEnforced = true
	case "false":
	default:
		return API{}, errors.New("PLAN_LIMITS_ENFORCED must be true or false")
	}
	var err error
	cfg.Addr, err = APIListenAddr(lookup)
	if err != nil {
		return API{}, err
	}

	cfg.AllowedOrigin = value("API_ALLOWED_ORIGIN", "")
	if cfg.AllowedOrigin == "" {
		return API{}, errors.New("API_ALLOWED_ORIGIN is required")
	}
	if !validOrigin(cfg.AllowedOrigin) {
		return API{}, errors.New("API_ALLOWED_ORIGIN must be a serialized HTTP or HTTPS origin")
	}

	cfg.Billing, err = LoadBilling(lookup, cfg.AllowedOrigin)
	if err != nil {
		return API{}, err
	}
	cfg.ConsoleOrigin = value("CONSOLE_ORIGIN", "")
	if cfg.ConsoleOrigin != "" {
		u, err := url.Parse(cfg.ConsoleOrigin)
		web, _ := url.Parse(cfg.AllowedOrigin)
		if err != nil || !validOrigin(cfg.ConsoleOrigin) || strings.EqualFold(u.Hostname(), web.Hostname()) ||
			(u.Scheme != "https" && u.Hostname() != "console.localhost") {
			return API{}, errors.New("CONSOLE_ORIGIN requires a separate HTTPS host or console.localhost")
		}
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
		{"API_READY_TIMEOUT", "1s", &cfg.ReadyTimeout},
	}
	for _, setting := range durations {
		d, err := time.ParseDuration(value(setting.key, setting.fallback))
		if err != nil || d <= 0 {
			return API{}, errors.New(setting.key + " must be a positive duration")
		}
		*setting.dst = d
	}
	if cfg.Billing.Enabled && cfg.WriteTimeout < 30*time.Second {
		return API{}, errors.New("billing requires API_WRITE_TIMEOUT >= 30s")
	}
	if cfg.ReadyTimeout > cfg.WriteTimeout {
		return API{}, errors.New("API_READY_TIMEOUT must not exceed API_WRITE_TIMEOUT")
	}
	if cfg.ReadyTimeout > 2*time.Second {
		return API{}, errors.New("API_READY_TIMEOUT must not exceed 2s")
	}

	cfg.RegisterMinDuration, err = time.ParseDuration(value("API_REGISTER_MIN_DURATION", "250ms"))
	if err != nil || cfg.RegisterMinDuration < 50*time.Millisecond || cfg.RegisterMinDuration > 2*time.Second {
		return API{}, errors.New("API_REGISTER_MIN_DURATION must be between 50ms and 2s")
	}
	for _, setting := range []struct {
		key string
		dst *int
	}{
		{"API_REGISTER_GLOBAL_LIMIT", &cfg.RegisterGlobalLimit},
		{"API_PASSWORD_RESET_GLOBAL_LIMIT", &cfg.PasswordResetGlobalLimit},
		{"API_EMAIL_VERIFICATION_GLOBAL_LIMIT", &cfg.EmailVerificationGlobalLimit},
	} {
		limit, err := strconv.Atoi(value(setting.key, "100"))
		if err != nil || limit < 1 {
			return API{}, errors.New(setting.key + " must be a positive integer")
		}
		*setting.dst = limit
	}

	cfg.MaxBodyBytes, err = strconv.ParseInt(value("API_MAX_BODY_BYTES", "1048576"), 10, 64)
	if err != nil || cfg.MaxBodyBytes < 1 || cfg.MaxBodyBytes > 8<<20 {
		return API{}, errors.New("API_MAX_BODY_BYTES must be between 1 and 8388608")
	}

	cfg.TrustedProxyCIDRs, err = parseTrustedProxyCIDRs(value("API_TRUSTED_PROXY_CIDRS", ""))
	if err != nil {
		return API{}, err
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

	cfg.DatabaseURL, err = DatabaseURL(lookup, "DB_RUNTIME_URL", "DB_RUNTIME_PASSWORD_FILE", "app_runtime")
	if err != nil {
		return API{}, err
	}
	return cfg, nil
}

func parseTrustedProxyCIDRs(value string) ([]netip.Prefix, error) {
	invalid := errors.New("API_TRUSTED_PROXY_CIDRS must be a comma-separated list of CIDRs")
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, invalid
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, invalid
		}
		addr := prefix.Addr()
		bits := prefix.Bits()
		if addr.Is4In6() {
			if bits < 96 {
				return nil, invalid
			}
			addr = addr.Unmap()
			bits -= 96
			prefix = netip.PrefixFrom(addr, bits)
		}
		if prefix != prefix.Masked() {
			return nil, errors.New("API_TRUSTED_PROXY_CIDRS must use network addresses without host bits")
		}
		if bits == 0 {
			return nil, errors.New("API_TRUSTED_PROXY_CIDRS must not trust every address")
		}
		if addr.Is4() {
			if bits < 8 {
				return nil, errors.New("API_TRUSTED_PROXY_CIDRS IPv4 prefixes must be at least /8")
			}
		} else if bits < 32 {
			return nil, errors.New("API_TRUSTED_PROXY_CIDRS IPv6 prefixes must be at least /32")
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// APIListenAddr loads just the address so the healthcheck needs no database credentials.
func APIListenAddr(lookup func(string) (string, bool)) (string, error) {
	addr, ok := lookup("API_LISTEN_ADDR")
	if !ok {
		addr = "127.0.0.1:8080"
	}
	_, port, err := net.SplitHostPort(addr)
	if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil {
		return "", errors.New("API_LISTEN_ADDR must be a host:port with a numeric port")
	}
	return addr, nil
}

var originDNSLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func validOrigin(value string) bool {
	origin, err := url.Parse(value)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") ||
		value != origin.Scheme+"://"+origin.Host || strings.HasSuffix(origin.Host, ":") {
		return false
	}
	host := origin.Hostname()
	if strings.HasPrefix(origin.Host, "[") {
		if !strings.Contains(host, ":") || net.ParseIP(host) == nil {
			return false
		}
	} else {
		for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
			if !originDNSLabel.MatchString(label) {
				return false
			}
		}
	}
	if port := origin.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		return err == nil && number > 0
	}
	return true
}
