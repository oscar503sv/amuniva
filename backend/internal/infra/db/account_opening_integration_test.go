//go:build integration

package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestAccountOpeningCreationTransaction(t *testing.T) {
	ctx := t.Context()
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	fixture := journalFixture(t, runtime)
	q := dbgen.New(runtime)
	if err := q.ProvisionSystemLedgerAccounts(ctx, fixture.SpaceID); err != nil {
		t.Fatal(err)
	}

	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = savepoint.Rollback(ctx) }()

	var ledgerID int64
	// Even an explicit marker is overwritten by the insert trigger.
	if err := savepoint.QueryRow(ctx, `
		INSERT INTO amuniva.ledger_accounts (space_id, currency_code, name, class, created_xact_id)
		VALUES ($1, 'USD', 'Cuenta de prueba', 'ASSET', '0'::xid8) RETURNING id
	`, fixture.SpaceID).Scan(&ledgerID); err != nil {
		t.Fatal(err)
	}
	createAccount := func(q *dbgen.Queries, ledgerID int64) pgtype.UUID {
		t.Helper()
		id, err := q.CreateFinancialAccount(ctx, dbgen.CreateFinancialAccountParams{
			SpaceID: fixture.SpaceID, CurrencyCode: "USD", LedgerAccountID: ledgerID,
			LedgerClass: "ASSET", Name: "Cuenta de prueba", Kind: "BANK",
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	accountID := createAccount(q.WithTx(savepoint), ledgerID)
	if err := savepoint.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mixedID := createAccount(q.WithTx(tx), fixture.LedgerAccountIds[0])
	open := func(q *dbgen.Queries, id pgtype.UUID) error {
		return q.PostFinancialAccountOpening(ctx, dbgen.PostFinancialAccountOpeningParams{
			SpaceID: fixture.SpaceID, ActorUserID: fixture.ActorUserID, AccountID: id, Amount: 100,
		})
	}
	if err := open(q.WithTx(tx), accountID); err != nil {
		t.Fatalf("opening after releasing creation savepoint: %v", err)
	}
	for _, id := range []pgtype.UUID{mixedID, accountID} {
		attempt, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		openErr := open(q.WithTx(attempt), id)
		if err := attempt.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		requireJournalState(t, openErr, "AM116")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	assertJournalCounts(t, runtime, fixture.SpaceID, 1, 2)
	assertJournalBalance(t, q, fixture.SpaceID, ledgerID, 100, 0)
}
