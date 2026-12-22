package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type householdInvitationEmailHandler struct {
	footer         email.Footer
	store          userTokenStore
	sender         email.Sender
	logger         *slog.Logger
	key            [32]byte
	origin         string
	allowLocalHTTP bool
	now            func() time.Time
}

func invitationEventIDs(event outbox.Event, aggregate string) (eventID, invitationID pgtype.UUID, valid bool) {
	var payload map[string]string
	if event.AggregateType != aggregate || !jsontext.Value(event.Payload).IsValid() ||
		json.Unmarshal([]byte(event.Payload), &payload) != nil ||
		len(payload) != 1 || payload["invitation_id"] != event.AggregateID {
		return eventID, invitationID, false
	}
	if eventID.Scan(event.EventID) != nil || invitationID.Scan(payload["invitation_id"]) != nil {
		return eventID, invitationID, false
	}
	valid = eventID.Valid && invitationID.Valid &&
		eventID.String() == event.EventID && invitationID.String() == payload["invitation_id"] &&
		eventID.Bytes != [16]byte{} && invitationID.Bytes != [16]byte{}
	return eventID, invitationID, valid
}

func (h householdInvitationEmailHandler) Handle(ctx context.Context, event outbox.Event) error {
	eventID, invitationID, valid := invitationEventIDs(event, "household_invitation")
	if !valid {
		return errors.New("invalid household invitation email event")
	}
	token := deriveEmailToken(h.key, "HOUSEHOLD_INVITATION", eventID.String())
	hash := sha256.Sum256([]byte(token))
	recipient, locale, expiresAt, householdName, inviterName, shouldSend, err :=
		h.store.IssueHouseholdInvitation(ctx, eventID, invitationID, hash[:])
	if err != nil {
		return err
	}
	if !shouldSend {
		h.logger.InfoContext(ctx, "household invitation email skipped",
			"event_type", event.Type, "event_id", eventID.String(), "reason", "issuance_denied")
		return nil
	}
	remaining := expiresAt.Sub(h.now())
	if remaining <= 0 {
		h.logger.InfoContext(ctx, "household invitation email skipped",
			"event_type", event.Type, "event_id", eventID.String(), "reason", "token_expired")
		return nil
	}
	days := int(math.Ceil(remaining.Hours() / 24))
	emailLocale := email.Locale(locale)
	if emailLocale != email.LocaleES && emailLocale != email.LocaleEN {
		emailLocale = email.LocaleES
	}
	if strings.TrimSpace(inviterName) == "" {
		inviterName = "Un administrador de Amuniva"
		if emailLocale == email.LocaleEN {
			inviterName = "An Amuniva admin"
		}
	}
	action := email.Action{Footer: h.footer,
		To: recipient, ActionURL: h.origin + "/household-invitations?lang=" + string(emailLocale) + "#token=" + token,
		AllowLocalHTTP: h.allowLocalHTTP,
	}
	message, err := email.Render(email.KindHouseholdInvitation, emailLocale, email.HouseholdInvitationData{
		Action: action, InviterName: inviterName, HouseholdName: householdName, ExpiresInDays: days,
	})
	if err != nil {
		h.logger.WarnContext(ctx, "household invitation email failed",
			"event_type", event.Type, "event_id", eventID.String(), "reason", "render_failed")
		return err
	}
	if err := h.sender.Send(ctx, message, eventID.String()); err != nil {
		if email.IsPermanent(err) {
			h.logger.WarnContext(ctx, "household invitation email dropped",
				"event_type", event.Type, "event_id", eventID.String(), "reason", "send_permanent")
			return nil
		}
		reason := "send_failed"
		if email.IsRetryable(err) {
			reason = "send_retryable"
		}
		h.logger.WarnContext(ctx, "household invitation email failed",
			"event_type", event.Type, "event_id", eventID.String(), "reason", reason)
		return err
	}
	return nil
}
