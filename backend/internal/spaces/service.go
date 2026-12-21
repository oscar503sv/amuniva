package spaces

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/spaces/internal/repository"
)

type Kind string

const (
	KindPersonal  Kind = "PERSONAL"
	KindHousehold Kind = "HOUSEHOLD"
)

type Role string

const (
	RoleOwner  Role = "OWNER"
	RoleAdmin  Role = "ADMIN"
	RoleMember Role = "MEMBER"
)

var (
	ErrSpaceNotFound = errors.New("space not found")
	ErrUnavailable   = errors.New("space authorization unavailable")
)

// Space describes the space as visible to the current member.
type Space struct {
	ID           pgtype.UUID
	Kind         Kind
	Name         string
	CurrencyCode string
	Role         Role
}

// AuthorizedSpace is a point-in-time snapshot of an active membership verified for the actor.
type AuthorizedSpace struct {
	policy      PlanPolicy
	space       Space
	actorUserID pgtype.UUID
}

func (s AuthorizedSpace) SpaceID() pgtype.UUID     { return s.space.ID }
func (s AuthorizedSpace) Kind() Kind               { return s.space.Kind }
func (s AuthorizedSpace) ActorUserID() pgtype.UUID { return s.actorUserID }
func (s AuthorizedSpace) Role() Role               { return s.space.Role }
func (s AuthorizedSpace) Space() Space             { return s.space }

type Service struct {
	policy PlanPolicy
	db     repository.DB
}

func NewWithPlans(db repository.DB, policy PlanPolicy) *Service {
	return &Service{db: db, policy: policy}
}

func New(db repository.DB) *Service {
	return &Service{db: db}
}

func (s *Service) Authorize(ctx context.Context, principal identity.Principal, spaceID pgtype.UUID) (AuthorizedSpace, error) {
	var actor pgtype.UUID
	if err := actor.Scan(principal.UserID()); err != nil || !actor.Valid || actor.Bytes == [16]byte{} {
		return AuthorizedSpace{}, ErrUnavailable
	}
	if !spaceID.Valid {
		return AuthorizedSpace{}, ErrSpaceNotFound
	}
	row, err := repository.GetActive(ctx, s.db, spaceID, actor)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return AuthorizedSpace{}, ErrSpaceNotFound
	case err != nil:
		return AuthorizedSpace{}, ErrUnavailable
	default:
		return AuthorizedSpace{policy: s.policy, space: visibleSpace(row), actorUserID: actor}, nil
	}
}

func (s *Service) ListForUser(ctx context.Context, principal identity.Principal) ([]Space, error) {
	var actor pgtype.UUID
	if err := actor.Scan(principal.UserID()); err != nil || !actor.Valid || actor.Bytes == [16]byte{} {
		return nil, ErrUnavailable
	}
	rows, err := repository.ListActive(ctx, s.db, actor)
	if err != nil {
		return nil, ErrUnavailable
	}
	result := make([]Space, len(rows))
	for i, row := range rows {
		result[i] = visibleSpace(row)
	}
	return result, nil
}

func visibleSpace(row repository.Membership) Space {
	return Space{
		ID: row.ID, Kind: Kind(row.Kind), Name: row.Name,
		CurrencyCode: row.CurrencyCode, Role: Role(row.Role),
	}
}

func (s AuthorizedSpace) IsPersonalOwner() bool {
	return s.Kind() == KindPersonal && s.Role() == RoleOwner && s.SpaceID().Valid && s.ActorUserID().Valid
}

// LockPersonalOwner revalidates the authorization and keeps the membership stable until the transaction ends.
func (s AuthorizedSpace) LockPersonalOwner(ctx context.Context, tx pgx.Tx) (string, error) {
	if s.Kind() != KindPersonal || s.Role() != RoleOwner || !s.SpaceID().Valid || !s.ActorUserID().Valid {
		return "", ErrSpaceNotFound
	}
	currency, err := repository.LockActivePersonalOwner(ctx, tx, s.SpaceID(), s.ActorUserID())
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrSpaceNotFound
	}
	return currency, err
}
