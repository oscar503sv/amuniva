package platform

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

var ErrHouseholdConflict = errors.New("incompatible household membership")

const maxSearchLength = 254

type User struct {
	Plan                Plan           `json:"plan"`
	ConsoleOwner        bool           `json:"consoleOwner,omitempty"`
	ID                  string         `json:"userId"`
	Email               string         `json:"email"`
	Status              string         `json:"status"`
	CreatedAt           time.Time      `json:"createdAt"`
	DeletionScheduledAt time.Time      `json:"deletionScheduledAt,omitzero"`
	Verified            bool           `json:"verified"`
	TOTP                bool           `json:"totp"`
	LastLogin           time.Time      `json:"lastLogin,omitzero"`
	Sessions            int32          `json:"sessions"`
	LegalVersion        string         `json:"legalVersion,omitempty"`
	AcceptedAt          time.Time      `json:"acceptedAt,omitzero"`
	Households          []HouseholdRef `json:"households"`
}

type HouseholdRef struct {
	ID   string `json:"householdId"`
	Name string `json:"name"`
}

type Household struct {
	Plan Plan `json:"plan"`
	HouseholdRef
	CreatedAt time.Time `json:"createdAt"`
	Members   []Member  `json:"members"`
}

type Member struct {
	UserID   string    `json:"userId,omitempty"`
	Role     string    `json:"role"`
	Status   string    `json:"status"`
	JoinedAt time.Time `json:"joinedAt"`
}

type Limit struct{ Retry time.Duration }

func (*Limit) Error() string { return "console quota exceeded" }

func parseID(input string) pgtype.UUID {
	var id pgtype.UUID
	if err := id.Scan(input); err != nil || id.String() != strings.ToLower(input) {
		return pgtype.UUID{}
	}
	return id
}

type operation struct {
	permission Permission
	action     string
	target     pgtype.UUID
	reason     string
}

