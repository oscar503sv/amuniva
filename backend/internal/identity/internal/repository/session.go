package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type UserSession struct {
	ID         int64
	UserID     pgtype.UUID
	ExpiresAt  time.Time
	RefreshDue bool
}

func FindUserSession(ctx context.Context, db DB, hash []byte) (UserSession, error) {
	row, err := dbgen.New(db).GetActiveSessionByTokenHash(ctx, dbgen.GetActiveSessionByTokenHashParams{TokenHash: hash, Kind: "USER"})
	return UserSession{ID: row.ID, UserID: row.UserID, ExpiresAt: row.AbsoluteExpiresAt.Time, RefreshDue: row.RefreshDue}, err
}

func RefreshUserSession(ctx context.Context, db DB, id int64) (int64, error) {
	return dbgen.New(db).RefreshUserSession(ctx, id)
}

func (tx Tx) RevokePreviousUserSession(ctx context.Context, account Account, hash []byte) error {
	return tx.queries.RevokePreviousUserSession(ctx, dbgen.RevokePreviousUserSessionParams{TokenHash: hash, UserID: account.ID})
}

func (tx Tx) RevokeUserSession(ctx context.Context, id int64, userID pgtype.UUID) (int64, error) {
	return tx.queries.RevokeSession(ctx, dbgen.RevokeSessionParams{ID: id, UserID: userID, Kind: "USER"})
}

// LockActiveSessionUser serializes bulk revocation with login and status changes.
// Recheck the current session under lock before granting bulk revocation.
func (tx Tx) LockActiveSessionUser(ctx context.Context, id int64, userID pgtype.UUID) error {
	if _, err := tx.queries.LockActiveSessionUser(ctx, userID); err != nil {
		return err
	}
	_, err := tx.queries.LockCurrentUserSession(ctx, dbgen.LockCurrentUserSessionParams{ID: id, UserID: userID})
	return err
}

// RevokeAllSessionsForUser runs inside the caller's transaction. A status
// change must lock/update the user before calling this method.
func (tx Tx) RevokeAllSessionsForUser(ctx context.Context, userID pgtype.UUID) error {
	return tx.queries.RevokeAllSessionsForUser(ctx, userID)
}
