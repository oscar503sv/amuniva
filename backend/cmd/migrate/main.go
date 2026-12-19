package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

type lookupEnv func(string) (string, bool)

const (
	ledgerVerifyTimeout  = 60 * time.Second
	ledgerRebuildTimeout = 5 * time.Minute
)

type verifyOutput struct {
	AccountsChecked    int64 `json:"accounts_checked"`
	MismatchedAccounts int64 `json:"mismatched_accounts"`
	MissingBalanceRows int64 `json:"missing_balance_rows"`
}

type rebuildOutput struct {
	RunID            string `json:"run_id"`
	SpacesProcessed  int64  `json:"spaces_processed"`
	AccountsChecked  int64  `json:"accounts_checked"`
	AccountsRepaired int64  `json:"accounts_repaired"`
	DryRun           bool   `json:"dry_run"`
}

func main() {
	if len(os.Args) == 1 {
		if err := runGoose(os.LookupEnv); err != nil {
			slog.Error("migration failed", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := runOps(os.Args[1:], os.LookupEnv, os.Stdout); err != nil {
		slog.Error("migration command failed", "error", err)
		os.Exit(1)
	}
}

func loadMigrateDSN(lookup lookupEnv) (string, error) {
	if _, set := lookup("DB_MIGRATE_PASSWORD_FILE"); !set {
		return "", errors.New("DB_MIGRATE_PASSWORD_FILE is required")
	}
	return config.DatabaseURL(lookup, "DB_MIGRATE_URL", "DB_MIGRATE_PASSWORD_FILE", "app_migrator")
}

func runGoose(lookup lookupEnv) error {
	dsn, err := loadMigrateDSN(lookup)
	if err != nil {
		return err
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return errors.New("invalid DB_MIGRATE_URL")
	}
	password, ok := u.User.Password()
	if !ok || password == "" {
		return errors.New("migration password is required")
	}
	u.User = url.User("app_migrator")

	// The password exists only in the environment of the goose process, outside
	// the DSN, argv and Docker container configuration. Exec preserves signals.
	const goose = "/goose"
	args := []string{goose, "-env=none", "-dir", "/migrations", "up"}
	env := []string{"GOOSE_DRIVER=postgres", "GOOSE_DBSTRING=" + u.String(), "PGPASSWORD=" + password}
	if err := syscall.Exec(goose, args, env); err != nil { // #nosec G204 -- Fixed binary and arguments.
		return errors.New("could not start goose")
	}
	return nil
}

func runOps(args []string, lookup lookupEnv, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("invalid migrate command")
	}
	switch args[0] {
	case "ledger-verify":
		if len(args) != 1 {
			return errors.New("usage: migrate ledger-verify")
		}
		return runLedgerVerify(lookup, out)
	case "ledger-rebuild":
		spaceID, dryRun, err := parseRebuildArgs(args[1:])
		if err != nil {
			return err
		}
		return runLedgerRebuild(lookup, out, spaceID, dryRun)
	default:
		return errors.New("invalid migrate command")
	}
}

func parseRebuildArgs(args []string) (pgtype.UUID, bool, error) {
	var spaceID pgtype.UUID
	flags := flag.NewFlagSet("ledger-rebuild", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	space := flags.String("space", "", "personal space UUID")
	dryRun := flags.Bool("dry-run", false, "report repairs without writing")
	if err := flags.Parse(args); err != nil {
		return spaceID, false, errors.New("usage: migrate ledger-rebuild [--space <uuid>] [--dry-run]")
	}
	if flags.NArg() != 0 {
		return spaceID, false, errors.New("usage: migrate ledger-rebuild [--space <uuid>] [--dry-run]")
	}
	if *space != "" {
		if err := spaceID.Scan(*space); err != nil || !spaceID.Valid {
			return spaceID, false, errors.New("--space must be a UUID")
		}
	}
	return spaceID, *dryRun, nil
}

func openMigratePool(ctx context.Context, lookup lookupEnv) (*pgxpool.Pool, error) {
	dsn, err := loadMigrateDSN(lookup)
	if err != nil {
		return nil, err
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid DB_MIGRATE_URL")
	}
	cfg.MaxConns = 1
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("could not initialize the database pool")
	}
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(connectCtx); err != nil {
		pool.Close()
		return nil, errors.New("could not connect to PostgreSQL as app_migrator")
	}
	return pool, nil
}

func runLedgerVerify(lookup lookupEnv, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), ledgerVerifyTimeout)
	defer cancel()
	pool, err := openMigratePool(ctx, lookup)
	if err != nil {
		return err
	}
	defer pool.Close()
	counts, err := db.NewLedgerBalanceStore(pool).VerifyLedgerBalances(ctx, ledgerVerifyTimeout)
	if err != nil {
		return fmt.Errorf("ledger verify failed: %s", safeErrorType(err))
	}
	return json.NewEncoder(out).Encode(verifyOutput{
		AccountsChecked:    counts.AccountsChecked,
		MismatchedAccounts: counts.MismatchedAccounts,
		MissingBalanceRows: counts.MissingBalanceRows,
	})
}

func runLedgerRebuild(lookup lookupEnv, out io.Writer, spaceID pgtype.UUID, dryRun bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), ledgerRebuildTimeout)
	defer cancel()
	pool, err := openMigratePool(ctx, lookup)
	if err != nil {
		return err
	}
	defer pool.Close()

	runID, err := newRunID()
	if err != nil {
		return errors.New("could not generate a run id")
	}
	var spaceIDs []pgtype.UUID
	if spaceID.Valid {
		spaceIDs = []pgtype.UUID{spaceID}
	} else {
		spaceIDs, err = db.ListPersonalSpaceIDs(ctx, pool)
		if err != nil {
			return fmt.Errorf("could not list personal spaces: %s", safeErrorType(err))
		}
	}

	result := rebuildOutput{RunID: runID, DryRun: dryRun}
	for _, id := range spaceIDs {
		counts, err := db.RebuildLedgerBalancesForSpace(ctx, pool, id, dryRun, runID)
		if err != nil {
			if errors.Is(err, db.ErrLedgerRebuildTransient) {
				return errors.New("ledger rebuild hit a transient lock conflict; retry later")
			}
			return fmt.Errorf("ledger rebuild failed: %s", safeErrorType(err))
		}
		result.SpacesProcessed += counts.SpacesProcessed
		result.AccountsChecked += counts.AccountsChecked
		result.AccountsRepaired += counts.AccountsRepaired
	}
	return json.NewEncoder(out).Encode(result)
}

func newRunID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func safeErrorType(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return "PostgreSQL SQLSTATE " + pgErr.Code
	}
	return fmt.Sprintf("%T", err)
}
