// Package email renders and delivers account and optional emails.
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

const DefaultSupport = "support@amuniva.com"

type Kind string
type Locale string

const (
	KindDeletionRequested   Kind = "deletion_requested"
	KindTOTPEnabled         Kind = "totp_enabled"
	KindTOTPDisabled        Kind = "totp_disabled"
	KindCodesRegenerated    Kind = "codes_regenerated"
	KindRecoveryUsed        Kind = "recovery_used"
	KindChangeEmail         Kind = "change_email"
	KindEmailChanged        Kind = "email_changed"
	KindWelcome             Kind = "welcome"
	KindDataExported        Kind = "data_exported"
	KindPasswordChanged     Kind = "password_changed"
	KindVerifyEmail         Kind = "verify_email"
	KindResetPassword       Kind = "reset_password"
	KindBetaInvitation      Kind = "beta_invitation"
	KindHouseholdInvitation Kind = "household_invitation"

	LocaleES Locale = "es"
	LocaleEN Locale = "en"
)

// Action contains the destination and link common to transactional emails.
type Action struct {
	Footer    Footer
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

type ChangeEmailData struct {
	Action
	ExpiresInMinutes int
}
type EmailChangedData struct {
	To, MaskedEmail string
	Footer          Footer
}

type ResetPasswordData struct {
	Action
	ExpiresInMinutes int
}

type BetaInvitationData struct {
	Action
	ExpiresInDays int
}
type HouseholdInvitationData struct {
	Action
	InviterName   string
	HouseholdName string
	ExpiresInDays int
}

type WelcomeData struct{ Action }
type DataExportedData struct {
	To     string
	Footer Footer
}
type PasswordChangedData struct {
	To     string
	Footer Footer
}

type Footer struct {
	Support, PrivacyURL, TermsURL, PostalAddress string
	imageOrigin                                  string
}

// WithBrand accepts only a bare web origin. Invalid or absent branding must not
// prevent delivery, especially for security notices without an action link.
func (f Footer) WithBrand(origin string, allowLocalHTTP bool) Footer {
	f.imageOrigin = ""
	u, err := url.Parse(origin)
	if err == nil && origin == u.Scheme+"://"+u.Host && validActionURL(Action{ActionURL: origin, AllowLocalHTTP: allowLocalHTTP}) {
		f.imageOrigin = origin
	}
	return f
}

func legalURL(raw string, locale Locale) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	query := u.Query()
	query.Set("lang", string(locale))
	u.RawQuery = query.Encode()
	return u.String()
}

// ValidSupport accepts a single mailbox safe for both mailto and Reply-To.
func ValidSupport(address string) bool {
	a, err := mail.ParseAddress(address)
	return err == nil && a.Address == address && !strings.ContainsAny(address, "?#%&") && !HasHeaderControl(address)
}

func (f Footer) Validate() error {
	if f.Support != "" && !ValidSupport(f.Support) {
		return errors.New("invalid EMAIL_SUPPORT")
	}
	for _, link := range []string{f.PrivacyURL, f.TermsURL} {
		if link != "" && !validActionURL(Action{ActionURL: link}) {
			return errors.New("invalid email legal URL")
		}
	}
	if HasHeaderControl(f.PostalAddress) {
		return errors.New("invalid EMAIL_POSTAL_ADDRESS")
	}
	return nil
}

type Message struct {
	preferences                      Preferences
	unsubscribeURL                   string
	To, ReplyTo, Subject, HTML, Text string
	kind                             Kind
	locale                           Locale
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
	if _, err := message.DeliveryHeaders(); err != nil {
		return err
	}
	sender.Logger.InfoContext(ctx, "email delivery simulated", "email_kind", message.kind, "locale", message.locale, "idempotency_key", idempotencyKey)
	return nil
}

//go:embed templates/*
var templates embed.FS

var (
	subjects = texttemplate.Must(texttemplate.New("subjects").Option("missingkey=error").ParseFS(templates, "templates/*.subject"))
	plain    = texttemplate.Must(texttemplate.New("text").Option("missingkey=error").ParseFS(templates, "templates/*.txt"))
	html     = htmltemplate.Must(htmltemplate.New("html").Funcs(htmltemplate.FuncMap{
		// html/template strips comments. Preserve only these constant Outlook delimiters.
		"mso":    func() htmltemplate.HTML { return "<!--[if mso]>" },
		"endMSO": func() htmltemplate.HTML { return "<![endif]-->" },
	}).Option("missingkey=error").ParseFS(templates, "templates/*.html"))
)

