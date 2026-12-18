// Package email renders and delivers transactional email.
package email

import (
	"bytes"
	"context"
	"embed"
	"errors"
	htmltemplate "html/template"
	"log/slog"
	"net/mail"
	"net/url"
	"strings"
	texttemplate "text/template"
	"unicode/utf8"
)

type Kind string
type Locale string

const (
	KindVerifyEmail         Kind = "verify_email"
	KindResetPassword       Kind = "reset_password"
	KindHouseholdInvitation Kind = "household_invitation"

	LocaleES Locale = "es"
	LocaleEN Locale = "en"
)

// Action contains the destination and link common to transactional emails.
type Action struct {
	To        string
	ActionURL string
	// AllowLocalHTTP must come from a development-only configuration signal.
	// It must always be false in production.
	AllowLocalHTTP bool
}

type VerifyEmailData struct {
	Action
	ExpiresInMinutes int
}

type ResetPasswordData struct {
	Action
	ExpiresInMinutes int
}

type HouseholdInvitationData struct {
	Action
	InviterName   string
	HouseholdName string
	ExpiresInDays int
}

type Message struct {
	To, Subject, HTML, Text string
	kind                    Kind
	locale                  Locale
}

// ErrInvalidSubject identifies a subject with control characters or an invalid length.
var ErrInvalidSubject = errors.New("email subject must contain 1 to 200 characters and no ASCII control characters")

var (
	// ErrPermanent identifies a delivery failure that retrying will not fix.
	ErrPermanent = errors.New("permanent email delivery error")
	// ErrRetryable identifies a delivery failure that may succeed on retry.
	ErrRetryable = errors.New("retryable email delivery error")
)

// IsPermanent reports whether err is a non-retryable delivery failure from any adapter.
func IsPermanent(err error) bool { return errors.Is(err, ErrPermanent) }

// IsRetryable reports whether err is a retryable delivery failure from any adapter.
func IsRetryable(err error) bool { return errors.Is(err, ErrRetryable) }

// ValidateSubject checks a subject rendered from a template or supplied directly.
func ValidateSubject(subject string) error {
	if len(subject) == 0 || utf8.RuneCountInString(subject) > 200 || HasHeaderControl(subject) {
		return ErrInvalidSubject
	}
	return nil
}

// HasHeaderControl reports whether a header value contains ASCII control characters.
func HasHeaderControl(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool {
		return r < 0x20 || r == 0x7f
	}) >= 0
}

type Sender interface {
	Send(ctx context.Context, message Message, idempotencyKey string) error
}

type LogSender struct {
	Logger *slog.Logger
}

func (sender LogSender) Send(ctx context.Context, message Message, idempotencyKey string) error {
	sender.Logger.InfoContext(ctx, "email delivery simulated", "email_kind", message.kind, "locale", message.locale, "idempotency_key", idempotencyKey)
	return nil
}

//go:embed templates/*
var templates embed.FS

var (
	subjects = texttemplate.Must(texttemplate.New("subjects").Option("missingkey=error").ParseFS(templates, "templates/*.subject"))
	plain    = texttemplate.Must(texttemplate.New("text").Option("missingkey=error").ParseFS(templates, "templates/*.txt"))
	html     = htmltemplate.Must(htmltemplate.New("html").Option("missingkey=error").ParseFS(templates, "templates/*.html"))
)

func Render(kind Kind, locale Locale, data any) (Message, error) {
	if locale != LocaleES && locale != LocaleEN {
		return Message{}, errors.New("unsupported email locale")
	}

	var action Action
	switch value := data.(type) {
	case VerifyEmailData:
		if kind != KindVerifyEmail || value.ExpiresInMinutes <= 0 {
			return Message{}, errors.New("invalid email verification data")
		}
		action = value.Action
	case ResetPasswordData:
		if kind != KindResetPassword || value.ExpiresInMinutes <= 0 {
			return Message{}, errors.New("invalid password reset data")
		}
		action = value.Action
	case HouseholdInvitationData:
		if kind != KindHouseholdInvitation || value.ExpiresInDays <= 0 ||
			strings.TrimSpace(value.InviterName) == "" || strings.TrimSpace(value.HouseholdName) == "" {
			return Message{}, errors.New("invalid household invitation data")
		}
		action = value.Action
	default:
		return Message{}, errors.New("unsupported email template data")
	}
	recipient, err := mail.ParseAddress(action.To)
	if err != nil || HasHeaderControl(action.To) {
		return Message{}, errors.New("invalid email recipient")
	}
	if !validActionURL(action) {
		return Message{}, errors.New("invalid email action URL")
	}

	name := string(kind) + "." + string(locale)
	var subject, markup, body bytes.Buffer
	if subjects.ExecuteTemplate(&subject, name+".subject", data) != nil ||
		html.ExecuteTemplate(&markup, name+".html", data) != nil ||
		plain.ExecuteTemplate(&body, name+".txt", data) != nil {
		return Message{}, errors.New("could not render email template")
	}
	renderedSubject := subject.String()
	if err := ValidateSubject(renderedSubject); err != nil {
		return Message{}, err
	}
	return Message{
		To: recipient.Address, Subject: renderedSubject,
		HTML: markup.String(), Text: body.String(), kind: kind, locale: locale,
	}, nil
}

func validActionURL(action Action) bool {
	u, err := url.Parse(action.ActionURL)
	if err != nil || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(action.ActionURL, "\\ \t\r\n") {
		return false
	}
	return u.Scheme == "https" || (action.AllowLocalHTTP && u.Scheme == "http" &&
		(u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))
}
