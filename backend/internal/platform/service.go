// Package platform authorizes the console independently of personal spaces.
package platform

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type Permission string

const (
	Payments      Permission = "payments.read"
	Refunds       Permission = "payments.refund"
	ManageBeta    Permission = "beta.manage"
	ManagePlans   Permission = "plans.manage"
	Panel         Permission = "operations.read"
	Tickets       Permission = "tickets.read"
	ManageTickets Permission = "tickets.manage"
	Self          Permission = "self"
	Roles         Permission = "roles.manage"
	Audit         Permission = "audit.read"
	Directory     Permission = "directory.read"
	Support       Permission = "users.support"
	Moderate      Permission = "users.moderate"
)

var grants = map[string][]Permission{
	"Owner":   {Self, Roles, Audit, Directory, Support, Moderate, ManageBeta, ManagePlans, Panel, Tickets, ManageTickets, Payments, Refunds},
	"Admin":   {Self, Audit, Directory, Support, Moderate, ManageBeta, ManagePlans, Panel, Tickets, ManageTickets, Payments, Refunds},
	"Support": {Self, Directory, Support, Panel, Tickets, ManageTickets, Payments},
	"Billing": {Self, Directory, Panel, Tickets, Payments, Refunds},
	"Viewer":  {Self, Panel},
}

type Service struct {
	policy spaces.PlanPolicy
	store  repository.Store
	panel  operationsCache
}

func NewWithPlans(db repository.DB, policy spaces.PlanPolicy) *Service {
	return &Service{store: repository.New(db), policy: policy}
}

func New(db repository.DB) *Service { return &Service{store: repository.New(db)} }

var ErrMissing = repository.ErrMissing

func (s *Service) Bootstrap(ctx context.Context, address string) error {
	email, ok := identity.NormalizeEmail(address)
	if !ok {
		return ErrMissing
	}
	created, err := s.store.BootstrapConsole(ctx, email)
	if err != nil {
		return err
	}
	if !created {
		return ErrMissing
	}
	return nil
}

type Actor struct {
	role    string
	user    pgtype.UUID
	session int64
	digest  [32]byte
}

func (a Actor) allows(p Permission) bool { return slices.Contains(grants[a.role], p) }

type Profile struct {
	UserID      string       `json:"userId"`
	Role        string       `json:"role"`
	Permissions []Permission `json:"permissions"`
}

func (a Actor) Profile() Profile {
	return Profile{a.user.String(), a.role, slices.Clone(grants[a.role])}
}

func (s *Service) Authorize(ctx context.Context, token string, permission Permission) (Actor, error) {
	digest, ok := identity.SessionDigest(token)
	if !ok {
		return Actor{}, identity.ErrUnauthenticated
	}
	row, err := s.store.Session(ctx, digest[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, identity.ErrUnauthenticated
	}
	if err != nil {
		return Actor{}, err
	}
	actor := Actor{row.Role, row.UserID, row.ID, digest}
	if !actor.allows(permission) {
		return Actor{}, identity.ErrConsoleDenied
	}
	return actor, nil
}

func (s *Service) Logout(ctx context.Context, a Actor) error {
	if !a.allows(Self) {
		return identity.ErrConsoleDenied
	}
	return s.store.Logout(ctx, a.user, a.session)
}

type Assignment struct {
	UserID string `json:"userId"`
	Role   string `json:"role"`
	Email  string `json:"email"`
}

func (s *Service) Assignments(ctx context.Context, a Actor) ([]Assignment, error) {
	if !a.allows(Roles) {
		return nil, identity.ErrConsoleDenied
	}
	rows, err := s.store.ListConsoleRoles(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Assignment, 0, len(rows))
	for _, r := range rows {
		result = append(result, Assignment{r.UserID.String(), r.Role, r.Email})
	}
	return result, nil
}

func (s *Service) Assign(ctx context.Context, a Actor, address, role string) error {
	email, ok := identity.NormalizeEmail(address)
	if !ok || grants[role] == nil {
		return &identity.ValidationError{Fields: []string{"email", "role"}}
	}
	return s.change(ctx, a, email, role, pgtype.UUID{})
}

func (s *Service) Revoke(ctx context.Context, a Actor, target string) error {
	var id pgtype.UUID
	if err := id.Scan(target); err != nil || id.String() != target {
		return ErrMissing
	}
	return s.change(ctx, a, "", "", id)
}

func (s *Service) change(ctx context.Context, a Actor, email, role string, remove pgtype.UUID) error {
	if !a.allows(Roles) {
		return identity.ErrConsoleDenied
	}
	result, err := s.store.Change(ctx, a.digest[:], email, role, remove)
	if err != nil {
		return err
	}
	switch result {
	case "ok":
		return nil
	case "missing":
		return ErrMissing
	default:
		return identity.ErrConsoleDenied
	}
}

type Event struct {
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	Target  string    `json:"target,omitempty"`
	Action  string    `json:"action"`
	Role    string    `json:"role,omitempty"`
	Success bool      `json:"success"`
	Reason  string    `json:"reason,omitempty"`
}

func (s *Service) Events(ctx context.Context, a Actor) ([]Event, error) {
	if !a.allows(Audit) {
		return nil, identity.ErrConsoleDenied
	}
	rows, err := s.store.ListConsoleEvents(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Event, 0, len(rows))
	for _, r := range rows {
		actor := r.ActorID.String()
		if r.Action == "BOOTSTRAP" || r.Action == "OWNER_GRANTED" || r.Action == "OWNER_REMOVED" {
			actor = "CLI"
		} else if !r.ActorID.Valid {
			actor = "UNKNOWN"
		}
		result = append(result, Event{r.OccurredAt.Time.UTC(), actor, r.TargetID.String(), r.Action, r.Role, r.Success, r.Reason})
	}
	return result, nil
}
