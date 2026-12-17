package config

import (
	"errors"
	"net/mail"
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
