package config

import (
	"encoding/hex"
	"errors"
	"net"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
)

type Email struct {
	Driver   string
	From     string
	APIKey   string
	SMTPAddr string
}

func LoadEmail(lookup func(string) (string, bool)) (Email, error) {
	driver, _ := lookup("EMAIL_DRIVER")
	switch driver {
	case "", "log":
		return Email{Driver: "log"}, nil
	case "resend":
		from, err := loadEmailFrom(lookup, driver)
		if err != nil {
			return Email{}, err
		}
		path, _ := lookup("RESEND_API_KEY_FILE")
		if path == "" {
			return Email{}, errors.New("RESEND_API_KEY_FILE is required when EMAIL_DRIVER=resend")
		}
		key, err := readSecretFile(path, "RESEND_API_KEY_FILE", strings.TrimSpace)
		if err != nil {
			return Email{}, err
		}
		return Email{Driver: driver, From: from, APIKey: key}, nil
	case "smtp":
		appEnv, _ := lookup("APP_ENV")
		if appEnv != "development" {
			return Email{}, errors.New("EMAIL_DRIVER=smtp requires APP_ENV=development")
		}
		from, err := loadEmailFrom(lookup, driver)
		if err != nil {
			return Email{}, err
		}
		addr, _ := lookup("SMTP_ADDR")
		if err := validateSMTPAddr(addr); err != nil {
			return Email{}, err
		}
		return Email{Driver: driver, From: from, SMTPAddr: addr}, nil
	default:
		return Email{}, errors.New("EMAIL_DRIVER must be log, resend or smtp")
	}
}

func loadEmailFrom(lookup func(string) (string, bool), driver string) (string, error) {
	from, _ := lookup("EMAIL_FROM")
	address, err := mail.ParseAddress(from)
	if err != nil || from == "" || hasHeaderControl(from) || address.Address == "" || hasHeaderControl(address.Address) {
		return "", errors.New("EMAIL_FROM must be a valid email address when EMAIL_DRIVER=" + driver)
	}
	return from, nil
}

// validateSMTPAddr confines the local SMTP sandbox driver to Mailpit on the
// internal Compose network or loopback. The sender never uses TLS or auth.
func validateSMTPAddr(addr string) error {
	invalid := errors.New("SMTP_ADDR must point to mailpit or a loopback host on a valid port when EMAIL_DRIVER=smtp")
	if addr == "" || hasHeaderControl(addr) {
		return invalid
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return invalid
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return invalid
	}
	if isASCII(host) {
		lowerHost := strings.ToLower(host)
		if lowerHost == "mailpit" || lowerHost == "localhost" {
			return nil
		}
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return invalid
}

func isASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= 0x80 {
			return false
		}
	}
	return true
}

func hasHeaderControl(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) >= 0
}

// LoadEmailTokenKey reads the worker-only HMAC key without including file
// contents in errors.
func LoadEmailTokenKey(lookup func(string) (string, bool)) ([32]byte, error) {
	return loadSigningKey(lookup, "EMAIL_TOKEN_KEY_FILE")
}

func LoadUnsubscribeKey(lookup func(string) (string, bool)) ([32]byte, error) {
	key, err := loadSigningKey(lookup, "EMAIL_UNSUBSCRIBE_KEY_FILE")
	if err == nil && key == [32]byte{} {
		return key, errors.New("EMAIL_UNSUBSCRIBE_KEY_FILE cannot be all zeroes")
	}
	return key, err
}

func LoadTOTPKey(lookup func(string) (string, bool), unsubscribe [32]byte) ([32]byte, error) {
	key, err := loadSigningKey(lookup, "TOTP_KEY_FILE")
	if err == nil && (key == [32]byte{} || key == unsubscribe) {
		return [32]byte{}, errors.New("TOTP_KEY_FILE must use a separate nonzero key")
	}
	return key, err
}

func loadSigningKey(lookup func(string) (string, bool), name string) ([32]byte, error) {
	path, _ := lookup(name)
	if path == "" {
		return [32]byte{}, errors.New(name + " is required")
	}
	value, err := readSecretFile(path, name, strings.TrimSpace)
	if err != nil {
		return [32]byte{}, err
	}
	var key [32]byte
	if len(value) != hex.EncodedLen(len(key)) {
		return [32]byte{}, errors.New(name + " must contain exactly 32 hexadecimal-encoded bytes")
	}
	if _, err := hex.Decode(key[:], []byte(value)); err != nil {
		return [32]byte{}, errors.New(name + " must contain exactly 32 hexadecimal-encoded bytes")
	}
	return key, nil
}

func LoadWebBaseURL(lookup func(string) (string, bool)) (origin string, allowLocalHTTP bool, err error) {
	origin, _ = lookup("WEB_BASE_URL")
	badOrigin := errors.New("WEB_BASE_URL must be an HTTPS origin or HTTP on localhost or 127.0.0.1")
	if !validOrigin(origin) {
		return "", false, badOrigin
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return "", false, badOrigin
	}
	if parsed.Scheme == "https" {
		return origin, false, nil
	}
	if parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1" {
		return origin, true, nil
	}
	return "", false, badOrigin
}
