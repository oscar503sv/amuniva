package config

import (
	"strings"
	"testing"
)

func TestLoadEmailSMTP(t *testing.T) {
	base := func() map[string]string {
		return map[string]string{
			"EMAIL_DRIVER": "smtp",
			"APP_ENV":      "development",
			"EMAIL_FROM":   "Amuniva <no-reply@mail.amuniva.com>",
			"SMTP_ADDR":    "mailpit:1025",
		}
	}
	cfg, err := LoadEmail(lookup(base()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Driver != "smtp" || cfg.SMTPAddr != "mailpit:1025" ||
		cfg.From != "Amuniva <no-reply@mail.amuniva.com>" || cfg.APIKey != "" {
		t.Fatal("unexpected SMTP configuration")
	}

	for _, addr := range []string{
		"mailpit:1025", "MAILPIT:2525", "localhost:1025", "127.0.0.1:1025",
		"127.0.0.2:1025", "[::1]:1025", "[::ffff:127.0.0.1]:1025",
	} {
		values := base()
		values["SMTP_ADDR"] = addr
		cfg, err := LoadEmail(lookup(values))
		if err != nil || cfg.SMTPAddr != addr {
			t.Fatalf("rejected valid local SMTP address %q: %v", addr, err)
		}
	}

	for _, env := range []string{"", "production", "test", "staging", "Development", " development", "development "} {
		values := base()
		values["APP_ENV"] = env
		if _, err := LoadEmail(lookup(values)); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
			t.Fatalf("accepted SMTP outside development for APP_ENV=%q", env)
		}
	}
	values := base()
	delete(values, "APP_ENV")
	if _, err := LoadEmail(lookup(values)); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Fatal("accepted SMTP without APP_ENV")
	}

	for _, from := range []string{
		"", "invalid", "private-input\r\nBcc: other@example.com",
		"Amuniva <no-reply@mail.amuniva.com>\r\nX: private-input",
	} {
		values := base()
		values["EMAIL_FROM"] = from
		if _, err := LoadEmail(lookup(values)); err == nil || !strings.Contains(err.Error(), "EMAIL_FROM") {
			t.Fatalf("accepted invalid EMAIL_FROM %q", from)
		}
	}

	for _, addr := range []string{
		"", "mailpit", "mailpit:", ":1025", "mailpit:0", "mailpit:65536",
		"mailpit:private-input", "mailpit:1025\r\nX: private-input",
		"smtp.example.com:1025", "10.0.0.1:1025", "192.168.1.5:1025",
		"mailpit.evil.test:1025", "127.0.0.1.evil.test:1025", "0.0.0.0:1025",
		"[::2]:1025", "private-input:1025", "localhoſt:1025",
	} {
		values := base()
		values["SMTP_ADDR"] = addr
		_, err := LoadEmail(lookup(values))
		if err == nil || !strings.Contains(err.Error(), "SMTP_ADDR") {
			t.Fatalf("accepted invalid SMTP_ADDR %q", addr)
		}
		if strings.Contains(err.Error(), "private-input") {
			t.Fatal("SMTP_ADDR error leaked the rejected value")
		}
	}
}

func TestLoadEmailLogIgnoresSMTPVariables(t *testing.T) {
	for _, values := range []map[string]string{
		{},
		{"EMAIL_DRIVER": "log", "APP_ENV": "production", "SMTP_ADDR": "smtp.example.com:25"},
	} {
		cfg, err := LoadEmail(lookup(values))
		if err != nil || cfg.Driver != "log" || cfg.SMTPAddr != "" || cfg.From != "" {
			t.Fatalf("unexpected log configuration: %+v, %v", cfg, err)
		}
	}
}
