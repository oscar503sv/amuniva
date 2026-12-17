package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TimeZone(ctx context.Context, db dbgen.DBTX, actor pgtype.UUID) (string, error) {
	return dbgen.New(db).GetUserTimeZone(ctx, actor)
}
