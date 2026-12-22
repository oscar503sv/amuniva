package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email/resend"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

func TestDeriveEmailToken(t *testing.T) {
	key := [32]byte{1}
	token := deriveEmailToken(key, "EMAIL_VERIFY", "event-a")
	if len(token) != 43 || token != deriveEmailToken(key, "EMAIL_VERIFY", "event-a") ||
		token == deriveEmailToken(key, "PASSWORD_RESET", "event-a") ||
		token == deriveEmailToken(key, "EMAIL_VERIFY", "event-b") ||
		token == deriveEmailToken([32]byte{2}, "EMAIL_VERIFY", "event-a") {
		t.Fatal("invalid token derivation")
	}
}

type tokenStoreFixture struct {
	sends     bool
	calls     int
	expiresAt time.Time
}

func (s *tokenStoreFixture) IssueUserToken(context.Context, pgtype.UUID, pgtype.UUID, string, []byte) (string, string, time.Time, bool, error) {
	s.calls++
	return "person@example.test", "en", s.expiresAt, s.sends, nil
}

func (s *tokenStoreFixture) IssueHouseholdInvitation(context.Context, pgtype.UUID, pgtype.UUID, []byte) (string, string, time.Time, string, string, bool, error) {
	s.calls++
	return "person@example.test", "en", s.expiresAt, "Casa", "Alex", s.sends, nil
}

type tokenSenderFixture struct {
	messages []email.Message
	keys     []string
	err      error
}

func (s *tokenSenderFixture) Send(_ context.Context, message email.Message, key string) error {
	s.messages = append(s.messages, message)
	s.keys = append(s.keys, key)
	return s.err
}

func tokenEmailEvent(kind string) outbox.Event {
	return outbox.Event{
		Type: kind, EventID: "01900000-1234-7000-8000-123456781234",
		AggregateType: "user", AggregateID: "01900000-1234-7000-8000-123456781235",
		Payload: `{"user_id":"01900000-1234-7000-8000-123456781235"}`,
	}
}

func TestTokenEmailHandler(t *testing.T) {
	now := time.Unix(1000, 0)
	store := &tokenStoreFixture{expiresAt: now.Add(24 * time.Hour)}
	sender := &tokenSenderFixture{err: resend.ErrRetryable}
	const kind = "identity.email_verification.requested"
	event := tokenEmailEvent(kind)
	cfg := workerConfig{webBaseURL: "https://amuniva.example.test", emailTokenKey: [32]byte{1}}
	handler, ok := buildRegistry(store, sender, cfg, slog.New(slog.DiscardHandler))[kind].(tokenEmailHandler)
	if !ok {
		t.Fatal("verification handler is missing")
	}
	handler.now = func() time.Time { return now }
	for _, payload := range []string{
		`null`, `{}`, `{"user_id":"broken"}`, `{"user_id":null}`,
		`{"user_id":"01900000-1234-7000-8000-123456781234"}`,
		`{"user_id":"01900000-1234-7000-8000-123456781235","extra_id":"x"}`,
		`{"user_id":"01900000-1234-7000-8000-123456781235","user_id":"01900000-1234-7000-8000-123456781235"}`,
	} {
		bad := event
		bad.Payload = payload
		if err := handler.Handle(t.Context(), bad); err == nil {
			t.Fatal("accepted invalid payload")
		}
	}
	if store.calls != 0 {
		t.Fatal("invalid payload called store")
	}
	if err := handler.Handle(t.Context(), event); err != nil || len(sender.messages) != 0 {
		t.Fatal("skipped issuance should acknowledge without sending")
	}
	store.sends = true
	if err := handler.Handle(t.Context(), event); !errors.Is(err, resend.ErrRetryable) {
		t.Fatal("send failure should reach dispatcher")
	}
	sender.err = nil
	now = store.expiresAt.Add(-30 * time.Second)
	if err := handler.Handle(t.Context(), event); err != nil {
		t.Fatal("retry failed")
	}
	first, retry := sender.messages[0], sender.messages[1]
	if strings.ReplaceAll(first.HTML, "24 hours.", "1 min.") != retry.HTML ||
		strings.ReplaceAll(first.Text, "24 hours.", "1 min.") != retry.Text ||
		sender.keys[0] != event.EventID || sender.keys[1] != event.EventID ||
		!strings.Contains(first.HTML, "/verify-email?lang=en#token=") ||
		!strings.Contains(first.Text, "24 hours.") || !strings.Contains(retry.Text, "1 min.") {
		t.Fatal("retry should preserve the link and key and show the remaining minutes")
	}
}