func Render(kind Kind, locale Locale, data any) (Message, error) {
	if locale != LocaleES && locale != LocaleEN {
		return Message{}, errors.New("unsupported email locale")
	}

	var prefs Preferences
	var unsubscribe string
	var action Action
	var copyText content
	switch value := data.(type) {
	case VerifyEmailData:
		if kind != KindVerifyEmail || value.ExpiresInMinutes <= 0 {
			return Message{}, errors.New("invalid email verification data")
		}
		action = value.Action
		copyText = verification(locale, value.ExpiresInMinutes)
	case ChangeEmailData:
		if kind != KindChangeEmail || value.ExpiresInMinutes <= 0 {
			return Message{}, errors.New("invalid email change")
		}
		action, copyText = value.Action, changeEmail(locale, value.ExpiresInMinutes)
	case EmailChangedData:
		if kind != KindEmailChanged || !strings.Contains(value.MaskedEmail, "***@") {
			return Message{}, errors.New("invalid email change notice")
		}
		action, copyText = Action{To: value.To, Footer: value.Footer}, emailChanged(locale, value.MaskedEmail)
	case ResetPasswordData:
		if kind != KindResetPassword || value.ExpiresInMinutes <= 0 {
			return Message{}, errors.New("invalid password reset data")
		}
		action = value.Action
		copyText = reset(locale, value.ExpiresInMinutes)
	case BetaInvitationData:
		if kind != KindBetaInvitation || value.ExpiresInDays <= 0 {
			return Message{}, errors.New("invalid beta invitation")
		}
		action, copyText = value.Action, betaInvitation(locale, value.ExpiresInDays)
	case HouseholdInvitationData:
		if kind != KindHouseholdInvitation || value.ExpiresInDays <= 0 ||
			strings.TrimSpace(value.InviterName) == "" || strings.TrimSpace(value.HouseholdName) == "" {
			return Message{}, errors.New("invalid household invitation data")
		}
		action = value.Action
		copyText = invitation(locale, value)
	case HouseholdNoticeData:
		if kind.Category() != Notification || strings.TrimSpace(value.HouseholdName) == "" ||
			!validActionURL(Action{ActionURL: value.UnsubscribeURL, AllowLocalHTTP: value.AllowLocalHTTP}) ||
			strings.ContainsAny(value.UnsubscribeURL, "<>") {
			return Message{}, errors.New("invalid household notice")
		}
		prefs, unsubscribe = value.Preferences, value.UnsubscribeURL
		action, copyText = value.Action, householdNotice(kind, locale, value)
	case PlusData:
		if kind != KindPlus {
			return Message{}, errors.New("invalid billing notice")
		}
		var err error
		action = value.Action
		copyText, err = plusNotice(locale, value)
		if err != nil {
			return Message{}, err
		}
	case WelcomeData:
		if kind != KindWelcome {
			return Message{}, errors.New("invalid welcome data")
		}
		action, copyText = value.Action, welcome(locale)
	case FactorNoticeData:
		var err error
		copyText, err = factorNotice(kind, locale, value.Remaining)
		if err != nil {
			return Message{}, err
		}
		action = Action{To: value.To, Footer: value.Footer}
	case DataExportedData:
		if kind != KindDataExported {
			return Message{}, errors.New("invalid export notice")
		}
		action = Action{To: value.To, Footer: value.Footer}
		copyText = localized(locale,
			content{"Se descargaron tus datos", "Se inició una descarga de tus datos personales y financieros de Amuniva.", "", "Si no fuiste tú, cambia tu contraseña y contacta con soporte de inmediato.", "Este aviso de seguridad protege tu cuenta de Amuniva."},
			content{"Your data was downloaded", "A download of your personal and financial data from Amuniva started.", "", "If this wasn’t you, change your password and contact support immediately.", "This security notice helps protect your Amuniva account."})
	case PasswordChangedData:
		if kind != KindPasswordChanged {
			return Message{}, errors.New("invalid security notice")
		}
		action, copyText = Action{To: value.To, Footer: value.Footer}, passwordChanged(locale)
	default:
		return Message{}, errors.New("unsupported email template data")
	}
	recipient, err := mail.ParseAddress(action.To)
	if err != nil || HasHeaderControl(action.To) {
		return Message{}, errors.New("invalid email recipient")
	}
	if action.Footer.Support == "" {
		action.Footer.Support = DefaultSupport
	}
	if err := action.Footer.Validate(); err != nil {
		return Message{}, err
	}
	if (action.ActionURL != "" || copyText.Button != "") && !validActionURL(action) {
		return Message{}, errors.New("invalid email action URL")
	}

	action.Footer.PrivacyURL = legalURL(action.Footer.PrivacyURL, locale)
	action.Footer.TermsURL = legalURL(action.Footer.TermsURL, locale)
	name := string(kind) + "." + string(locale)
	view := struct {
		content
		Action
		LogoURL, LandscapeURL            string
		UnsubscribeURL, UnsubscribeLabel string
		English                          bool
		Locale                           Locale
	}{
		content: copyText, Action: action, Locale: locale, English: locale == LocaleEN,
		UnsubscribeURL: unsubscribe, UnsubscribeLabel: unsubscribeLabel(kind.Category(), locale),
	}
	if origin := action.Footer.imageOrigin; origin != "" {
		view.LogoURL = origin + "/assets/email-logo-v1.png"
		if kind == KindWelcome || kind == KindBetaInvitation || kind == KindHouseholdInvitation {
			view.LandscapeURL = origin + "/assets/email-landscape-v1.png"
		}
	}
	var subject, markup, body bytes.Buffer
	if subjects.ExecuteTemplate(&subject, name+".subject", data) != nil ||
		html.ExecuteTemplate(&markup, "base.html", view) != nil ||
		plain.ExecuteTemplate(&body, "base.txt", view) != nil {
		return Message{}, errors.New("could not render email template")
	}
	renderedSubject := subject.String()
	if err := ValidateSubject(renderedSubject); err != nil {
		return Message{}, err
	}
	return Message{
		preferences: prefs, unsubscribeURL: unsubscribe, To: recipient.Address, ReplyTo: action.Footer.Support, Subject: renderedSubject,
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
