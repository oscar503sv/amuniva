package main

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/infra/outbox"
)

type membershipHandler struct {
	store  userTokenStore
	sender email.Sender
	cfg    workerConfig
}

func noticeKind(row db.HouseholdEmail) email.Kind {
	switch row.Action {
	case "JOINED", "REJOINED":
		if row.Personal {
			return email.KindJoined
		}
		return email.KindMemberJoined
	case "LEFT", "REMOVED":
		if !row.Personal {
			return email.KindMemberLeft
		}
		if row.Action == "REMOVED" {
			return email.KindRemoved
		}
		return email.KindLeft
	default:
		return ""
	}
}

func (h membershipHandler) Handle(ctx context.Context, event outbox.Event) error {
	var id, space pgtype.UUID
	if event.Type != "household.membership.notice" || event.AggregateType != "household" ||
		id.Scan(event.EventID) != nil || space.Scan(event.AggregateID) != nil ||
		id.String() != event.EventID || space.String() != event.AggregateID || !id.Valid || !space.Valid {
		return errors.New("invalid membership notice")
	}
	// Resolve the original event, recipient and current permissions together.
	// Never trust a recipient supplied in an in-memory payload.
	row, err := h.store.HouseholdEmail(ctx, id, space)
	if err != nil || !row.Enabled {
		return err
	}
	token, err := email.UnsubscribeToken(h.cfg.unsubscribeKey, row.RecipientID, email.Notification)
	if err != nil {
		return err
	}
	msg, err := email.Render(noticeKind(row), email.Locale(row.Locale), email.HouseholdNoticeData{
		Action:        email.Action{To: row.Recipient, Footer: h.cfg.footer, ActionURL: h.cfg.webBaseURL + "/app?lang=" + row.Locale, AllowLocalHTTP: h.cfg.allowLocalHTTP},
		HouseholdName: row.HouseholdName, MemberName: row.MemberName, Preferences: email.Preferences{Household: row.Enabled},
		UnsubscribeURL: h.cfg.webBaseURL + "/email/unsubscribe?token=" + token,
	})
	if err != nil {
		return err
	}
	err = h.sender.Send(ctx, msg, event.EventID)
	if email.IsPermanent(err) {
		return nil
	}
	return err
}
