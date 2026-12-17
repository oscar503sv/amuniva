package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type PairedAccount = dbgen.LockAccountPairRow

func LockAccountPair(ctx context.Context, db DB, space spaces.AuthorizedSpace, source, destination pgtype.UUID) ([]PairedAccount, error) {
	return dbgen.New(db).LockAccountPair(ctx, dbgen.LockAccountPairParams{
		SpaceID: space.SpaceID(), SourceID: source, DestinationID: destination,
	})
}
