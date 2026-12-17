package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email/resend"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type userTokenStore interface {
	IssueUserToken(context.Context, pgtype.UUID, pgtype.UUID, string, []byte) (string, string, bool, error)
}

type tokenEmailHandler struct {
	store          userTokenStore
	sender         email.Sender
	logger         *slog.Logger
	key            [32]byte
	origin         string
	allowLocalHTTP bool
	purpose        string
}

func buildRegistry(store userTokenStore, sender email.Sender, cfg workerConfig, logger *slog.Logger) outbox.Registry {
	verify := tokenEmailHandler{
		store: store, sender: sender, logger: logger, key: cfg.emailTokenKey,
		origin: cfg.webBaseURL, allowLocalHTTP: cfg.allowLocalHTTP, purpose: "EMAIL_VERIFY",
	}
	reset := verify
	reset.purpose = "PASSWORD_RESET"
	return outbox.Registry{
		"identity.email_verification.requested": verify,
		"identity.password_reset.requested":     reset,
	}
}

func deriveEmailToken(key [32]byte, purpose, eventID string) string {
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("amuniva/user-token/v1|" + purpose + "|" + eventID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func tokenEventIDs(event outbox.Event) (eventID, userID pgtype.UUID, valid bool) {
	var payload map[string]string
	if event.AggregateType != "user" || !jsontext.Value(event.Payload).IsValid() ||
		json.Unmarshal([]byte(event.Payload), &payload) != nil ||
		len(payload) != 1 || payload["user_id"] != event.AggregateID {
		return eventID, userID, false
	}
	if eventID.Scan(event.EventID) != nil || userID.Scan(payload["user_id"]) != nil {
		return eventID, userID, false
	}
	valid = eventID.Valid && userID.Valid && eventID.String() == event.EventID &&
		userID.String() == payload["user_id"] && eventID.Bytes != [16]byte{} && userID.Bytes != [16]byte{}
	return eventID, userID, valid
}

func (h tokenEmailHandler) Handle(ctx context.Context, event outbox.Event) error {
	eventID, userID, valid := tokenEventIDs(event)
	if !valid {
		return errors.New("invalid token email event")
	}
	token := deriveEmailToken(h.key, h.purpose, eventID.String())
	hash := sha256.Sum256([]byte(token))
	recipient, locale, shouldSend, err := h.store.IssueUserToken(ctx, eventID, userID, h.purpose, hash[:])
	if err != nil {
		return err
	}
	if !shouldSend {
		h.logger.InfoContext(ctx, "token email skipped", "event_type", event.Type, "event_id", eventID.String(), "reason", "issuance_denied")
		return nil
	}
	action := email.Action{To: recipient, AllowLocalHTTP: h.allowLocalHTTP}
	var message email.Message
	if h.purpose == "EMAIL_VERIFY" {
		action.ActionURL = h.origin + "/verify-email#token=" + token
		message, err = email.Render(email.KindVerifyEmail, email.Locale(locale), email.VerifyEmailData{Action: action, ExpiresInMinutes: 1440})
	} else {
		action.ActionURL = h.origin + "/reset-password#token=" + token
		message, err = email.Render(email.KindResetPassword, email.Locale(locale), email.ResetPasswordData{Action: action, ExpiresInMinutes: 30})
	}
	if err != nil {
		h.logger.WarnContext(ctx, "token email failed", "event_type", event.Type, "event_id", eventID.String(), "reason", "render_failed")
		return err
	}
	if err := h.sender.Send(ctx, message, eventID.String()); err != nil {
		reason := "send_failed"
		switch {
		case errors.Is(err, resend.ErrPermanent):
			reason = "send_permanent"
		case errors.Is(err, resend.ErrRetryable):
			reason = "send_retryable"
		}
		h.logger.WarnContext(ctx, "token email failed", "event_type", event.Type, "event_id", eventID.String(), "reason", reason)
		return err
	}
	return nil
}
