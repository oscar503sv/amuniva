package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type LoanRow = dbgen.GetLoanDetailsRow
type LoanDetails = dbgen.AmunivaLoanDetail
type LoanTotalsRow = dbgen.GetLoanPaymentTotalsRow
type RecordLoanMovementParams = dbgen.RecordLoanMovementParams
type RecordLoanMovementRow = dbgen.RecordLoanMovementRow

func GetLoan(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (LoanRow, error) {
	return dbgen.New(db).GetLoanDetails(ctx, dbgen.GetLoanDetailsParams{SpaceID: space.SpaceID(), AccountID: id})
}

func LockLoan(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (LoanDetails, error) {
	return dbgen.New(tx).LockLoanDetails(ctx, dbgen.LockLoanDetailsParams{SpaceID: space.SpaceID(), AccountID: id})
}

type LoanUpdate struct {
	Creditor         string
	OriginalMinor    int64
	AnnualRateE4     pgtype.Int4
	TermMonths       pgtype.Int2
	InstallmentMinor pgtype.Int8
	PaymentDay       pgtype.Int2
	StartDate        pgtype.Date
}

func UpdateLoan(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, input LoanUpdate) error {
	return dbgen.New(tx).UpdateLoanDetails(ctx, dbgen.UpdateLoanDetailsParams{
		FinancialAccountID: id, SpaceID: space.SpaceID(), Creditor: input.Creditor,
		OriginalMinor: input.OriginalMinor, AnnualRateE4: input.AnnualRateE4, TermMonths: input.TermMonths,
		InstallmentMinor: input.InstallmentMinor, PaymentDay: input.PaymentDay, StartDate: input.StartDate,
	})
}

func GetLoanTotals(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (LoanTotalsRow, error) {
	return dbgen.New(db).GetLoanPaymentTotals(ctx, dbgen.GetLoanPaymentTotalsParams{
		SpaceID: space.SpaceID(), LoanAccountID: id,
	})
}

func RecordLoanMovement(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, input RecordLoanMovementParams) (RecordLoanMovementRow, error) {
	input.SpaceID, input.ActorUserID = space.SpaceID(), space.ActorUserID()
	return dbgen.New(tx).RecordLoanMovement(ctx, input)
}

func FindSpaceFinancialAccount(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (dbgen.FindSpaceFinancialAccountRow, error) {
	return dbgen.New(tx).FindSpaceFinancialAccount(ctx, dbgen.FindSpaceFinancialAccountParams{
		SpaceID: space.SpaceID(), AccountID: id,
	})
}

func TimeZone(ctx context.Context, db DB, actor pgtype.UUID) (string, error) {
	return dbgen.New(db).GetUserTimeZone(ctx, actor)
}
