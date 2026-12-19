package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type CardInstallmentPlanRow = dbgen.ListCardInstallmentPlansRow

func ListCardInstallmentPlans(ctx context.Context, db DB, space spaces.AuthorizedSpace, cardID pgtype.UUID) ([]CardInstallmentPlanRow, error) {
	return dbgen.New(db).ListCardInstallmentPlans(ctx, dbgen.ListCardInstallmentPlansParams{
		SpaceID: space.SpaceID(), AccountID: cardID,
	})
}
