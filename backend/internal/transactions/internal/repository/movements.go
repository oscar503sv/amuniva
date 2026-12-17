package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type MovementRow = dbgen.GetFinancialTransactionByPublicIDRow

func GetMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (MovementRow, error) {
	return dbgen.New(db).GetFinancialTransactionByPublicID(ctx, dbgen.GetFinancialTransactionByPublicIDParams{SpaceID: space.SpaceID(), PublicID: id})
}

func ListMovements(ctx context.Context, db DB, space spaces.AuthorizedSpace, cursor pgtype.UUID, limit int32) ([]dbgen.ListFinancialTransactionsBySpaceRow, error) {
	return dbgen.New(db).ListFinancialTransactionsBySpace(ctx, dbgen.ListFinancialTransactionsBySpaceParams{
		SpaceID: space.SpaceID(), CursorPublicID: cursor, PageSize: limit,
	})
}

func CurrencyExponent(ctx context.Context, db DB, currency string) (int, error) {
	units, err := dbgen.New(db).GetCurrencyExponent(ctx, currency)
	return int(units), err
}

type NewMovement struct {
	Kind              string
	Account, Category pgtype.UUID
	Amount            int64
	Description       pgtype.Text
	Date              pgtype.Date
}

func RecordMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, input NewMovement) (pgtype.UUID, error) {
	row, err := dbgen.New(db).RecordFinancialTransaction(ctx, dbgen.RecordFinancialTransactionParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), Kind: input.Kind,
		PrimaryAccountID: input.Account, CategoryPublicID: input.Category, AmountMinor: input.Amount,
		Description: input.Description, EffectiveDate: input.Date,
	})
	return row.TransactionPublicID, err
}

func IsAssetAccount(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (bool, error) {
	return dbgen.New(db).IsTransactionAssetAccount(ctx, dbgen.IsTransactionAssetAccountParams{AccountID: id, SpaceID: space.SpaceID()})
}

func IsAccountAllowed(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID, kind string) (bool, error) {
	return dbgen.New(db).IsTransactionAccountAllowed(ctx, dbgen.IsTransactionAccountAllowedParams{
		AccountID: id, SpaceID: space.SpaceID(), Kind: kind,
	})
}

func ReverseMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID, date pgtype.Date) (pgtype.UUID, error) {
	row, err := dbgen.New(db).ReverseFinancialTransaction(ctx, dbgen.ReverseFinancialTransactionParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), TransactionPublicID: id, EffectiveDate: date,
	})
	return row.TransactionPublicID, err
}
