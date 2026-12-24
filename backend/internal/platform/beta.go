package platform

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
)

type BetaInvitation struct {
	UserID    string    `json:"userId,omitempty"`
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Locale    string    `json:"locale"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type BetaPage struct {
	Items []BetaInvitation `json:"items"`
	Next  string           `json:"next,omitempty"`
}

func (s *Service) ListBeta(ctx context.Context, a Actor, cursor, status string) (BetaPage, error) {
	var page BetaPage
	err := s.run(ctx, a, operation{permission: ManageBeta, action: "BETA_LIST"}, func(tx repository.Tx, op *operation) error {
		op.target = a.user
		id := parseID(cursor)
		if cursor != "" && !id.Valid {
			return invalid("cursor")
		}
		switch status {
		case "", "PENDING", "ACCEPTED", "EXPIRED", "CANCELLED":
		default:
			return invalid("status")
		}
		rows, err := tx.BetaPage(ctx, repository.BetaFilter{CursorID: id, State: status})
		if err != nil {
			return err
		}
		page.Items = make([]BetaInvitation, 0, len(rows))
		for i, r := range rows {
			if i == 25 {
				page.Next = rows[i-1].ID.String()
				break
			}
			page.Items = append(page.Items, BetaInvitation{r.AcceptedBy.String(), r.ID.String(), r.Email, r.Locale, r.Status, r.CreatedAt.Time.UTC(), r.ExpiresAt.Time.UTC()})
		}
		return nil
	})
	return page, err
}

type BetaAction string

const (
	Invite     BetaAction = "BETA_CREATE"
	ResendBeta BetaAction = "BETA_RESEND"
	CancelBeta BetaAction = "BETA_CANCEL"
)

func (s *Service) CheckBetaWrite(ctx context.Context, a Actor, target string, action BetaAction) error {
	switch action {
	case Invite, ResendBeta, CancelBeta:
		return s.checkWrite(ctx, a, target, string(action), ManageBeta)
	default:
		return identity.ErrConsoleDenied
	}
}

func (s *Service) ChangeBeta(ctx context.Context, a Actor, action BetaAction, target, address, locale string) error {
	return s.run(ctx, a, operation{permission: ManageBeta, action: string(action)}, func(tx repository.Tx, op *operation) error {
		var old pgtype.UUID
		switch action {
		case Invite:
			email, ok := identity.NormalizeEmail(address)
			if !ok {
				return invalid("email")
			}
			if locale != "es" && locale != "en" {
				return invalid("locale")
			}
			address = email
			// Serialize sends across operators before checking the open slot and quota.
			if err := tx.LockBetaRecipient(ctx, address); err != nil {
				return err
			}
			row, err := tx.OpenBetaInvitation(ctx, address)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if row.Live {
				op.target = row.ID
				return nil
			}
			old = row.ID
		case ResendBeta, CancelBeta:
			old = parseID(target)
			op.target = old
			if !old.Valid {
				return ErrMissing
			}
			email, err := tx.BetaAddress(ctx, old)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrMissing
			}
			if err != nil {
				return err
			}
			if err := tx.LockBetaRecipient(ctx, email); err != nil {
				return err
			}
			row, err := tx.LockBetaInvitation(ctx, old)
			if errors.Is(err, pgx.ErrNoRows) || row.AcceptedAt.Valid {
				return ErrMissing
			}
			if err != nil {
				return err
			}
			if row.CancelledAt.Valid {
				return nil
			} // replay cannot affect a replacement
			if action == CancelBeta {
				return tx.CancelBetaInvitation(ctx, old)
			}
			address, locale = row.Email, row.Locale
		default:
			return identity.ErrConsoleDenied
		}
		exists, err := tx.BetaAccountExists(ctx, address)
		if err != nil {
			return err
		}
		if exists {
			op.target = a.user
			return nil
		}
		wait, err := tx.BetaRecipientWait(ctx, address)
		if err != nil {
			return err
		}
		if wait > 0 {
			return &Limit{time.Duration(wait) * time.Second}
		}
		if old.Valid {
			if err := tx.CancelBetaInvitation(ctx, old); err != nil {
				return err
			}
		}
		id, err := tx.CreateBetaInvitation(ctx, repository.BetaInput{Email: address, Locale: locale})
		if err != nil {
			return err
		}
		op.target = id
		return tx.EnqueueBetaInvitation(ctx, id)
	})
}