// Audit domain rejections as well as successes. A database error (including
// audit failure) rolls the entire transaction back and releases no result.
func (s *Service) run(ctx context.Context, a Actor, op operation, fn func(repository.Tx, *operation) error) error {
	if !a.allows(op.permission) {
		return identity.ErrConsoleDenied
	}
	var rejection error
	err := s.store.WithActor(ctx, a.user, op.target, a.session, func(tx repository.Tx, role string) error {
		// The response can depend on privileges beyond the route permission
		// (e.g. Owner protection). Never project it using a stale role.
		if a.role != role {
			return identity.ErrConsoleDenied
		}
		if op.permission == ManageBeta {
			wait, err := tx.BetaActorWait(ctx, a.user)
			if err != nil {
				return err
			}
			if wait > 0 {
				return &Limit{time.Duration(wait) * time.Second}
			}
		}
		if op.permission == Payments {
			wait, err := tx.ConsolePaymentWait(ctx, a.user)
			if err != nil {
				return err
			}
			if wait > 0 {
				return &Limit{time.Duration(wait) * time.Second}
			}
		}
		if op.permission == Directory {
			wait, err := tx.ConsoleSearchWait(ctx, a.user)
			if err != nil {
				return err
			}
			if wait > 0 {
				return &Limit{time.Duration(wait) * time.Second}
			}
		}
		rejection = fn(tx, &op)
		if rejection != nil {
			var validation *identity.ValidationError
			var limited *Limit
			if !errors.Is(rejection, ErrGrantConflict) && !errors.Is(rejection, ErrMissing) && !errors.Is(rejection, ErrHouseholdConflict) &&
				!errors.Is(rejection, identity.ErrConsoleDenied) && !errors.As(rejection, &validation) && !errors.As(rejection, &limited) {
				return rejection
			}
			op.reason = ""
		}
		return tx.Record(ctx, a.user, op.target, op.action, op.reason, rejection == nil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	return rejection
}

func (s *Service) SearchUser(ctx context.Context, a Actor, input string) (User, error) {
	var user User
	err := s.run(ctx, a, operation{permission: Directory, action: "USER_SEARCH"}, func(tx repository.Tx, op *operation) error {
		if utf8.RuneCountInString(input) > maxSearchLength {
			return &identity.ValidationError{Fields: []string{"query"}}
		}
		id := parseID(strings.TrimSpace(input))
		email, ok := identity.NormalizeEmail(input)
		if !id.Valid && !ok {
			return &identity.ValidationError{Fields: []string{"query"}}
		}
		r, err := tx.User(ctx, id, email)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		op.target = r.ID
		homes, err := tx.ConsoleMemberships(ctx, r.ID)
		if err != nil {
			return err
		}
		user = User{
			ConsoleOwner: a.allows(Moderate) && r.IsOwner,
			ID:           r.ID.String(), Email: r.Email, Status: r.Status, CreatedAt: r.CreatedAt.Time.UTC(),
			DeletionScheduledAt: r.DeletionScheduledAt.Time.UTC(), Verified: r.Verified, TOTP: r.Totp, LastLogin: r.LastLogin.Time.UTC(),
			Sessions: r.Sessions, LegalVersion: r.LegalVersion, AcceptedAt: r.RecordedAt.Time.UTC(), Households: make([]HouseholdRef, 0, len(homes))}
		space, err := tx.PersonalPlanSpace(ctx, r.ID)
		if err != nil {
			return err
		}
		user.Plan, err = s.plan(ctx, tx, space)
		if err != nil {
			return err
		}
		for _, h := range homes {
			user.Households = append(user.Households, HouseholdRef{h.SpaceID.String(), h.Name})
		}
		return nil
	})
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *Service) SearchHousehold(ctx context.Context, a Actor, input string) (Household, error) {
	var home Household
	err := s.run(ctx, a, operation{permission: Directory, action: "HOUSEHOLD_SEARCH"}, func(tx repository.Tx, op *operation) error {
		if utf8.RuneCountInString(input) > maxSearchLength {
			return &identity.ValidationError{Fields: []string{"query"}}
		}
		id := parseID(strings.TrimSpace(input))
		if !id.Valid {
			return &identity.ValidationError{Fields: []string{"query"}}
		}
		r, err := tx.ConsoleHousehold(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		op.target = r.SpaceID
		members, err := tx.ConsoleMembers(ctx, id)
		if err != nil {
			return err
		}
		home = Household{HouseholdRef: HouseholdRef{id.String(), r.Name}, CreatedAt: r.CreatedAt.Time.UTC(), Members: make([]Member, 0, len(members))}
		home.Plan, err = s.plan(ctx, tx, r.SpaceID)
		if err != nil {
			return err
		}
		for _, m := range members {
			home.Members = append(home.Members, Member{m.Member, m.Role, m.Status, m.JoinedAt.Time.UTC()})
		}
		return nil
	})
	if err != nil {
		return Household{}, err
	}
	return home, nil
}

type Action string

const (
	Suspend        Action = "SUSPEND"
	Reactivate     Action = "REACTIVATE"
	RevokeSessions Action = "REVOKE_SESSIONS"
	Resend         Action = "RESEND_VERIFICATION"
)

func (action Action) Permission() Permission {
	switch action {
	case Suspend, Reactivate:
		return Moderate
	case RevokeSessions, Resend:
		return Support
	default:
		return ""
	}
}

// CheckAction rejects and records a forbidden attempt before parsing a reason
// or reading or locking any target account. Act rechecks under the actor lock.
func (s *Service) CheckAction(ctx context.Context, a Actor, target string, action Action) error {
	return s.checkWrite(ctx, a, target, string(action), action.Permission())
}

func (s *Service) checkWrite(ctx context.Context, a Actor, target, action string, permission Permission) error {
	if !a.allows(Self) || permission == "" {
		return identity.ErrConsoleDenied
	}
	if a.allows(permission) {
		return nil
	}
	if err := s.store.Denied(ctx, a.user, parseID(target), action); err != nil {
		return err
	}
	return identity.ErrConsoleDenied
}

func (s *Service) Act(ctx context.Context, a Actor, target string, action Action, reason string) error {
	id := parseID(target)
	op := operation{permission: action.Permission(), action: string(action), target: id}
	return s.run(ctx, a, op, func(tx repository.Tx, op *operation) error {
		if !id.Valid {
			return ErrMissing
		}
		if action.Permission() == Moderate {
			reason = strings.TrimSpace(reason)
			if !validReason(reason) {
				return &identity.ValidationError{Fields: []string{"reason"}}
			}
			op.reason = reason
		}
		r, err := tx.ConsoleTarget(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		if r.Status == "CLOSED" || r.DeletionScheduledAt.Valid {
			return ErrMissing
		}
		switch action {
		case Suspend:
			if id == a.user || r.IsOwner {
				return identity.ErrConsoleDenied
			}
			if r.Status != "ACTIVE" {
				return ErrMissing
			}
			if err := s.checkMembership(ctx, tx, id, action); err != nil {
				return err
			}
			// An unmatched update commits a rejection event. Do not revoke
			// anything until the guarded status transition has succeeded.
			if err := tx.SetStatus(ctx, id, "ACTIVE", "SUSPENDED"); err != nil {
				return err
			}
			if err := tx.RevokeAllSessionsForUser(ctx, id); err != nil {
				return err
			}
			return tx.DeleteLoginChallenge(ctx, id)
		case Reactivate:
			if r.Status != "SUSPENDED" {
				return ErrMissing
			}
			if err := s.checkMembership(ctx, tx, id, action); err != nil {
				return err
			}
			return tx.SetStatus(ctx, id, "SUSPENDED", "ACTIVE")
		case RevokeSessions:
			return tx.ConsoleRevokeUserSessions(ctx, id)
		case Resend:
			if r.Status != "ACTIVE" || r.Verified {
				return ErrMissing
			}
			wait, err := identity.EnqueueConsoleVerification(ctx, tx.Raw, id)
			if err != nil {
				return err
			}
			if wait > 0 {
				return &Limit{wait}
			}
			return nil
		default:
			return identity.ErrConsoleDenied
		}
	})
}

// Changes to account status also change the active headcount (ADR-048).
// Membership can change while waiting for the household lock. Reinstating an
// existing member must never cost them access to their personal space due to a plan.
func (s *Service) checkMembership(ctx context.Context, tx repository.Tx, id pgtype.UUID, action Action) error {
	home, err := tx.ConsoleActiveHome(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.LockHousehold(ctx, home.SpaceID); err != nil {
		return err
	}
	current, err := tx.ConsoleActiveHome(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.SpaceID != home.SpaceID || current.Archived {
		return ErrHouseholdConflict
	}
	counts, err := tx.CountActiveHouseholdMembers(ctx, home.SpaceID)
	if err != nil {
		return err
	}
	if action == Suspend && current.Role == "ADMIN" && counts.Admins == 1 && counts.Total > 1 {
		return ErrHouseholdConflict
	}
	if action == Reactivate && (counts.Total >= spaces.MaxActiveHouseholdMembers || (current.Role != "ADMIN" && counts.Admins == 0)) {
		return ErrHouseholdConflict
	}
	return nil
}
