package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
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
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

type lookupEnv func(string) (string, bool)

const (
	ledgerVerifyTimeout       = 60 * time.Second
	ledgerListSpacesTimeout   = 30 * time.Second
	ledgerRebuildSpaceTimeout = 2 * time.Minute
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
	FailedSpaceIndex int    `json:"failed_space_index,omitempty"`
	SQLState         string `json:"sqlstate,omitempty"`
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
	case "bootstrap-console":
		if len(args) != 1 {
			return errors.New("usage: migrate bootstrap-console < email-file")
		}
		return bootstrapConsole(lookup, os.Stdin)
	case "console-recover":
		if len(args) != 1 {
			return errors.New("usage: migrate console-recover < owner-and-successor-ids")
		}
		return recoverConsole(lookup, os.Stdin)
	case "restore-account":
		return restoreAccount(args[1:], lookup, out)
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

type rebuildSpaceFunc func(context.Context, pgtype.UUID, bool, string) (db.LedgerRebuildCounts, error)

func runLedgerRebuild(lookup lookupEnv, out io.Writer, spaceID pgtype.UUID, dryRun bool) error {
	baseCtx := context.Background()
	pool, err := openMigratePool(baseCtx, lookup)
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
		listCtx, cancel := context.WithTimeout(baseCtx, ledgerListSpacesTimeout)
		spaceIDs, err = db.ListPersonalSpaceIDs(listCtx, pool)
		cancel()
		if err != nil {
			return fmt.Errorf("could not list personal spaces: %s", safeErrorType(err))
		}
	}

	return runRebuildSpaces(baseCtx, out, spaceIDs, dryRun, runID, ledgerRebuildSpaceTimeout,
		func(ctx context.Context, id pgtype.UUID, dry bool, run string) (db.LedgerRebuildCounts, error) {
			return db.RebuildLedgerBalancesForSpace(ctx, pool, id, dry, run)
		})
}

func runRebuildSpaces(
	ctx context.Context, out io.Writer, spaceIDs []pgtype.UUID, dryRun bool, runID string,
	timeout time.Duration, rebuild rebuildSpaceFunc,
) error {
	result := rebuildOutput{RunID: runID, DryRun: dryRun}
	for index, id := range spaceIDs {
		spaceCtx, cancel := context.WithTimeout(ctx, timeout)
		counts, err := rebuild(spaceCtx, id, dryRun, runID)
		cancel()
		if err != nil {
			state := sqlStateOf(err)
			result.FailedSpaceIndex = index + 1
			result.SQLState = state
			if encodeErr := json.NewEncoder(out).Encode(result); encodeErr != nil {
				return fmt.Errorf("could not write partial rebuild result: %w", encodeErr)
			}
			if state == "" {
				state = safeErrorType(err)
			}
			if errors.Is(err, db.ErrLedgerRebuildTransient) {
				return fmt.Errorf(
					"ledger rebuild stopped at space %d/%d after %d processed (SQLSTATE %s): transient lock conflict; retry later",
					index+1, len(spaceIDs), result.SpacesProcessed, state,
				)
			}
			return fmt.Errorf("ledger rebuild stopped at space %d/%d after %d processed: %s",
				index+1, len(spaceIDs), result.SpacesProcessed, state)
		}
		result.SpacesProcessed += counts.SpacesProcessed
		result.AccountsChecked += counts.AccountsChecked
		result.AccountsRepaired += counts.AccountsRepaired
	}
	return json.NewEncoder(out).Encode(result)
}

func newRunID() (string, error) {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	if _, err := rand.Read(b[6:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func sqlStateOf(err error) string {
	var transient *db.LedgerRebuildTransientError
	if errors.As(err, &transient) {
		return transient.SQLState
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func safeErrorType(err error) string {
	if state := sqlStateOf(err); state != "" {
		return "PostgreSQL SQLSTATE " + state
	}
	return fmt.Sprintf("%T", err)
}

// Read from stdin to keep the address out of process arguments and container metadata.
func bootstrapConsole(lookup lookupEnv, in io.Reader) error {
	scanner := bufio.NewScanner(in)
	if !scanner.Scan() {
		return errors.New("missing account address")
	}
	email := scanner.Text()
	if scanner.Scan() || scanner.Err() != nil {
		return errors.New("expected one address")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := openMigratePool(ctx, lookup)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := platform.New(pool).Bootstrap(ctx, email); err != nil {
		return errors.New("bootstrap failed: check verified active account and absence of console roles")
	}
	return nil
}
