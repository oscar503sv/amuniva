//go:build integration

package db_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestCreditCardDayMigrationConstraints(t *testing.T) {
	migration, err := os.ReadFile("../../../db/migrations/00022_credit_card_days.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, down, ok := strings.Cut(string(migration), "-- +goose Down")
	if !ok {
		t.Fatal("missing migration Down marker")
	}

	constraintDefs := func(conn interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) []string {
		t.Helper()
		return scalar[[]string](t, conn, `
			SELECT array_agg(pg_get_constraintdef(oid) ORDER BY conname)
			FROM pg_constraint
			WHERE conrelid = 'amuniva.credit_card_details'::regclass
			  AND conname IN ('credit_card_details_statement_day_check', 'credit_card_details_due_day_check')`)
	}

	owner := connect(t, "DB_TEST_MIGRATE_URL")
	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	q := dbgen.New(tx)
	user := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, user.ID)
	ledger := scalar[int64](t, tx, `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
		VALUES ($1, 'USD', 'Tarjeta', 'LIABILITY') RETURNING id`, space)
	card := scalar[pgtype.UUID](t, tx, `
		INSERT INTO amuniva.financial_accounts
			(space_id, currency_code, ledger_account_id, ledger_class, name, kind)
		VALUES ($1, 'USD', $2, 'LIABILITY', 'Tarjeta', 'CREDIT_CARD') RETURNING id`, space, ledger)
	mustExec(t, tx, `
		INSERT INTO amuniva.credit_card_details (financial_account_id, statement_day, due_day)
		VALUES ($1, 30, 31)`, card)

	initial := constraintDefs(tx)
	if len(initial) != 2 || !strings.Contains(initial[0], "31") || !strings.Contains(initial[1], "31") {
		t.Fatalf("initial checks do not allow 1..31: %v", initial)
	}

	// Down must abort atomically and keep both constraints when days > 28 exist.
	failedDown, err := tx.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = failedDown.Exec(t.Context(), down)
	if !strings.Contains(errText(err), "00022") || sqlState(err) != "P0001" {
		t.Fatalf("Down did not abort with a clear message: %v", err)
	}
	if err := failedDown.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := constraintDefs(tx); !slices.Equal(got, initial) {
		t.Fatalf("aborted Down changed constraints: %v", got)
	}
	var statementDay, dueDay int16
	if err := tx.QueryRow(t.Context(), `
		SELECT statement_day, due_day FROM amuniva.credit_card_details WHERE financial_account_id = $1
	`, card).Scan(&statementDay, &dueDay); err != nil || statementDay != 30 || dueDay != 31 {
		t.Fatalf("aborted Down changed card days: %d/%d (%v)", statementDay, dueDay, err)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
