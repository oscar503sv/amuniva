package email

import (
	"strings"
	"testing"
)

func TestFactorNotices(t *testing.T) {
	for _, locale := range []Locale{LocaleES, LocaleEN} {
		for _, kind := range []Kind{KindTOTPEnabled, KindTOTPDisabled, KindCodesRegenerated, KindRecoveryUsed} {
			msg, err := Render(kind, locale, FactorNoticeData{To: "synthetic@example.test", Remaining: 7})
			if err != nil {
				t.Fatal(err)
			}
			headers, err := msg.DeliveryHeaders()
			if err != nil || len(headers) != 0 || kind.Category() != Security || msg.Subject == "" || msg.HTML == "" || msg.Text == "" || strings.Contains(msg.HTML, "href=") {
				t.Fatal("invalid mandatory notice", kind, locale)
			}
			if kind == KindRecoveryUsed && (!strings.Contains(msg.Text, "7") || !strings.Contains(msg.HTML, "7")) {
				t.Fatal("missing counter")
			}
		}
	}
}
