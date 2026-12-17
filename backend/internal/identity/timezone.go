package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

// TimeZone reads the authenticated actor's profile time zone using the caller's transaction.
func TimeZone(ctx context.Context, tx pgx.Tx, actor pgtype.UUID) (string, error) {
	return repository.TimeZone(ctx, tx, actor)
}
