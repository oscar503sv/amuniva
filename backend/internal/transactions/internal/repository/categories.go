package repository

import (
	"context"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type DB interface {
	dbgen.DBTX
}

func ListCategories(ctx context.Context, db DB, space spaces.AuthorizedSpace, kind string) ([]dbgen.ListTransactionCategoriesBySpaceRow, error) {
	return dbgen.New(db).ListTransactionCategoriesBySpace(ctx, dbgen.ListTransactionCategoriesBySpaceParams{
		SpaceID: space.SpaceID(), Kind: kind,
	})
}
