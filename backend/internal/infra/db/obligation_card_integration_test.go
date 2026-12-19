//go:build integration

package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestObligationCardAccountConstraintsAndMigrationDown(t *testing.T) {
	migration, err := os.ReadFile("../../../db/migrations/00032_obligation_card_account.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, down, ok := strings.Cut(string(migration), "-- +goose Down")
	if !ok {
		t.Fatal("missing migration Down marker")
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
	otherSpace := createPersonalTestSpace(t, q, createTestUser(t, q).ID)

	insertLedger := func(spaceID pgtype.UUID, class, name string) int64 {
		t.Helper()
		return scalar[int64](t, tx, `
			INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class)
			VALUES ($1, 'USD', $2, $3) RETURNING id`, spaceID, name, class)
	}
	insertAccount := func(spaceID pgtype.UUID, ledgerID int64, name, kind, class string) pgtype.UUID {
		t.Helper()
		return scalar[pgtype.UUID](t, tx, `
			INSERT INTO amuniva.financial_accounts
				(space_id, currency_code, ledger_account_id, name, kind, ledger_class)
			VALUES ($1, 'USD', $2, $3, $4, $5) RETURNING id`, spaceID, ledgerID, name, kind, class)
	}
	card := insertAccount(space, insertLedger(space, "LIABILITY", "Tarjeta"), "Tarjeta", "CREDIT_CARD", "LIABILITY")
	bank := insertAccount(space, insertLedger(space, "ASSET", "Banco"), "Banco", "BANK", "ASSET")
	loan := insertAccount(space, insertLedger(space, "LIABILITY", "Préstamo"), "Préstamo", "LOAN", "LIABILITY")
	foreignCard := insertAccount(otherSpace, insertLedger(otherSpace, "LIABILITY", "Ajena"), "Ajena", "CREDIT_CARD", "LIABILITY")

	const insertObligation = `
		INSERT INTO amuniva.obligations
			(space_id, currency_code, name, expected_minor, frequency, frequency_interval,
			 day_of_month, start_date, status, reminder_enabled, loan_account_id, card_account_id)
		VALUES ($1, 'USD', 'Obligación', 100, 'MONTHLY', 1, 1, DATE '2026-12-01', 'ACTIVE', false, $2, $3)
		RETURNING public_id`

	expectCheckFailure := func(args ...any) {
		t.Helper()
		save, err := tx.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		requireSQLState(t, save, insertObligation, checkViolation, args...)
		if err := save.Rollback(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	// Non-card account violates the kind guard trigger even though the FK matches.
	expectCheckFailure(space, nil, bank)
	// Card from another space violates the composite FK/trigger.
	expectCheckFailure(space, nil, foreignCard)
	// Loan and card at the same time violates the checklist constraint.
	expectCheckFailure(space, loan, card)
	obligationPublic := scalar[pgtype.UUID](t, tx, insertObligation, space, nil, card)

	// Down must abort atomically while a card-linked obligation exists.
	lockedDown, err := tx.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = lockedDown.Exec(t.Context(), down)
	if err == nil || !strings.Contains(errText(err), "tarjeta") {
		t.Fatalf("Down did not abort with a clear message: %v", err)
	}
	if err := lockedDown.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	var stillThere bool
	if err := tx.QueryRow(t.Context(), `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'amuniva' AND table_name = 'obligations' AND column_name = 'card_account_id'
		) AND EXISTS (SELECT 1 FROM amuniva.obligations WHERE public_id = $1)`, obligationPublic).Scan(&stillThere); err != nil || !stillThere {
		t.Fatalf("aborted Down changed schema/data: %v, %v", stillThere, err)
	}
}
