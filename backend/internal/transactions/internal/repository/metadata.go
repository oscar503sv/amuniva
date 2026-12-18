package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func LockMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	_, err := dbgen.New(db).LockFinancialTransaction(ctx, dbgen.LockFinancialTransactionParams{
		SpaceID: space.SpaceID(), PublicID: id,
	})
	return err
}

func LockActiveCategory(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID, kind string) (pgtype.Int8, error) {
	category, err := dbgen.New(db).LockActiveMovementCategory(ctx, dbgen.LockActiveMovementCategoryParams{
		SpaceID: space.SpaceID(), PublicID: id, Kind: kind,
	})
	return pgtype.Int8{Int64: category, Valid: err == nil}, err
}

func UpdateMetadata(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID, setCategory bool, category pgtype.Int8, description pgtype.Text) error {
	return dbgen.New(db).UpdateMovementMetadata(ctx, dbgen.UpdateMovementMetadataParams{
		SpaceID: space.SpaceID(), PublicID: id, SetCategory: setCategory, CategoryID: category, Description: description,
	})
}
