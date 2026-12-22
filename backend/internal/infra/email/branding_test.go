package email

import (
	"regexp"
	"strings"
	"testing"
)

func TestBrandedTemplates(t *testing.T) {
	const origin = "https://app.example.test"
	footer := Footer{PrivacyURL: origin + "/privacy", TermsURL: origin + "/terms"}.WithBrand(origin, false)
	action := Action{Footer: footer, To: recipient, ActionURL: origin + "/app"}
	factor := FactorNoticeData{Footer: footer, To: recipient, Remaining: 1}
	notice := HouseholdNoticeData{Action: action, HouseholdName: "<Casa>", MemberName: "<Alex>", UnsubscribeURL: origin + "/email/unsubscribe?token=fixture"}
	templates := map[Kind]any{
		KindVerifyEmail:         VerifyEmailData{Action: action, ExpiresInMinutes: 20},
		KindChangeEmail:         ChangeEmailData{Action: action, ExpiresInMinutes: 20},
		KindResetPassword:       ResetPasswordData{Action: action, ExpiresInMinutes: 20},
		KindEmailChanged:        EmailChangedData{Footer: footer, To: recipient, MaskedEmail: "a***@example.test"},
		KindDataExported:        DataExportedData{Footer: footer, To: recipient},
		KindPasswordChanged:     PasswordChangedData{Footer: footer, To: recipient},
		KindWelcome:             WelcomeData{Action: action},
		KindBetaInvitation:      BetaInvitationData{Action: action, ExpiresInDays: 7},
		KindHouseholdInvitation: HouseholdInvitationData{Action: action, InviterName: "<Alex>", HouseholdName: "<Casa>", ExpiresInDays: 7},
		KindTOTPEnabled:         factor,
		KindTOTPDisabled:        factor,
		KindRecoveryUsed:        factor,
		KindCodesRegenerated:    factor,
		KindDeletionRequested:   factor,
		KindJoined:              notice,
		KindLeft:                notice,
		KindRemoved:             notice,
		KindMemberJoined:        notice,
		KindMemberLeft:          notice,
	}
	images := regexp.MustCompile(`(?i)<img\b[^>]*>`)
	for kind, data := range templates {
		for _, locale := range []Locale{LocaleES, LocaleEN} {
			t.Run(string(kind)+"/"+string(locale), func(t *testing.T) {
				m, err := Render(kind, locale, data)
				if err != nil {
					t.Fatal(err)
				}
				if len(m.HTML) > 16000 || !strings.Contains(m.HTML, `<html lang="`+string(locale)+`"`) || !strings.Contains(m.HTML, "Amuniva</td>") {
					t.Fatal("invalid brand, language or HTML size")
				}
				if !strings.Contains(m.HTML, `href="mailto:support@amuniva.com">support@amuniva.com</a>`) || !strings.Contains(m.Text, DefaultSupport) || m.ReplyTo != DefaultSupport {
					t.Fatal("missing support address")
				}
				for _, body := range []string{m.Text, m.HTML} {
					if strings.Contains(body, "Responde a este correo") || strings.Contains(body, "Reply to this email") {
						t.Fatal("unusable reply instructions")
					}
				}
				want := []string{origin + "/assets/email-logo-v1.png"}
				if kind == KindWelcome || kind == KindBetaInvitation || kind == KindHouseholdInvitation {
					want = append(want, origin+"/assets/email-landscape-v1.png")
				}
				tags := images.FindAllString(m.HTML, -1)
				if len(tags) != len(want) || strings.Contains(m.HTML, "srcset") || strings.Contains(m.HTML, "url(") {
					t.Fatal("unexpected image sources")
				}
				for i, tag := range tags {
					if !strings.Contains(tag, `src="`+want[i]+`"`) || !strings.Contains(tag, "alt=") || !strings.Contains(tag, "height=") || !strings.Contains(tag, "width=") {
						t.Fatal("invalid image or personalized URL")
					}
				}
			})
		}
	}
}

func TestBrandOrigin(t *testing.T) {
	for _, tc := range []struct {
		origin         string
		local, allowed bool
	}{
		{"", false, false}, {"https://app.example.test/path", false, false}, {"https://app.example.test?track=1", false, false},
		{"https://app.example.test#user", false, false}, {"https://user@app.example.test", false, false}, {"http://example.test", true, false},
		{"http://localhost:5173", false, false}, {"http://localhost:5173", true, true}, {"http://127.0.0.1", true, true},
	} {
		m, err := Render(KindPasswordChanged, LocaleES, PasswordChangedData{To: recipient, Footer: Footer{}.WithBrand(tc.origin, tc.local)})
		if err != nil || strings.Contains(m.HTML, "<img") != tc.allowed || !strings.Contains(m.HTML, "Amuniva</td>") {
			t.Errorf("unexpected fallback for %q: %v", tc.origin, err)
		}
	}
}

func TestInvitationExpiry(t *testing.T) {
	action := Action{To: recipient, ActionURL: actionURL}
	for _, tc := range []struct {
		locale Locale
		days   int
		want   string
	}{
		{LocaleES, 1, "vence en 1 día."}, {LocaleES, 7, "vence en 7 días."},
		{LocaleEN, 1, "expires in 1 day."}, {LocaleEN, 7, "expires in 7 days."},
	} {
		for kind, data := range map[Kind]any{
			KindBetaInvitation:      BetaInvitationData{Action: action, ExpiresInDays: tc.days},
			KindHouseholdInvitation: HouseholdInvitationData{Action: action, InviterName: "Alex", HouseholdName: "Casa", ExpiresInDays: tc.days},
		} {
			m, err := Render(kind, tc.locale, data)
			if err != nil || !strings.Contains(m.Text, tc.want) || !strings.Contains(m.HTML, tc.want) {
				t.Errorf("%s: missing %q", kind, tc.want)
			}
		}
	}
}
