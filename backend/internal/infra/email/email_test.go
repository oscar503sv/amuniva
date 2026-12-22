package email

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

const actionURL = "https://amuniva.example/account?token=fixture"
const recipient = "private@example.com"

func TestRender(t *testing.T) {
	action := Action{To: recipient, ActionURL: actionURL}
	for kind, data := range map[Kind]any{
		KindBetaInvitation: BetaInvitationData{Action: action, ExpiresInDays: 7},
		KindVerifyEmail:    VerifyEmailData{Action: action, ExpiresInMinutes: 20},
		KindResetPassword:  ResetPasswordData{Action: action, ExpiresInMinutes: 30},
		KindHouseholdInvitation: HouseholdInvitationData{
			Action: action, InviterName: "<script>inviter</script>",
			HouseholdName: "<script>household</script>", ExpiresInDays: 7,
		},
	} {
		for _, locale := range []Locale{LocaleES, LocaleEN} {
			t.Run(string(kind)+"/"+string(locale), func(t *testing.T) {
				message, err := Render(kind, locale, data)
				if err != nil {
					t.Fatal(err)
				}
				if message.To != recipient || message.Subject == "" ||
					!strings.Contains(message.HTML, `href="`+actionURL+`"`) ||
					!strings.Contains(message.Text, actionURL) {
					t.Fatal("missing email fields")
				}
				if kind == KindHouseholdInvitation &&
					(strings.Contains(message.HTML, "<script>") ||
						!strings.Contains(message.HTML, "&lt;script&gt;inviter") ||
						!strings.Contains(message.HTML, "&lt;script&gt;household")) {
					t.Fatal("HTML did not escape both names")
				}
			})
		}
	}
}

func TestValidateSubject(t *testing.T) {
	for _, subject := range []string{
		"Subject\r\nBcc: inbox@example.com",
		"Subject\n",
		"\tSubject",
		"Subject\x00",
		"Subject\x7f",
		strings.Repeat("á", 201),
	} {
		if err := ValidateSubject(subject); !errors.Is(err, ErrInvalidSubject) {
			t.Error("expected a typed error for an invalid subject")
		}
	}
	if err := ValidateSubject(strings.Repeat("á", 200)); err != nil {
		t.Fatal("expected the limit to count runes:", err)
	}
}

func TestRenderInvalid(t *testing.T) {
	action := Action{To: recipient, ActionURL: actionURL}
	verify := VerifyEmailData{Action: action, ExpiresInMinutes: 20}
	for _, tc := range []struct {
		name   string
		kind   Kind
		locale Locale
		data   any
	}{
		{"missing data", KindVerifyEmail, LocaleES, nil},
		{"wrong type", KindResetPassword, LocaleES, verify},
		{"unsupported kind", "other", LocaleES, verify},
		{"unsupported locale", KindVerifyEmail, "fr", verify},
		{"missing expiry", KindVerifyEmail, LocaleES, VerifyEmailData{Action: action}},
		{"missing invitation names", KindHouseholdInvitation, LocaleES, HouseholdInvitationData{Action: action, ExpiresInDays: 7}},
		{"invalid recipient", KindVerifyEmail, LocaleES, VerifyEmailData{Action: Action{To: "invalid", ActionURL: actionURL}, ExpiresInMinutes: 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Render(tc.kind, tc.locale, tc.data); err == nil {
				t.Fatal("expected invalid template input to fail")
			}
		})
	}
}

func TestActionURL(t *testing.T) {
	for _, tc := range []struct {
		url          string
		dev, allowed bool
	}{
		{actionURL, false, true},
		{"", false, false},
		{"http://localhost:5173/account", true, true},
		{"http://127.0.0.1/account", true, true},
		{"http://localhost/account", false, false},
		{"http://example.com/account", true, false},
		{"http://localhost.example.com/account", true, false},
		{"http://localhost@example.com/account", true, false},
		{"https:account", false, false},
		{"//example.com/account", false, false},
		{"/account", false, false},
		{"javascript:alert(1)", true, false},
	} {
		t.Run(tc.url, func(t *testing.T) {
			data := VerifyEmailData{Action: Action{To: recipient, ActionURL: tc.url, AllowLocalHTTP: tc.dev}, ExpiresInMinutes: 20}
			_, err := Render(KindVerifyEmail, LocaleEN, data)
			if (err == nil) != tc.allowed {
				t.Fatalf("unexpected render result: %v", err)
			}
		})
	}
}

