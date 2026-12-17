package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type TransferAccount = dbgen.LockTransferAccountsRow

func LockTransferAccounts(ctx context.Context, db DB, space spaces.AuthorizedSpace, source, destination pgtype.UUID) ([]TransferAccount, error) {
	return dbgen.New(db).LockTransferAccounts(ctx, dbgen.LockTransferAccountsParams{
		SpaceID: space.SpaceID(), SourceID: source, DestinationID: destination,
	})
}
