package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type CardInstallmentAccount = dbgen.GetCardInstallmentAccountRow
type InstallmentPurchaseRow = dbgen.ListCardInstallmentPurchasesRow

func GetCardInstallmentAccount(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (CardInstallmentAccount, error) {
	return dbgen.New(db).GetCardInstallmentAccount(ctx, dbgen.GetCardInstallmentAccountParams{
		SpaceID: space.SpaceID(), AccountID: id,
	})
}

func CreateCardInstallmentPlan(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, transactionPublicID pgtype.UUID, count int16, installment int64, firstDate pgtype.Date, annualRateE4 *int32) error {
	params := dbgen.CreateCardInstallmentPlanParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(),
		TransactionPublicID: transactionPublicID, InstallmentCount: count,
		InstallmentMinor: installment, FirstInstallmentDate: firstDate,
	}
	if annualRateE4 != nil {
		params.AnnualRateE4 = pgtype.Int4{Int32: *annualRateE4, Valid: true}
	}
	return dbgen.New(tx).CreateCardInstallmentPlan(ctx, params)
}

func ListCardInstallmentPurchases(ctx context.Context, db DB, space spaces.AuthorizedSpace, cardID pgtype.UUID, cursor pgtype.UUID, limit int32) ([]InstallmentPurchaseRow, error) {
	return dbgen.New(db).ListCardInstallmentPurchases(ctx, dbgen.ListCardInstallmentPurchasesParams{
		SpaceID: space.SpaceID(), AccountID: cardID, CursorPublicID: cursor, PageSize: limit,
	})
}

func TimeZone(ctx context.Context, db DB, actor pgtype.UUID) (string, error) {
	return dbgen.New(db).GetUserTimeZone(ctx, actor)
}
