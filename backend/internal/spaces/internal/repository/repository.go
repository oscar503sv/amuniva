package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type DB interface {
	dbgen.DBTX
}

type Membership struct {
	ID                       pgtype.UUID
	Kind, CurrencyCode, Name string
	Role                     string
}

func GetActive(ctx context.Context, db DB, spaceID, userID pgtype.UUID) (Membership, error) {
	row, err := dbgen.New(db).GetActiveMembershipForSpace(ctx, dbgen.GetActiveMembershipForSpaceParams{
		ID: spaceID, UserID: userID,
	})
	return Membership(row), err
}

func ListActive(ctx context.Context, db DB, userID pgtype.UUID) ([]Membership, error) {
	rows, err := dbgen.New(db).ListSpacesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	memberships := make([]Membership, len(rows))
	for i, row := range rows {
		memberships[i] = Membership(row)
	}
	return memberships, nil
}

func LockActivePersonalOwner(ctx context.Context, db DB, spaceID, actorID pgtype.UUID) (string, error) {
	return dbgen.New(db).LockActivePersonalOwner(ctx, dbgen.LockActivePersonalOwnerParams{
		ID: spaceID, PersonalOwnerUserID: actorID,
	})
}

type PlanUsage = dbgen.PlanUsageParams