func TestHouseholdInvitationEmailHandler(t *testing.T) {
	now := time.Unix(1000, 0)
	store := &tokenStoreFixture{expiresAt: now.Add(7 * 24 * time.Hour)}
	sender := &tokenSenderFixture{}
	event := outbox.Event{
		Type: "household.invitation.requested", EventID: "01900000-1234-7000-8000-123456781234",
		AggregateType: "household_invitation", AggregateID: "01900000-1234-7000-8000-123456781235",
		Payload: `{"invitation_id":"01900000-1234-7000-8000-123456781235"}`,
	}
	handler := householdInvitationEmailHandler{
		store: store, sender: sender, origin: "https://amuniva.example.test",
		logger: slog.New(slog.DiscardHandler), key: [32]byte{1}, now: func() time.Time { return now },
	}
	for _, payload := range []string{
		`null`, `{}`, `{"invitation_id":"broken"}`,
		`{"invitation_id":"01900000-1234-7000-8000-123456781234"}`,
		`{"invitation_id":"01900000-1234-7000-8000-123456781235","extra_id":"x"}`,
		`{"invitation_id":"01900000-1234-7000-8000-123456781235","invitation_id":"01900000-1234-7000-8000-123456781235"}`,
	} {
		bad := event
		bad.Payload = payload
		if err := handler.Handle(t.Context(), bad); err == nil {
			t.Fatal("accepted invalid household invitation payload")
		}
	}
	if store.calls != 0 {
		t.Fatal("invalid payload called store")
	}
	if err := handler.Handle(t.Context(), event); err != nil || len(sender.messages) != 0 {
		t.Fatal("skipped issuance should acknowledge without sending")
	}
	store.sends = true
	if err := handler.Handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if len(sender.messages) != 1 || sender.keys[0] != event.EventID ||
		!strings.Contains(sender.messages[0].HTML, "/household-invitations?lang=en#token=") ||
		!strings.Contains(sender.messages[0].Text, "Casa") ||
		!strings.Contains(sender.messages[0].Text, "Alex") ||
		!strings.Contains(sender.messages[0].Text, "7") {
		t.Fatal("household invitation email is missing link or data")
	}
	now = store.expiresAt
	if err := handler.Handle(t.Context(), event); err != nil || len(sender.messages) != 1 {
		t.Fatal("expired invitation should acknowledge without sending")
	}
}

func TestResetEmailExpiryAndPermanentRejection(t *testing.T) {
	now := time.Unix(1000, 0)
	store := &tokenStoreFixture{sends: true, expiresAt: now.Add(30 * time.Minute)}
	sender := &tokenSenderFixture{err: fmt.Errorf("%w: private provider details", resend.ErrPermanent)}
	var logs bytes.Buffer
	event := tokenEmailEvent("identity.password_reset.requested")
	handler := tokenEmailHandler{
		store: store, sender: sender, origin: "https://amuniva.example.test",
		logger: slog.New(slog.NewJSONHandler(&logs, nil)), purpose: "PASSWORD_RESET",
		now: func() time.Time { return now },
	}
	if err := handler.Handle(t.Context(), event); err != nil {
		t.Fatal("permanent rejection should acknowledge the event")
	}
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0].Text, "30 min.") ||
		!strings.Contains(sender.messages[0].HTML, "30 min.") ||
		!strings.Contains(sender.messages[0].Text, "/reset-password?lang=en#token=") {
		t.Fatal("fresh reset message must show the 30-minute expiration")
	}
	output := logs.String()
	for _, want := range []string{`"level":"WARN"`, `"reason":"send_permanent"`, event.EventID, event.Type} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing permanent rejection log field %s", want)
		}
	}
	for _, private := range []string{"private provider details", "person@example.test", "#token=", event.AggregateID} {
		if strings.Contains(output, private) {
			t.Fatal("permanent rejection log revealed private details")
		}
	}

	now = store.expiresAt
	if err := handler.Handle(t.Context(), event); err != nil || len(sender.messages) != 1 ||
		!strings.Contains(logs.String(), `"reason":"token_expired"`) {
		t.Fatal("expired token should acknowledge without attempting another send")
	}
}

