package platform

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

var ErrGrantConflict = errors.New("manual grant changed")

type Plan struct {
	Name      string    `json:"name"`
	Version   int32     `json:"version"`
	Enforced  bool      `json:"enforced"`
	GrantID   string    `json:"grantId,omitempty"`
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

func (s *Service) plan(ctx context.Context, tx repository.Tx, space pgtype.UUID) (Plan, error) {
	r, err := tx.PlanForSpace(ctx, space)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Name: r.Plan, Version: r.Version, Enforced: s.policy.Enforced}
	if r.ManualGrantID.Valid {
		p.GrantID = r.ManualGrantID.String()
		p.ExpiresAt = r.ManualExpiresAt.Time.UTC()
	}
	return p, nil
}

func validReason(reason string) bool {
	n := utf8.RuneCountInString(reason)
	return n >= 3 && n <= 120 && !strings.Contains(reason, "@") && strings.IndexFunc(reason, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

type PlanAction string

const (
	GrantUser  PlanAction = "USER_PLUS_GRANT"
	RevokeUser PlanAction = "USER_PLUS_REVOKE"
	GrantHome  PlanAction = "HOUSEHOLD_PLUS_GRANT"
	RevokeHome PlanAction = "HOUSEHOLD_PLUS_REVOKE"
)

func (action PlanAction) permission() Permission {
	switch action {
	case GrantUser, RevokeUser, GrantHome, RevokeHome:
		return ManagePlans
	default:
		return ""
	}
}

func (s *Service) CheckPlanWrite(ctx context.Context, a Actor, target string, action PlanAction) error {
	return s.checkWrite(ctx, a, target, string(action), action.permission())
}

type PlanChange struct{ Reason, ExpiresAt, GrantID string }

func (s *Service) ChangePlan(ctx context.Context, a Actor, target string, action PlanAction, input PlanChange) error {
	id := parseID(target)
	op := operation{permission: action.permission(), action: string(action), target: id}
	return s.run(ctx, a, op, func(tx repository.Tx, op *operation) error {
		if !id.Valid {
			return ErrMissing
		}
		space, own, err := lockBeneficiary(ctx, tx, id, a.user, action)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		if own {
			op.action = "SELF_" + op.action
		}
		op.reason = strings.TrimSpace(input.Reason)
		if !validReason(op.reason) {
			return &identity.ValidationError{Fields: []string{"reason"}}
		}
		if own && a.role != "Owner" {
			return identity.ErrConsoleDenied
		}
		var n int64
		if action == GrantUser || action == GrantHome {
			var end pgtype.Timestamptz
			if input.ExpiresAt != "" {
				at, err := time.Parse(time.RFC3339, input.ExpiresAt)
				now := time.Now().UTC()
				maxExpiry := now.AddDate(10, 0, 0)
				// Match PostgreSQL calendar arithmetic for a February 29 start.
				if maxExpiry.Month() != now.Month() {
					maxExpiry = maxExpiry.AddDate(0, 0, -1)
				}
				if err != nil || !at.After(now) || at.After(maxExpiry) {
					return &identity.ValidationError{Fields: []string{"expiresAt"}}
				}
				end = pgtype.Timestamptz{Time: at, Valid: true}
			}
			n, err = tx.CreateGrant(ctx, repository.GrantPlus{SpaceID: space, Version: spaces.CurrentPlusVersion, Actor: a.user, ExpiresAt: end})
			if errors.Is(err, repository.ErrGrantExpiry) {
				return &identity.ValidationError{Fields: []string{"expiresAt"}}
			}
		} else {
			grant := parseID(input.GrantID)
			if !grant.Valid {
				return &identity.ValidationError{Fields: []string{"grantId"}}
			}
			n, err = tx.RevokePlus(ctx, repository.RevokePlus{SpaceID: space, ID: grant, RevokedBy: a.user})
		}
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrGrantConflict
		}
		return nil
	})
}

// WithActor already locked users in UUID order and revalidated the session.
func lockBeneficiary(ctx context.Context, tx repository.Tx, id, actor pgtype.UUID, action PlanAction) (pgtype.UUID, bool, error) {
	if action == GrantUser || action == RevokeUser {
		u, err := tx.ConsoleTarget(ctx, id)
		if err != nil {
			return id, false, err
		}
		if u.Status == "CLOSED" {
			return id, false, ErrMissing
		}
		space, err := tx.PersonalPlanSpace(ctx, id)
		if err != nil {
			return id, false, err
		}
		return space, actor == id, tx.LockPersonalPlan(ctx, space)
	}
	locked, err := tx.LockHousehold(ctx, id)
	if err != nil {
		return id, false, err
	}
	if !locked.Valid {
		return id, false, ErrMissing
	}
	home, err := tx.ConsoleActiveHome(ctx, actor)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return id, false, err
	}
	return id, home.SpaceID == id, nil
}
