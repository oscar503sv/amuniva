package email

import (
	"strings"
	"testing"
)

func TestPlusNotices(t *testing.T) {
	const end = "2030-01-31 19:30 UTC"
	for _, locale := range []Locale{LocaleES, LocaleEN} {
		for _, kind := range []string{"plus.receipt", "plus.week", "plus.day", "plus.expiry"} {
			msg, err := Render(KindPlus, locale, PlusData{Action: Action{To: "test@example.test", ActionURL: "https://app.example.test/app/plus"}, Event: kind, Deadline: end})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = msg.DeliveryHeaders(); err != nil || !strings.Contains(msg.Text, end) || !strings.Contains(msg.HTML, end) || strings.ContainsAny(msg.Subject, "$0123456789@") {
				t.Error("invalid Plus notification")
			}
		}
	}
}