func TestEmailSMTPPermanentFailureDroppedFirstAttempt(t *testing.T) {
	now := time.Unix(1000, 0)
	store := &tokenStoreFixture{sends: true, expiresAt: now.Add(30 * time.Minute)}
	sender := &tokenSenderFixture{
		err: fmt.Errorf("%w: private smtp details", email.ErrSMTPPermanent),
	}
	var logs bytes.Buffer
	event := tokenEmailEvent("identity.password_reset.requested")
	handler := tokenEmailHandler{
		store: store, sender: sender, origin: "https://amuniva.example.test",
		logger: slog.New(slog.NewJSONHandler(&logs, nil)), purpose: "PASSWORD_RESET",
		now: func() time.Time { return now },
	}
	if err := handler.Handle(t.Context(), event); err != nil {
		t.Fatal("permanent SMTP rejection should acknowledge the event on first attempt")
	}
	if len(sender.messages) != 1 || len(sender.keys) != 1 || sender.keys[0] != event.EventID {
		t.Fatal("permanent SMTP rejection should attempt delivery exactly once")
	}
	output := logs.String()
	for _, want := range []string{`"level":"WARN"`, `"reason":"send_permanent"`, event.EventID, event.Type} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing permanent SMTP rejection log field %s", want)
		}
	}
	for _, private := range []string{"private smtp details", "person@example.test", "#token=", event.AggregateID} {
		if strings.Contains(output, private) {
			t.Fatal("permanent SMTP rejection log revealed private details")
		}
	}
}

func (s *tokenStoreFixture) AccountEmail(context.Context, pgtype.UUID, pgtype.UUID, string) (string, string, error) {
	s.calls++
	if !s.sends {
		return "", "", nil
	}
	return "person@example.test", "en", nil
}

func TestAccountNoticeWarnings(t *testing.T) {
	for _, tc := range []struct {
		reason  string
		sends   bool
		origin  string
		sendErr error
		wantErr bool
	}{
		{"recipient_unavailable", false, "https://example.test", nil, false},
		{"render_failed", true, "invalid#token=private", nil, true},
		{"send_permanent", true, "https://example.test", fmt.Errorf("%w: private details", email.ErrPermanent), false},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			event := tokenEmailEvent("identity.welcome")
			store := &tokenStoreFixture{sends: tc.sends}
			sender := &tokenSenderFixture{err: tc.sendErr}
			h := buildRegistry(store, sender, workerConfig{webBaseURL: tc.origin}, logger)[event.Type]
			if err := h.Handle(t.Context(), event); (err != nil) != tc.wantErr {
				t.Fatal("unexpected retry decision")
			}
			output := logs.String()
			for _, want := range []string{`"level":"WARN"`, `"reason":"` + tc.reason + `"`, `"event_id":"` + event.EventID + `"`, `"event_type":"` + event.Type + `"`} {
				if !strings.Contains(output, want) {
					t.Fatalf("missing warning field %s", want)
				}
			}
			for _, private := range []string{event.AggregateID, "person@example.test", "#token=", "private"} {
				if strings.Contains(output, private) {
					t.Fatal("private notice details leaked")
				}
			}
		})
	}
}

func TestAccountNotices(t *testing.T) {
	for _, typ := range []string{"identity.deletion_requested", "identity.data_exported", "identity.welcome", "identity.password_changed", "identity.email_changed", "identity.totp_enabled", "identity.totp_disabled", "identity.codes_regenerated", "identity.recovery_used"} {
		store, sender := &tokenStoreFixture{}, &tokenSenderFixture{}
		h := buildRegistry(store, sender, workerConfig{webBaseURL: "https://example.test"}, slog.Default())[typ]
		event := tokenEmailEvent(typ)
		bad := event
		bad.AggregateID = event.EventID
		if h.Handle(t.Context(), bad) == nil || store.calls != 0 {
			t.Fatal("accepted mismatched user")
		}
		if h.Handle(t.Context(), event) != nil || len(sender.keys) != 0 {
			t.Fatal("sent to unavailable user")
		}
		store.sends = true
		for range 2 {
			if err := h.Handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
		}
		if sender.keys[0] != event.EventID || sender.keys[1] != event.EventID || strings.Contains(sender.messages[0].HTML, "#token") || strings.Contains(sender.messages[0].Text, "/app") != (typ == "identity.welcome") {
			t.Fatal("unsafe notice or unstable key")
		}
	}
}

func (s *tokenStoreFixture) HouseholdEmail(context.Context, pgtype.UUID, pgtype.UUID) (db.HouseholdEmail, error) {
	return db.HouseholdEmail{RecipientID: pgtype.UUID{Valid: true, Bytes: [16]byte{1}}, Recipient: "member@example.test", Locale: "en", HouseholdName: "Casa", MemberName: "Alex", Action: "REMOVED", Enabled: s.sends}, nil
}

