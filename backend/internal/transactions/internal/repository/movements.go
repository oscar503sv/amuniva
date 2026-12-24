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

type MovementFilter struct {
	AccountID  pgtype.UUID
	CategoryID pgtype.UUID
	Types      []string
	From       pgtype.Date
	To         pgtype.Date
}

func ListMovements(ctx context.Context, db DB, space spaces.AuthorizedSpace, filter MovementFilter, cursor pgtype.UUID, beforeShared pgtype.Date, limit int32) ([]dbgen.ListFinancialTransactionsBySpaceRow, error) {
	params := dbgen.ListFinancialTransactionsBySpaceParams{
		SpaceID: space.SpaceID(), CursorPublicID: cursor, SharedCursorDate: beforeShared, PageSize: limit,
		AccountID: filter.AccountID, CategoryID: filter.CategoryID,
		Types: filter.Types, FromDate: filter.From, ToDate: filter.To,
	}
	if len(params.Types) == 0 {
		params.Types = nil
	}
	return dbgen.New(db).ListFinancialTransactionsBySpace(ctx, params)
}

type SharedMovementRow = dbgen.ReadSharedExpenseMovementsRow

func GetSharedMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (SharedMovementRow, error) {
	rows, err := dbgen.New(db).ReadSharedExpenseMovements(ctx, dbgen.ReadSharedExpenseMovementsParams{
		SpaceID: space.SpaceID(), ActorID: space.ActorUserID(), MovementID: id, PageSize: 1,
	})
	if err != nil {
		return SharedMovementRow{}, err
	}
	if len(rows) == 0 {
		return SharedMovementRow{}, spaces.ErrSpaceNotFound
	}
	return rows[0], nil
}

func ListSharedMovements(ctx context.Context, db DB, space spaces.AuthorizedSpace, filter MovementFilter,
	before pgtype.Date, beforeID pgtype.UUID, limit int32,
) ([]SharedMovementRow, error) {
	if len(filter.Types) == 0 {
		filter.Types = nil
	}
	return dbgen.New(db).ReadSharedExpenseMovements(ctx, dbgen.ReadSharedExpenseMovementsParams{
		SpaceID: space.SpaceID(), ActorID: space.ActorUserID(),
		AccountID: filter.AccountID, CategoryID: filter.CategoryID, Types: filter.Types,
		FromDate: filter.From, ToDate: filter.To, BeforeDate: before, BeforeID: beforeID, PageSize: limit,
	})
}

func CurrencyExponent(ctx context.Context, db DB, currency string) (int, error) {
	units, err := dbgen.New(db).GetCurrencyExponent(ctx, currency)
	return int(units), err
}

// Omit an absent counter account to preserve the canonical JSON of existing requests.
type NewMovement struct {
	Kind              string
	Account, Category pgtype.UUID
	CounterAccount    pgtype.UUID `json:",omitzero"`
	EventBudget       pgtype.UUID `json:",omitzero"`
	Amount            int64
	Description       pgtype.Text
	Date              pgtype.Date
}

func RecordMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, input NewMovement) (pgtype.UUID, error) {
	row, err := dbgen.New(db).RecordFinancialTransaction(ctx, dbgen.RecordFinancialTransactionParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), Kind: input.Kind,
		PrimaryAccountID: input.Account, OtherAccountID: input.CounterAccount, CategoryPublicID: input.Category, AmountMinor: input.Amount,
		Description: input.Description, EffectiveDate: input.Date,
	})
	return row.TransactionPublicID, err
}

func IsAccountAllowed(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID, kind string) (bool, error) {
	return dbgen.New(db).IsMovementAccountAllowed(ctx, dbgen.IsMovementAccountAllowedParams{
		AccountID: id, SpaceID: space.SpaceID(), Kind: kind,
	})
}

func ReverseMovement(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID, date pgtype.Date) (pgtype.UUID, error) {
	row, err := dbgen.New(db).ReverseFinancialTransaction(ctx, dbgen.ReverseFinancialTransactionParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), TransactionPublicID: id, EffectiveDate: date,
	})
	return row.TransactionPublicID, err
}

func AdjustmentAccountExists(ctx context.Context, db DB, space spaces.AuthorizedSpace, account pgtype.UUID) (bool, error) {
	return dbgen.New(db).AdjustmentAccountExists(ctx, dbgen.AdjustmentAccountExistsParams{
		SpaceID: space.SpaceID(), AccountID: account,
	})
}

func AdjustBalance(ctx context.Context, db DB, space spaces.AuthorizedSpace, account pgtype.UUID, balance int64, date pgtype.Date, note pgtype.Text) (pgtype.UUID, error) {
	return dbgen.New(db).AdjustFinancialAccountBalance(ctx, dbgen.AdjustFinancialAccountBalanceParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), AccountID: account,
		ActualBalance: balance, EffectiveDate: date, Note: note,
	})
}

func IsPersonalSharedExpenseEntry(ctx context.Context, db DB, space spaces.AuthorizedSpace, movementID pgtype.UUID) (bool, error) {
	return dbgen.New(db).IsPersonalSharedExpenseEntry(ctx, dbgen.IsPersonalSharedExpenseEntryParams{
		SpaceID: space.SpaceID(), ActorID: space.ActorUserID(), MovementID: movementID,
	})
}
