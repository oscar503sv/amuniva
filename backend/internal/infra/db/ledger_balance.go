package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

// LedgerBalanceCounts is the global result of verify_ledger_balances().
type LedgerBalanceCounts struct {
	AccountsChecked    int64
	MismatchedAccounts int64
	MissingBalanceRows int64
}

// LedgerRebuildCounts is the result of one rebuild_ledger_balances() call.
type LedgerRebuildCounts struct {
	SpacesProcessed  int64
	AccountsChecked  int64
	AccountsRepaired int64
}

type LedgerBalanceStore struct {
	pool *pgxpool.Pool
}

func NewLedgerBalanceStore(pool *pgxpool.Pool) *LedgerBalanceStore {
	return &LedgerBalanceStore{pool: pool}
}

// VerifyLedgerBalances runs the read-only check with a bounded statement_timeout.
func (s *LedgerBalanceStore) VerifyLedgerBalances(ctx context.Context, timeout time.Duration) (LedgerBalanceCounts, error) {
	if timeout <= 0 {
		return LedgerBalanceCounts{}, errors.New("ledger verification timeout must be positive")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return LedgerBalanceCounts{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	timeoutValue := fmt.Sprintf("%dms", max(timeout.Milliseconds(), 1))
	if _, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', $1, true)", timeoutValue); err != nil {
		return LedgerBalanceCounts{}, err
	}
	row, err := dbgen.New(tx).VerifyLedgerBalances(ctx)
	if err != nil {
		return LedgerBalanceCounts{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LedgerBalanceCounts{}, err
	}
	return LedgerBalanceCounts{
		AccountsChecked:    row.AccountsChecked,
		MismatchedAccounts: row.MismatchedAccounts,
		MissingBalanceRows: row.MissingBalanceRows,
	}, nil
}

// ListPersonalSpaceIDs returns the spaces to rebuild when no explicit space is requested.
func ListPersonalSpaceIDs(ctx context.Context, pool *pgxpool.Pool) ([]pgtype.UUID, error) {
	return dbgen.New(pool).ListPersonalSpaceIDs(ctx)
}

// ErrLedgerRebuildTransient reports a lock/serialization conflict that can be retried.
var ErrLedgerRebuildTransient = errors.New("ledger rebuild hit a transient lock conflict; retry later")

// LedgerRebuildTransientError keeps the PostgreSQL SQLSTATE for CLI reporting.
type LedgerRebuildTransientError struct {
	SQLState string
}

func (e *LedgerRebuildTransientError) Error() string {
	return fmt.Sprintf("%s (SQLSTATE %s)", ErrLedgerRebuildTransient.Error(), e.SQLState)
}

func (e *LedgerRebuildTransientError) Unwrap() error {
	return ErrLedgerRebuildTransient
}

// RebuildLedgerBalancesForSpace rebuilds one personal space in its own transaction.
func RebuildLedgerBalancesForSpace(
	ctx context.Context, pool *pgxpool.Pool, spaceID pgtype.UUID, dryRun bool, runID string,
) (LedgerRebuildCounts, error) {
	if !spaceID.Valid {
		return LedgerRebuildCounts{}, errors.New("personal space id is required")
	}
	var parsedRunID pgtype.UUID
	if err := parsedRunID.Scan(runID); err != nil || !parsedRunID.Valid {
		return LedgerRebuildCounts{}, errors.New("run id must be a UUID")
	}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return LedgerRebuildCounts{}, mapLedgerRebuildError(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	// Short lock wait so one busy space cannot hold the maintenance job indefinitely.
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return LedgerRebuildCounts{}, mapLedgerRebuildError(err)
	}
	if _, err := tx.Exec(ctx, "SELECT set_config('amuniva.ledger_balance_rebuild_run_id', $1, true)", parsedRunID.String()); err != nil {
		return LedgerRebuildCounts{}, mapLedgerRebuildError(err)
	}
	row, err := dbgen.New(tx).RebuildLedgerBalances(ctx, dbgen.RebuildLedgerBalancesParams{
		SpaceID: spaceID, DryRun: dryRun,
	})
	if err != nil {
		return LedgerRebuildCounts{}, mapLedgerRebuildError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return LedgerRebuildCounts{}, mapLedgerRebuildError(err)
	}
	return LedgerRebuildCounts{
		SpacesProcessed:  row.SpacesProcessed,
		AccountsChecked:  row.AccountsChecked,
		AccountsRepaired: row.AccountsRepaired,
	}, nil
}

func mapLedgerRebuildError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "40P01", "40001", "55P03":
			return &LedgerRebuildTransientError{SQLState: pgErr.Code}
		}
	}
	return err
}
