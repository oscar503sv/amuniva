package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type DB interface {
	dbgen.DBTX
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type Store struct {
	*dbgen.Queries
	db DB
}

func New(db DB) Store { return Store{dbgen.New(db), db} }

func (s Store) Session(ctx context.Context, hash []byte) (dbgen.FindConsoleSessionRow, error) {
	row, err := s.FindConsoleSession(ctx, hash)
	if err != nil || !row.RefreshDue {
		return row, err
	}
	n, err := s.RefreshConsoleSession(ctx, row.ID)
	if err == nil && n == 0 {
		return s.FindConsoleSession(ctx, hash)
	}
	return row, err
}

func (s Store) Logout(ctx context.Context, user pgtype.UUID, id int64) error {
	return pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		q := dbgen.New(tx)
		n, err := q.RevokeSession(ctx, dbgen.RevokeSessionParams{ID: id, UserID: user, Kind: "CONSOLE"})
		if err != nil || n == 0 {
			return err
		}
		return q.ConsoleEvent(ctx, dbgen.ConsoleEventParams{ActorID: user, Action: "LOGOUT", Success: true})
	})
}

func (s Store) Change(ctx context.Context, hash []byte, email, role string, remove pgtype.UUID) (string, error) {
	return s.ChangeConsoleRole(ctx, dbgen.ChangeConsoleRoleParams{TokenHash: hash, Email: email, Role: role, RemoveID: remove})
}
