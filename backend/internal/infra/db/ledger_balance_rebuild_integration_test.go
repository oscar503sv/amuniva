//go:build integration

package db_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type ledgerVerifyCounts struct {
	AccountsChecked    int64
	MismatchedAccounts int64
	MissingBalanceRows int64
}

type ledgerRepairRow struct {
	ID                       int64
	RunID                    pgtype.UUID
	LedgerAccountID          int64
	SpaceID                  pgtype.UUID
	PreviousDebitTotalMinor  int64
	PreviousCreditTotalMinor int64
	NewDebitTotalMinor       int64
	NewCreditTotalMinor      int64
}

func queryLedgerVerify(t *testing.T, conn *pgx.Conn) ledgerVerifyCounts {
	t.Helper()
	var counts ledgerVerifyCounts
	if err := conn.QueryRow(t.Context(), `
		SELECT accounts_checked::bigint, mismatched_accounts::bigint, missing_balance_rows::bigint
		FROM amuniva.verify_ledger_balances()`).
		Scan(&counts.AccountsChecked, &counts.MismatchedAccounts, &counts.MissingBalanceRows); err != nil {
		t.Fatal(err)
	}
	return counts
}

func ledgerRepairs(t *testing.T, conn *pgx.Conn, space pgtype.UUID) []ledgerRepairRow {
	t.Helper()
	rows, err := conn.Query(t.Context(), `
		SELECT id, run_id, ledger_account_id, space_id,
		       previous_debit_total_minor, previous_credit_total_minor,
		       new_debit_total_minor, new_credit_total_minor
		FROM amuniva.ledger_balance_repairs
		WHERE space_id = $1
		ORDER BY id`, space)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var items []ledgerRepairRow
	for rows.Next() {
		var item ledgerRepairRow
		if err := rows.Scan(
			&item.ID, &item.RunID, &item.LedgerAccountID, &item.SpaceID,
			&item.PreviousDebitTotalMinor, &item.PreviousCreditTotalMinor,
			&item.NewDebitTotalMinor, &item.NewCreditTotalMinor,
		); err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return items
}

func ledgerRebuildPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), os.Getenv("DB_TEST_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestLedgerBalanceVerifyAndRebuild(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	p := journalFixture(t, runtime)
	if _, err := dbgen.New(owner).PostJournalEntry(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	first := p.LedgerAccountIds[0]
	assertJournalBalance(t, q, p.SpaceID, first, 10, 0)
	before := queryLedgerVerify(t, owner)

	// Corrupción de saldo como owner: verify debe detectar la divergencia.
	mustExec(t, owner, "UPDATE amuniva.ledger_account_balances SET debit_total_minor = 99 WHERE ledger_account_id = $1", first)
	corrupted := queryLedgerVerify(t, owner)
	if corrupted.MismatchedAccounts != before.MismatchedAccounts+1 {
		t.Fatalf("verify no detectó la divergencia: antes=%+v después=%+v", before, corrupted)
	}

	pool := ledgerRebuildPool(t)
	runID := "01900000-0000-7000-8000-000000000101"
	dryRun, err := db.RebuildLedgerBalancesForSpace(t.Context(), pool, p.SpaceID, true, runID)
	if err != nil {
		t.Fatal(err)
	}
	if dryRun.SpacesProcessed != 1 || dryRun.AccountsChecked != 2 || dryRun.AccountsRepaired != 1 {
		t.Fatalf("dry-run inesperado: %+v", dryRun)
	}
	assertJournalBalance(t, q, p.SpaceID, first, 99, 0)
	if repairs := ledgerRepairs(t, owner, p.SpaceID); len(repairs) != 0 {
		t.Fatalf("el dry-run escribió reparaciones: %+v", repairs)
	}
	if got := queryLedgerVerify(t, owner); got.MismatchedAccounts != corrupted.MismatchedAccounts {
		t.Fatalf("el dry-run modificó el estado: %+v", got)
	}

	rebuilt, err := db.RebuildLedgerBalancesForSpace(t.Context(), pool, p.SpaceID, false, runID)
	if err != nil {
		t.Fatal(err)
	}
	if rebuilt.SpacesProcessed != 1 || rebuilt.AccountsChecked != 2 || rebuilt.AccountsRepaired != 1 {
		t.Fatalf("reparación inesperada: %+v", rebuilt)
	}
	assertJournalBalance(t, q, p.SpaceID, first, 10, 0)
	repairs := ledgerRepairs(t, owner, p.SpaceID)
	if len(repairs) != 1 {
		t.Fatalf("se esperaba una reparación, got %+v", repairs)
	}
	repair := repairs[0]
	if repair.LedgerAccountID != first || repair.PreviousDebitTotalMinor != 99 ||
		repair.PreviousCreditTotalMinor != 0 || repair.NewDebitTotalMinor != 10 ||
		repair.NewCreditTotalMinor != 0 || repair.RunID.String() != runID {
		t.Fatalf("reparación inesperada: %+v", repair)
	}
	if got := queryLedgerVerify(t, owner); got.MismatchedAccounts != before.MismatchedAccounts {
		t.Fatalf("verify tras reparar: %+v, antes=%+v", got, before)
	}

	runID2 := "01900000-0000-7000-8000-000000000102"
	again, err := db.RebuildLedgerBalancesForSpace(t.Context(), pool, p.SpaceID, false, runID2)
	if err != nil {
		t.Fatal(err)
	}
	if again.AccountsRepaired != 0 {
		t.Fatalf("la segunda reconstrucción reparó %d cuentas", again.AccountsRepaired)
	}
	if got := len(ledgerRepairs(t, owner, p.SpaceID)); got != 1 {
		t.Fatalf("la segunda reconstrucción añadió reparaciones: %d", got)
	}
	assertJournalConsistency(t, q, p.SpaceID)
}

func TestLedgerMissingBalanceRowIsRecreated(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	p := journalFixture(t, runtime)
	if _, err := dbgen.New(owner).PostJournalEntry(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	second := p.LedgerAccountIds[1]
	before := queryLedgerVerify(t, owner)
	mustExec(t, owner, "DELETE FROM amuniva.ledger_account_balances WHERE ledger_account_id = $1", second)
	missing := queryLedgerVerify(t, owner)
	if missing.MissingBalanceRows != before.MissingBalanceRows+1 {
		t.Fatalf("verify no detectó la fila faltante: antes=%+v después=%+v", before, missing)
	}

	pool := ledgerRebuildPool(t)
	dryRun, err := db.RebuildLedgerBalancesForSpace(t.Context(), pool, p.SpaceID, true, "01900000-0000-7000-8000-000000000201")
	if err != nil {
		t.Fatal(err)
	}
	if dryRun.AccountsRepaired != 1 {
		t.Fatalf("dry-run no informó la fila faltante: %+v", dryRun)
	}
	if scalar[int64](t, owner, "SELECT count(*) FROM amuniva.ledger_account_balances WHERE ledger_account_id = $1", second) != 0 {
		t.Fatal("el dry-run recreó la fila de saldo")
	}

	rebuilt, err := db.RebuildLedgerBalancesForSpace(t.Context(), pool, p.SpaceID, false, "01900000-0000-7000-8000-000000000202")
	if err != nil {
		t.Fatal(err)
	}
	if rebuilt.AccountsRepaired != 1 {
		t.Fatalf("reconstrucción de fila faltante inesperada: %+v", rebuilt)
	}
	assertJournalBalance(t, q, p.SpaceID, second, 0, 10)
	repairs := ledgerRepairs(t, owner, p.SpaceID)
	if len(repairs) != 1 || repairs[0].LedgerAccountID != second ||
		repairs[0].PreviousDebitTotalMinor != 0 || repairs[0].PreviousCreditTotalMinor != 0 ||
		repairs[0].NewDebitTotalMinor != 0 || repairs[0].NewCreditTotalMinor != 10 {
		t.Fatalf("reparación de fila faltante inesperada: %+v", repairs)
	}
	if got := queryLedgerVerify(t, owner); got.MissingBalanceRows != before.MissingBalanceRows {
		t.Fatalf("verify tras recrear: %+v, antes=%+v", got, before)
	}
	assertJournalConsistency(t, q, p.SpaceID)
}

func TestLedgerBalanceRepairPrivilegesAndImmutability(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	worker := connect(t, "DB_TEST_WORKER_URL")
	readonly := connect(t, "DB_TEST_READONLY_URL")
	q := dbgen.New(runtime)
	p := journalFixture(t, runtime)
	if _, err := dbgen.New(owner).PostJournalEntry(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	mustExec(t, owner, "UPDATE amuniva.ledger_account_balances SET credit_total_minor = 7 WHERE ledger_account_id = $1", p.LedgerAccountIds[1])
	pool := ledgerRebuildPool(t)
	if _, err := db.RebuildLedgerBalancesForSpace(t.Context(), pool, p.SpaceID, false, "01900000-0000-7000-8000-000000000301"); err != nil {
		t.Fatal(err)
	}
	repairs := ledgerRepairs(t, owner, p.SpaceID)
	if len(repairs) != 1 {
		t.Fatalf("se esperaba una reparación para probar inmutabilidad: %+v", repairs)
	}
	repairID := repairs[0].ID

	// app_worker puede verificar pero no reconstruir ni tocar la tabla de reparaciones.
	var checked int64
	if err := worker.QueryRow(t.Context(), "SELECT accounts_checked::bigint FROM amuniva.verify_ledger_balances()").Scan(&checked); err != nil {
		t.Fatalf("app_worker no pudo verificar: %v", err)
	}
	requireRollbackSQLState(t, worker, "SELECT * FROM amuniva.rebuild_ledger_balances(NULL, true)", insufficientPrivilege)
	for _, statement := range []string{
		"SELECT * FROM amuniva.ledger_balance_repairs",
		"INSERT INTO amuniva.ledger_balance_repairs DEFAULT VALUES",
		"UPDATE amuniva.ledger_balance_repairs SET new_debit_total_minor = 1 WHERE false",
		"DELETE FROM amuniva.ledger_balance_repairs WHERE false",
	} {
		requireRollbackSQLState(t, worker, statement, insufficientPrivilege)
	}
	requireRollbackSQLState(t, readonly, "SELECT * FROM amuniva.ledger_balance_repairs", insufficientPrivilege)

	// La tabla de reparaciones es append-only incluso para el dueño.
	requireRollbackSQLState(t, owner, "UPDATE amuniva.ledger_balance_repairs SET new_debit_total_minor = new_debit_total_minor WHERE id = $1", "AM002", repairID)
	requireRollbackSQLState(t, owner, "DELETE FROM amuniva.ledger_balance_repairs WHERE id = $1", "AM002", repairID)
	requireRollbackSQLState(t, owner, "TRUNCATE amuniva.ledger_balance_repairs", "AM002")

	// app_migrator conserva lectura directa y ejecución de ambas funciones.
	if got := scalar[bool](t, owner, "SELECT has_table_privilege('app_migrator', 'amuniva.ledger_balance_repairs', 'SELECT')"); !got {
		t.Fatal("app_migrator debería poder leer ledger_balance_repairs")
	}
	if got := scalar[bool](t, owner, "SELECT has_table_privilege('app_readonly', 'amuniva.ledger_balance_repairs', 'SELECT')"); got {
		t.Fatal("app_readonly no debería leer ledger_balance_repairs")
	}
	_ = q
}

func TestLedgerRebuildRequiresSpaceID(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	_, err := owner.Exec(t.Context(), "SELECT * FROM amuniva.rebuild_ledger_balances(NULL, true)")
	if sqlState(err) != "22004" || !strings.Contains(err.Error(), "p_space_id") {
		t.Fatalf("expected p_space_id validation error, got %v", err)
	}
}

func TestLedgerRebuildConcurrentWithPostings(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	p := journalFixture(t, runtime)
	post := dbgen.New(owner)
	pool := ledgerRebuildPool(t)
	const iterations = 50

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	postDone := make(chan error, 1)
	go func() {
		for range iterations {
			if _, err := post.PostJournalEntry(ctx, p); err != nil {
				postDone <- err
				return
			}
		}
		postDone <- nil
	}()

	var rebuildErr error
	runID := "01900000-0000-7000-8000-000000000401"
	for range iterations {
		if _, err := db.RebuildLedgerBalancesForSpace(ctx, pool, p.SpaceID, false, runID); err != nil {
			rebuildErr = err
			break
		}
	}
	postErr := <-postDone
	if postErr != nil {
		t.Fatalf("contabilización concurrente falló: %v", postErr)
	}
	if rebuildErr != nil {
		if errors.Is(rebuildErr, db.ErrLedgerRebuildTransient) {
			t.Fatalf("conflicto transitorio sin reintento en concurrencia: %v", rebuildErr)
		}
		t.Fatalf("reconstrucción concurrente falló: %v", rebuildErr)
	}
	assertJournalBalance(t, q, p.SpaceID, p.LedgerAccountIds[0], iterations*10, 0)
	assertJournalBalance(t, q, p.SpaceID, p.LedgerAccountIds[1], 0, iterations*10)
	assertJournalConsistency(t, q, p.SpaceID)
}

// Check committed fixtures after the last integration test, including repeat
// runs against the same database. Never use the development connection.
func TestMain(m *testing.M) {
	code := m.Run()
	if url := os.Getenv("DB_TEST_WORKER_URL"); code == 0 && url != "" && os.Getenv("AMUNIVA_VERIFY_DEV") != "1" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		conn, err := pgx.Connect(ctx, url)
		if err != nil {
			fmt.Fprintln(os.Stderr, "cannot connect for final ledger verification")
			code = 1
		} else {
			counts, err := dbgen.New(conn).VerifyLedgerBalances(ctx)
			if err != nil || counts.MismatchedAccounts != 0 || counts.MissingBalanceRows != 0 {
				fmt.Fprintln(os.Stderr, "final ledger verification failed", counts.MismatchedAccounts, counts.MissingBalanceRows)
				code = 1
			}
			_ = conn.Close(ctx)
		}
		cancel()
	}
	os.Exit(code)
}
