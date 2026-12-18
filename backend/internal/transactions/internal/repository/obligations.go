package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func LockMovementForObligation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (int64, string, error) {
	row, err := dbgen.New(tx).LockMovementForObligation(ctx, dbgen.LockMovementForObligationParams{SpaceID: space.SpaceID(), PublicID: id})
	return row.ID, row.Kind, err
}

func IsMovementReversed(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id int64) (bool, error) {
	return dbgen.New(tx).IsMovementReversed(ctx, dbgen.IsMovementReversedParams{
		SpaceID: space.SpaceID(), ReversalOfTransactionID: pgtype.Int8{Int64: id, Valid: true},
	})
}

func ReopenOccurrenceForReversal(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id int64) (pgtype.UUID, error) {
	return dbgen.New(tx).ReopenOccurrenceForReversal(ctx, dbgen.ReopenOccurrenceForReversalParams{
		SpaceID: space.SpaceID(), FinancialTransactionID: pgtype.Int8{Int64: id, Valid: true},
	})
}
