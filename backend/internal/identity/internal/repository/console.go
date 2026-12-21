package repository

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func (tx Tx) ConsoleEvent(ctx context.Context, user pgtype.UUID, action string, success bool) error {
	return tx.queries.ConsoleEvent(ctx, dbgen.ConsoleEventParams{ActorID: user, Action: action, Success: success})
}

func (tx Tx) ConsoleMember(ctx context.Context, user pgtype.UUID) (bool, error) {
	return tx.queries.ConsoleMember(ctx, user)
}

func (tx Tx) ConsoleFactor(ctx context.Context, user pgtype.UUID) (dbgen.ConsoleFactorRow, error) {
	f, err := tx.queries.ConsoleFactor(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, nil
	}
	return f, err
}

func (tx Tx) StartConsole(ctx context.Context, user pgtype.UUID, hash, pending []byte) error {
	if err := tx.queries.ClearConsoleChallenge(ctx, user); err != nil {
		return err
	}
	return tx.queries.StartConsoleChallenge(ctx, dbgen.StartConsoleChallengeParams{UserID: user, TokenHash: hash, PendingSecret: pending})
}

func (tx Tx) LockConsole(ctx context.Context, hash []byte) (Account, error) {
	id, err := tx.queries.LockConsoleLogin(ctx, hash)
	return Account{ID: id, Active: id.Valid}, err
}

func (tx Tx) AttemptConsole(ctx context.Context, user pgtype.UUID, hash []byte) ([]byte, error) {
	return tx.queries.AttemptConsoleChallenge(ctx, dbgen.AttemptConsoleChallengeParams{UserID: user, TokenHash: hash})
}

func (tx Tx) ConsumeConsoleCode(ctx context.Context, user pgtype.UUID, hash []byte) (bool, error) {
	n, err := tx.queries.ConsumeConsoleCode(ctx, dbgen.ConsumeConsoleCodeParams{UserID: user, CodeHash: hash})
	return n == 1, err
}

func (tx Tx) AcceptConsoleStep(ctx context.Context, user pgtype.UUID, id, step int64) (bool, error) {
	n, err := tx.queries.AcceptConsoleStep(ctx, dbgen.AcceptConsoleStepParams{UserID: user, ID: id, LastUsedStep: pgtype.Int8{Int64: step, Valid: true}})
	return n == 1, err
}

func (tx Tx) EnrollConsole(ctx context.Context, user pgtype.UUID, key string, encrypted []byte, step int64, hashes [][]byte) error {
	q := tx.queries
	if err := q.DeleteConsoleFactor(ctx, user); err != nil {
		return err
	}
	if err := q.ConfirmConsoleFactor(ctx, dbgen.ConfirmConsoleFactorParams{UserID: user, KeyID: key, SecretCiphertext: encrypted, LastUsedStep: pgtype.Int8{Int64: step, Valid: true}}); err != nil {
		return err
	}
	if err := q.DeleteConsoleCodes(ctx, user); err != nil {
		return err
	}
	for _, hash := range hashes {
		if err := q.InsertConsoleCode(ctx, dbgen.InsertConsoleCodeParams{UserID: user, CodeHash: hash}); err != nil {
			return err
		}
	}
	return tx.ConsoleEvent(ctx, user, "ENROLL", true)
}

func (tx Tx) IssueConsole(ctx context.Context, user pgtype.UUID, hash []byte, browser string, idle, absolute time.Time) error {
	if err := tx.queries.ClearConsoleChallenge(ctx, user); err != nil {
		return err
	}
	if err := tx.queries.RevokeConsoleSessions(ctx, user); err != nil {
		return err
	}
	_, err := tx.queries.CreateSession(ctx, dbgen.CreateSessionParams{UserID: user, Kind: "CONSOLE", TokenHash: hash, Browser: browser, MfaVerified: true,
		IdleExpiresAt: pgtype.Timestamptz{Time: idle, Valid: true}, AbsoluteExpiresAt: pgtype.Timestamptz{Time: absolute, Valid: true}})
	if err != nil {
		return err
	}
	return tx.ConsoleEvent(ctx, user, "LOGIN", true)
}
