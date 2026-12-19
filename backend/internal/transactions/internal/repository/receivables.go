package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type RecordReceivableCollectionParams = dbgen.RecordReceivableCollectionParams
type RecordReceivableCollectionRow = dbgen.RecordReceivableCollectionRow

func FindSpaceCategory(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (SpaceCategoryRow, error) {
	return dbgen.New(db).FindSpaceCategoryForLoanPayment(ctx, dbgen.FindSpaceCategoryForLoanPaymentParams{
		SpaceID: space.SpaceID(), PublicID: id,
	})
}

func RecordReceivableCollection(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, input RecordReceivableCollectionParams) (RecordReceivableCollectionRow, error) {
	input.SpaceID, input.ActorUserID = space.SpaceID(), space.ActorUserID()
	return dbgen.New(tx).RecordReceivableCollection(ctx, input)
}
