package config

import (
	"encoding/hex"
	"errors"
	"net/mail"
	"net/url"
	"strings"
)

type Email struct {
	Driver string
	From   string
	APIKey string
}

func LoadEmail(lookup func(string) (string, bool)) (Email, error) {
	driver, _ := lookup("EMAIL_DRIVER")
	switch driver {
	case "", "log":
		return Email{Driver: "log"}, nil
	case "resend":
		from, _ := lookup("EMAIL_FROM")
		if _, err := mail.ParseAddress(from); err != nil {
			return Email{}, errors.New("EMAIL_FROM must be a valid email address when EMAIL_DRIVER=resend")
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
	default:
		return Email{}, errors.New("EMAIL_DRIVER must be log or resend")
	}
}

// LoadEmailTokenKey reads the worker-only HMAC key without including file
// contents in errors.
func LoadEmailTokenKey(lookup func(string) (string, bool)) ([32]byte, error) {
	const name = "EMAIL_TOKEN_KEY_FILE"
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
