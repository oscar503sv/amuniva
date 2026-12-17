package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
	sends bool
	calls int
}

func (s *tokenStoreFixture) IssueUserToken(context.Context, pgtype.UUID, pgtype.UUID, string, []byte) (string, string, bool, error) {
	s.calls++
	return "person@example.test", "en", s.sends, nil
}

type tokenSenderFixture struct {
	messages []email.Message
	keys     []string
}

func (s *tokenSenderFixture) Send(_ context.Context, message email.Message, key string) error {
	s.messages = append(s.messages, message)
	s.keys = append(s.keys, key)
	if len(s.messages) == 1 {
		return resend.ErrRetryable
	}
	return nil
}

func TestTokenEmailHandler(t *testing.T) {
	store, sender := &tokenStoreFixture{}, &tokenSenderFixture{}
	const kind = "identity.email_verification.requested"
	event := outbox.Event{
		Type: kind, EventID: "01900000-1234-7000-8000-123456781234",
		AggregateType: "user", AggregateID: "01900000-1234-7000-8000-123456781235",
		Payload: `{"user_id":"01900000-1234-7000-8000-123456781235"}`,
	}
	cfg := workerConfig{webBaseURL: "https://amuniva.example.test", emailTokenKey: [32]byte{1}}
	handler := buildRegistry(store, sender, cfg, slog.New(slog.DiscardHandler))[kind]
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
	if err := handler.Handle(t.Context(), event); err != nil {
		t.Fatal("retry failed")
	}
	if sender.messages[0] != sender.messages[1] || sender.keys[0] != event.EventID || sender.keys[1] != event.EventID ||
		!strings.Contains(sender.messages[0].HTML, "/verify-email#token=") ||
		!strings.Contains(sender.messages[0].Text, "/verify-email#token=") {
		t.Fatal("retry changed message or idempotency key, or link does not use a fragment")
	}
}
