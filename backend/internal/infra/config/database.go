package config

import (
	"errors"
	"io"
	"net/url"
	"os"
	"strings"
)

const maxSecretFileBytes = 4096

// DatabaseURL reads a PostgreSQL URL and optionally supplies its password from a secret file.
func DatabaseURL(lookup func(string) (string, bool), urlKey, fileKey, role string) (string, error) {
	raw, _ := lookup(urlKey)
	if raw == "" {
		return "", errors.New(urlKey + " is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") ||
		u.Hostname() == "" || u.User.Username() != role || len(u.Path) < 2 {
		return "", errors.New(urlKey + " must be a PostgreSQL URL for " + role)
	}
	path, set := lookup(fileKey)
	if !set {
		return raw, nil
	}

	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", errors.New(urlKey + " contains invalid query parameters")
	}
	// pgx also accepts credentials and user overrides in URL query parameters.
	if _, hasPassword := u.User.Password(); hasPassword || query.Has("password") || query.Has("user") {
		return "", errors.New(urlKey + " must use URL userinfo without a password when " + fileKey + " is set")
	}
	password, err := readSecretFile(path, fileKey, trimPasswordLineEnding)
	if err != nil {
		return "", err
	}
	u.User = url.UserPassword(role, password)
	return u.String(), nil
}

func trimPasswordLineEnding(value string) string {
	return strings.TrimSuffix(strings.TrimSuffix(value, "\n"), "\r")
}

func readSecretFile(path, key string, trim func(string) string) (string, error) {
	file, err := os.Open(path) // #nosec G304 -- The operator configures the mounted secret path.
	if err != nil {
		return "", errors.New("could not open " + key)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxSecretFileBytes+1))
	if err != nil {
		return "", errors.New("could not read " + key)
	}
	if len(data) > maxSecretFileBytes {
		return "", errors.New(key + " exceeds 4096 bytes")
	}
	secret := trim(string(data))
	if secret == "" {
		return "", errors.New(key + " is empty")
	}
	return secret, nil
}
