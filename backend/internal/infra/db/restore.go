package db

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

// RestoreAccount is only available to the migration job's operator command.
func RestoreAccount(ctx context.Context, pool *pgxpool.Pool, user pgtype.UUID, operator, reason string) (bool, error) {
	return dbgen.New(pool).RestoreAccount(ctx, dbgen.RestoreAccountParams{UserID: user, OperatorID: operator, Reason: reason})
}
