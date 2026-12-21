package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

var ErrMissing = errors.New("eligible account not found")

type Tx struct {
	*dbgen.Queries
	Raw pgx.Tx
}

func (s Store) WithActor(ctx context.Context, actor, target pgtype.UUID, session int64, fn func(Tx, string) error) error {
	return pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(raw pgx.Tx) error {
		tx := Tx{dbgen.New(raw), raw}
		// Same order as role changes and closure. The actor row serializes the quota
		// across sessions and processes, even when the search has no result.
		if err := tx.LockConsoleAccounts(ctx, dbgen.LockConsoleAccountsParams{Actor: actor, Target: target}); err != nil {
			return err
		}
		role, err := tx.LockConsoleActor(ctx, dbgen.LockConsoleActorParams{ID: session, UserID: actor})
		if err != nil {
			return err
		}
		return fn(tx, role)
	})
}

func (tx Tx) Record(ctx context.Context, actor, target pgtype.UUID, action, reason string, success bool) error {
	return tx.RecordConsoleSupport(ctx, dbgen.RecordConsoleSupportParams{ActorID: actor, TargetID: target, Action: action, Reason: reason, Success: success})
}

func (tx Tx) User(ctx context.Context, id pgtype.UUID, email string) (dbgen.ConsoleUserRow, error) {
	return tx.ConsoleUser(ctx, dbgen.ConsoleUserParams{ID: id, Email: email})
}

func (tx Tx) SetStatus(ctx context.Context, id pgtype.UUID, prior, next string) error {
	n, err := tx.ConsoleChangeStatus(ctx, dbgen.ConsoleChangeStatusParams{ID: id, PreviousStatus: prior, NextStatus: next})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrMissing
	}
	return nil
}

func (s Store) Denied(ctx context.Context, actor, target pgtype.UUID, action string) error {
	return s.RecordConsoleSupport(ctx, dbgen.RecordConsoleSupportParams{ActorID: actor, TargetID: target, Action: action})
}

type GrantPlus = dbgen.GrantPlusParams
type RevokePlus = dbgen.RevokePlusParams