func TestMembershipNotice(t *testing.T) {
	store, sender := &tokenStoreFixture{}, &tokenSenderFixture{}
	cfg := workerConfig{webBaseURL: "https://example.test", unsubscribeKey: [32]byte{1}}
	event := tokenEmailEvent("household.membership.notice")
	event.AggregateType = "household"
	handler := buildRegistry(store, sender, cfg, slog.Default())[event.Type]
	if handler.Handle(t.Context(), event) != nil || len(sender.keys) > 0 {
		t.Fatal("sent after opt-out")
	}
	store.sends = true
	for range 2 {
		if err := handler.Handle(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	if len(sender.keys) != 2 || sender.keys[0] != event.EventID || sender.keys[1] != event.EventID || !strings.Contains(sender.messages[0].Text, "Alex left") || strings.Contains(sender.messages[0].Text, "removed") {
		t.Fatal("unexpected peer notice")
	}
	headers, err := sender.messages[0].DeliveryHeaders()
	if err != nil {
		t.Fatal(err)
	}
	link := strings.TrimSuffix(strings.TrimPrefix(headers["List-Unsubscribe"], "<https://example.test/email/unsubscribe?token="), ">")
	if _, category, ok := email.VerifyUnsubscribe(cfg.unsubscribeKey, link); !ok || category != email.Notification {
		t.Fatal("invalid unsubscribe link")
	}
}

func (s *tokenStoreFixture) EmailChangeNotice(context.Context, pgtype.UUID, pgtype.UUID) (string, string, string, error) {
	s.calls++
	if !s.sends {
		return "", "", "", nil
	}
	return "previous@example.test", "en", "n***@example.test", nil
}

func TestEmailChangeEventRetries(t *testing.T) {
	store := &tokenStoreFixture{sends: true, expiresAt: time.Now().Add(30 * time.Minute)}
	sender := &tokenSenderFixture{}
	e := tokenEmailEvent("identity.email_change.requested")
	h := buildRegistry(store, sender, workerConfig{webBaseURL: "https://example.test", emailTokenKey: [32]byte{1}}, slog.Default())[e.Type]
	for range 2 {
		if err := h.Handle(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if len(sender.keys) != 2 || sender.keys[0] != e.EventID || sender.keys[1] != e.EventID || !strings.Contains(sender.messages[0].Text, "/confirm-email-change?lang=en#token=") || sender.messages[0].Text != sender.messages[1].Text {
		t.Fatal("unstable change link")
	}
}

func (s *tokenStoreFixture) FactorNotice(ctx context.Context, id, user pgtype.UUID, kind string) (string, string, int, error) {
	to, locale, err := s.AccountEmail(ctx, id, user, kind)
	return to, locale, 9, err
}

func TestBetaInvitationDelivery(t *testing.T) {
	store := &tokenStoreFixture{sends: true, expiresAt: time.Now().Add(7 * 24 * time.Hour)}
	sender := &tokenSenderFixture{}
	const kind = "beta.invitation.requested"
	cfg := workerConfig{webBaseURL: "https://app.example.test", emailTokenKey: [32]byte{1}}
	var logs bytes.Buffer
	handler := buildRegistry(store, sender, cfg, slog.New(slog.NewJSONHandler(&logs, nil)))[kind]
	event := tokenEmailEvent(kind)
	if handler.Handle(t.Context(), event) == nil || store.calls != 0 {
		t.Fatal("accepted a user payload")
	}
	event.AggregateType = "beta_invitation"
	event.Payload = fmt.Sprintf(`{"invitation_id":%q}`, event.AggregateID)
	for range 2 {
		if err := handler.Handle(t.Context(), event); err != nil {
			t.Fatal(err)
		}
	}
	token := deriveEmailToken(cfg.emailTokenKey, "BETA_INVITATION", event.EventID)
	if len(sender.messages) != 2 || sender.keys[0] != sender.keys[1] || strings.Contains(logs.String(), token) {
		t.Fatal("unsafe invitation retry")
	}
	for _, msg := range sender.messages {
		if !strings.Contains(msg.Text, cfg.webBaseURL+"/register?lang=en#token="+token) || !strings.Contains(msg.Text, "Plus") || strings.Contains(msg.HTML, "?token=") || strings.Contains(logs.String(), msg.To) {
			t.Fatal("unexpected invitation content")
		}
	}
}
