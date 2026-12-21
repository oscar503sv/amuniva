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

// RecoverConsole is available only to the operations binary via app_migrator.
func RecoverConsole(ctx context.Context, pool *pgxpool.Pool, owner, successor pgtype.UUID) (bool, error) {
	return dbgen.New(pool).RecoverConsole(ctx, dbgen.RecoverConsoleParams{OwnerID: owner, SuccessorID: successor})
}
