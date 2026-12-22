package email

import (
	"bytes"
	"log/slog"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestDeliveryPolicy(t *testing.T) {
	for _, k := range []Kind{KindVerifyEmail, KindResetPassword, KindBetaInvitation, KindHouseholdInvitation, KindWelcome, KindPasswordChanged} {
		want := Transactional
		if k == KindPasswordChanged {
			want = Security
		}
		headers, err := (Message{kind: k}).DeliveryHeaders()
		if k.Category() != want || err != nil || headers != nil {
			t.Fatal("mandatory email must have no unsubscribe headers")
		}
	}
	if (Preferences{Household: true}).Allows(Marketing) || !(Preferences{Marketing: true}).Allows(Marketing) || (Preferences{Marketing: true}).Allows(Notification) || (Preferences{}).Allows("") {
		t.Fatal("optional permissions are independent")
	}
	if _, err := (Message{}).DeliveryHeaders(); !IsPermanent(err) {
		t.Fatal("unclassified message allowed")
	}
	sender, err := NewSMTPSender("mailpit:1025", smtpFixtureFrom, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	const link = "https://example.test/email/unsubscribe?token=sample"
	for _, kind := range []Kind{KindJoined, KindLeft, KindRemoved, KindMemberJoined, KindMemberLeft} {
		if kind.Category() != Notification {
			t.Fatal("missing notification category")
		}
		for _, locale := range []Locale{LocaleEN, LocaleES} {
			data := HouseholdNoticeData{Action: Action{To: recipient, ActionURL: "https://example.test/app"}, HouseholdName: "<Casa>", MemberName: "<Alex>", UnsubscribeURL: link}
			m, err := Render(kind, locale, data)
			if err != nil {
				t.Fatal(err)
			}
			if !IsPermanent(sender.Send(t.Context(), m, "fixture")) || !IsPermanent((LogSender{}).Send(t.Context(), m, "fixture")) {
				t.Fatal("disabled notification sent")
			}
			data.Preferences.Household = true
			m, err = Render(kind, locale, data)
			if err != nil || !strings.Contains(m.HTML, "&lt;Casa&gt;") || strings.Contains(m.HTML, "<Alex>") || !strings.Contains(m.Text, link) || !strings.Contains(m.HTML, link) {
				t.Fatalf("invalid household email: %v", err)
			}
			label := unsubscribeLabel(Notification, locale)
			if !strings.Contains(m.HTML, label) || !strings.Contains(m.Text, label) {
				t.Fatal("missing notification unsubscribe label")
			}
			raw, _, err := sender.buildMessage(m, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil || parsed.Header.Get("List-Unsubscribe") != "<"+link+">" || parsed.Header.Get("List-Unsubscribe-Post") != "List-Unsubscribe=One-Click" {
				t.Fatal("missing MIME unsubscribe headers")
			}
		}
	}
}

func TestUnsubscribeScope(t *testing.T) {
	user := pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	key := [32]byte{7}
	for _, scope := range []Category{Marketing, Notification} {
		token, err := UnsubscribeToken(key, user, scope)
		got, c, ok := VerifyUnsubscribe(key, token)
		if err != nil || !ok || got != user || c != scope {
			t.Fatal("invalid round trip")
		}
		if _, _, ok := VerifyUnsubscribe([32]byte{8}, token); ok {
			t.Fatal("accepted wrong key")
		}
	}
	for _, scope := range []Category{Security, Transactional, ""} {
		if _, err := UnsubscribeToken(key, user, scope); err == nil {
			t.Fatal("signed mandatory category")
		}
	}
}

func TestUnsubscribeLabel(t *testing.T) {
	for _, tc := range []struct {
		category Category
		locale   Locale
		want     string
	}{
		{Notification, LocaleES, "Dejar de recibir avisos del hogar"},
		{Notification, LocaleEN, "Unsubscribe from household emails"},
		{Marketing, LocaleES, "Dejar de recibir correos comerciales"},
		{Marketing, LocaleEN, "Unsubscribe from marketing emails"},
		{Security, LocaleES, ""},
		{Transactional, LocaleEN, ""},
	} {
		if got := unsubscribeLabel(tc.category, tc.locale); got != tc.want {
			t.Fatalf("%s/%s: got %q", tc.category, tc.locale, got)
		}
	}
}