func TestLogSender(t *testing.T) {
	var output bytes.Buffer
	sender := LogSender{Logger: slog.New(slog.NewJSONHandler(&output, nil))}
	message, err := Render(KindVerifyEmail, LocaleES, VerifyEmailData{
		Action: Action{To: recipient, ActionURL: actionURL}, ExpiresInMinutes: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(t.Context(), message, "fixture-event"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{recipient, message.Subject, actionURL, message.Text, message.HTML} {
		if strings.Contains(output.String(), value) {
			t.Fatal("email data leaked into log")
		}
	}
	for _, value := range []string{`"level":"INFO"`, `"email_kind":"verify_email"`, `"locale":"es"`, `"idempotency_key":"fixture-event"`} {
		if !strings.Contains(output.String(), value) {
			t.Fatal("missing email log metadata")
		}
	}
}

func hasNonSupportLink(markup string) bool {
	return strings.Contains(strings.ReplaceAll(markup, `href="mailto:`+DefaultSupport+`"`, ""), "href=")
}

func TestSharedLayout(t *testing.T) {
	f := Footer{Support: "support@example.test", PrivacyURL: "https://example.test/privacy", TermsURL: "https://example.test/terms", PostalAddress: "<Office>"}
	for _, locale := range []Locale{LocaleEN, LocaleES} {
		m, err := Render(KindWelcome, locale, WelcomeData{Action{To: recipient, ActionURL: actionURL, Footer: f}})
		if err != nil || !strings.Contains(m.HTML, "<v:roundrect") || strings.Contains(m.HTML, "<Office>") || m.ReplyTo != f.Support {
			t.Fatalf("invalid layout: %v", err)
		}
		for _, value := range []string{f.Support, f.TermsURL + "?lang=" + string(locale), f.PrivacyURL + "?lang=" + string(locale), actionURL} {
			if !strings.Contains(m.HTML, value) || !strings.Contains(m.Text, value) {
				t.Fatal("missing footer or action")
			}
		}
		m, err = Render(KindPasswordChanged, locale, PasswordChangedData{To: recipient})
		if err != nil || hasNonSupportLink(m.HTML) || strings.Contains(m.Text, "https:") {
			t.Fatal("unexpected link")
		}
	}
	for _, f := range []Footer{{Support: "invalid"}, {PrivacyURL: "javascript:alert(1)"}, {TermsURL: "http://example.test"}, {PostalAddress: "bad\nheader"}} {
		if f.Validate() == nil {
			t.Error("accepted invalid footer")
		}
	}
}

func TestLegalURLPreservesConfiguredPage(t *testing.T) {
	got := legalURL("https://example.test/legal?page=terms&lang=es#section", LocaleEN)
	if got != "https://example.test/legal?lang=en&page=terms#section" {
		t.Fatal("legal URL lost configured parameters or fragment")
	}
}

func TestEmailChanges(t *testing.T) {
	for _, locale := range []Locale{LocaleEN, LocaleES} {
		for kind, data := range map[Kind]any{
			KindChangeEmail:  ChangeEmailData{Action: Action{To: recipient, ActionURL: actionURL}, ExpiresInMinutes: 30},
			KindEmailChanged: EmailChangedData{To: recipient, MaskedEmail: "n***@example.test"},
		} {
			m, err := Render(kind, locale, data)
			if err != nil {
				t.Fatal(err)
			}
			if headers, err := m.DeliveryHeaders(); err != nil || len(headers) != 0 {
				t.Fatal("mandatory email must not support unsubscribe")
			}
			for _, body := range []string{m.HTML, m.Text} {
				if kind == KindEmailChanged && (!strings.Contains(body, "n***@example.test") || strings.Contains(body, "token=") || kind.Category() != Security) {
					t.Fatal("unsafe notice")
				}
				if kind == KindChangeEmail && (!strings.Contains(body, actionURL) || !strings.Contains(body, "30 min") || kind.Category() != Transactional) {
					t.Fatal("missing confirmation link or expiration")
				}
			}
		}
	}
}

func TestExportNotices(t *testing.T) {
	for locale, subject := range map[Locale]string{LocaleES: "Se descargaron tus datos", LocaleEN: "Your data was downloaded"} {
		msg, err := Render(KindDataExported, locale, DataExportedData{To: "synthetic@example.test"})
		if err != nil {
			t.Fatal(err)
		}
		headers, err := msg.DeliveryHeaders()
		if err != nil || len(headers) != 0 || KindDataExported.Category() != Security || msg.Subject != subject || !strings.Contains(msg.Text, subject) || hasNonSupportLink(msg.HTML) {
			t.Fatal("invalid mandatory export notice", locale)
		}
	}
}
