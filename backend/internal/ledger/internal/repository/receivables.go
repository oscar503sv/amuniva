package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type ReceivableRow = dbgen.GetReceivableDetailsRow
type ReceivableDetails = dbgen.AmunivaReceivableDetail
type ReceivableTotalsRow = dbgen.GetReceivableCollectionTotalsRow

func GetReceivable(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (ReceivableRow, error) {
	return dbgen.New(db).GetReceivableDetails(ctx, dbgen.GetReceivableDetailsParams{
		SpaceID: space.SpaceID(), AccountID: id,
	})
}

func LockReceivable(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (ReceivableDetails, error) {
	return dbgen.New(tx).LockReceivableDetails(ctx, dbgen.LockReceivableDetailsParams{
		SpaceID: space.SpaceID(), AccountID: id,
	})
}

type ReceivableUpdate struct {
	Debtor        string
	OriginalMinor int64
	ExpectedDate  pgtype.Date
	Note          pgtype.Text
}

func UpdateReceivable(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, input ReceivableUpdate) error {
	return dbgen.New(tx).UpdateReceivableDetails(ctx, dbgen.UpdateReceivableDetailsParams{
		FinancialAccountID: id, SpaceID: space.SpaceID(), Debtor: input.Debtor,
		OriginalMinor: input.OriginalMinor, ExpectedDate: input.ExpectedDate, Note: input.Note,
	})
}

func GetReceivableTotals(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (ReceivableTotalsRow, error) {
	return dbgen.New(db).GetReceivableCollectionTotals(ctx, dbgen.GetReceivableCollectionTotalsParams{
		SpaceID: space.SpaceID(), ReceivableAccountID: id,
	})
}

func GetReceivableForgiven(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (int64, error) {
	return dbgen.New(db).GetReceivableForgivenTotal(ctx, dbgen.GetReceivableForgivenTotalParams{
		SpaceID: space.SpaceID(), ReceivableAccountID: id,
	})
}

func RecordTransfer(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, source, destination pgtype.UUID, amount int64, date pgtype.Date) (pgtype.UUID, error) {
	row, err := dbgen.New(tx).RecordFinancialTransaction(ctx, dbgen.RecordFinancialTransactionParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), Kind: "TRANSFER",
		PrimaryAccountID: source, OtherAccountID: destination, AmountMinor: amount, EffectiveDate: date,
	})
	return row.TransactionPublicID, err
}
