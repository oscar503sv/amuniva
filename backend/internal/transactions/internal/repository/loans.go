package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type LoanAccountRow = dbgen.FindLoanAccountRow
type SpaceAccountRow = dbgen.FindSpaceFinancialAccountRow
type SpaceCategoryRow = dbgen.FindSpaceCategoryForLoanPaymentRow
type RecordLoanMovementParams = dbgen.RecordLoanMovementParams
type RecordLoanMovementRow = dbgen.RecordLoanMovementRow

func FindLoanAccount(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (LoanAccountRow, error) {
	return dbgen.New(db).FindLoanAccount(ctx, dbgen.FindLoanAccountParams{SpaceID: space.SpaceID(), AccountID: id})
}

func FindSpaceFinancialAccount(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (SpaceAccountRow, error) {
	return dbgen.New(db).FindSpaceFinancialAccount(ctx, dbgen.FindSpaceFinancialAccountParams{SpaceID: space.SpaceID(), AccountID: id})
}

func FindSpaceCategoryForLoanPayment(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (SpaceCategoryRow, error) {
	return dbgen.New(db).FindSpaceCategoryForLoanPayment(ctx, dbgen.FindSpaceCategoryForLoanPaymentParams{SpaceID: space.SpaceID(), PublicID: id})
}

func RecordLoanMovement(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, input RecordLoanMovementParams) (RecordLoanMovementRow, error) {
	input.SpaceID, input.ActorUserID = space.SpaceID(), space.ActorUserID()
	return dbgen.New(tx).RecordLoanMovement(ctx, input)
}
