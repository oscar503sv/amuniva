package email

import (
	"strings"
	"testing"
)

func TestFactorNotices(t *testing.T) {
	for _, locale := range []Locale{LocaleES, LocaleEN} {
		for _, kind := range []Kind{KindDeletionRequested, KindTOTPEnabled, KindTOTPDisabled, KindCodesRegenerated, KindRecoveryUsed} {
			msg, err := Render(kind, locale, FactorNoticeData{To: "synthetic@example.test", Remaining: 7})
			if err != nil {
				t.Fatal(err)
			}
			headers, err := msg.DeliveryHeaders()
			if err != nil || len(headers) != 0 || kind.Category() != Security || msg.Subject == "" || msg.HTML == "" || msg.Text == "" || strings.Contains(msg.HTML, "href=") {
				t.Fatal("invalid mandatory notice", kind, locale)
			}
			if kind == KindRecoveryUsed {
				want := "verificar tu identidad"
				if locale == LocaleEN {
					want = "verify your identity"
				}
				for _, body := range []string{msg.Text, msg.HTML} {
					if !strings.Contains(body, want) || !strings.Contains(body, "7") {
						t.Fatal("expected an operation-neutral recovery notice with the counter", locale)
					}
				}
			}
		}
	}
}
