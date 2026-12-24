package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type UserSession struct {
	ID              int64
	UserID          pgtype.UUID
	ExpiresAt       time.Time
	RefreshDue      bool
	LegalAccepted   bool
	PreferredLocale string
}

func FindUserSession(ctx context.Context, db DB, hash []byte, version string) (UserSession, error) {
	row, err := dbgen.New(db).GetActiveSessionByTokenHash(ctx, dbgen.GetActiveSessionByTokenHashParams{TokenHash: hash, Kind: "USER", TextVersion: version})
	return UserSession{
		ID: row.ID, UserID: row.UserID, ExpiresAt: row.AbsoluteExpiresAt.Time,
		RefreshDue: row.RefreshDue, LegalAccepted: row.LegalAccepted, PreferredLocale: row.PreferredLocale,
	}, err
}

func (tx Tx) RecordAcceptance(ctx context.Context, user pgtype.UUID, version, source string) error {
	return tx.queries.RecordLegalAcceptance(ctx, dbgen.RecordLegalAcceptanceParams{UserID: user, TextVersion: version, Source: source})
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
	if err := tx.queries.CancelPendingFactor(ctx, userID); err != nil {
		return err
	}
	if err := tx.queries.ClearConsoleChallenge(ctx, userID); err != nil {
		return err
	}
	if err := tx.queries.DeleteLoginChallenge(ctx, userID); err != nil {
		return err
	}
	return tx.queries.RevokeAllSessionsForUser(ctx, userID)
}

var ErrSessionNotFound = errors.New("session not found")

type ActiveSession struct {
	ID         string    `json:"id"`
	Browser    string    `json:"browser"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	Current    bool      `json:"current"`
}

func ActiveSessions(ctx context.Context, db DB, user pgtype.UUID, current int64) ([]ActiveSession, error) {
	rows, err := dbgen.New(db).ListActiveUserSessions(ctx, dbgen.ListActiveUserSessionsParams{UserID: user, CurrentID: current})
	if err != nil {
		return nil, err
	}
	sessions := make([]ActiveSession, 0, len(rows))
	for _, row := range rows {
		sessions = append(sessions, ActiveSession{row.PublicID.String(), row.Browser, row.CreatedAt.Time.UTC(), row.LastSeenAt.Time.UTC(), row.IsCurrent})
	}
	return sessions, nil
}

func (tx Tx) RevokeByPublicID(ctx context.Context, user, id pgtype.UUID) error {
	n, err := tx.queries.RevokeSessionByPublicID(ctx, dbgen.RevokeSessionByPublicIDParams{UserID: user, PublicID: id})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrSessionNotFound
	}
	return tx.Event(ctx, user, "SESSION_REVOKED")
}

func (tx Tx) RevokeOthers(ctx context.Context, user pgtype.UUID, current int64, includeConsole bool) error {
	n, err := tx.queries.RevokeOtherSessions(ctx, dbgen.RevokeOtherSessionsParams{UserID: user, CurrentID: current, IncludeConsole: includeConsole})
	if err != nil || n == 0 {
		return err
	}
	return tx.Event(ctx, user, "SESSION_REVOKED")
}
