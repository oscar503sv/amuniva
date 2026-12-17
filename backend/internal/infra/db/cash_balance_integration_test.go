//go:build integration

package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const insufficientCash = "AM117"

func TestCashBalancePolicy(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	f := createMovementFixture(t, runtime)
	space := f.params.SpaceID
	createAsset := func(kind string) (pgtype.UUID, int64) {
		t.Helper()
		ledgerID, err := q.CreateUserLedgerAccount(t.Context(), dbgen.CreateUserLedgerAccountParams{
			SpaceID: space, CurrencyCode: "USD", Name: kind, Class: "ASSET",
		})
		if err != nil {
			t.Fatal(err)
		}
		id, err := q.CreateFinancialAccount(t.Context(), dbgen.CreateFinancialAccountParams{
			SpaceID: space, CurrencyCode: "USD", LedgerAccountID: ledgerID,
			LedgerClass: "ASSET", Name: kind, Kind: kind,
		})
		if err != nil {
			t.Fatal(err)
		}
		return id, ledgerID
	}
	cash, cashLedger := createAsset("CASH")
	other, otherLedger := createAsset("OTHER_ASSET")
	record := func(kind string, account pgtype.UUID, amount int64) (dbgen.RecordFinancialTransactionRow, error) {
		p := f.params
		p.Kind, p.PrimaryAccountID, p.AmountMinor = kind, account, amount
		return q.RecordFinancialTransaction(t.Context(), p)
	}
	mustRecord := func(kind string, account pgtype.UUID, amount int64) dbgen.RecordFinancialTransactionRow {
		t.Helper()
		row, err := record(kind, account, amount)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	assertCounts := func(n int64) {
		t.Helper()
		assertJournalCounts(t, runtime, space, n, 2*n)
		if got := scalar[int64](t, runtime, "SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1", space); got != n {
			t.Fatalf("movements = %d, want %d", got, n)
		}
		assertJournalConsistency(t, q, space)
	}

	mustRecord("OPENING", cash, 10)
	_, err := record("EXPENSE", cash, 11)
	requireJournalState(t, err, insufficientCash)
	assertCounts(1)
	assertJournalBalance(t, q, space, cashLedger, 10, 0)
	assertJournalBalance(t, q, space, f.expenseLedger, 0, 0)

	income := mustRecord("INCOME", cash, 4)
	mustRecord("EXPENSE", cash, 14)
	assertJournalBalance(t, q, space, cashLedger, 14, 14)
	_, err = q.ReverseFinancialTransaction(t.Context(), dbgen.ReverseFinancialTransactionParams{
		SpaceID: space, ActorUserID: f.params.ActorUserID,
		EffectiveDate: f.params.EffectiveDate, TransactionPublicID: income.TransactionPublicID,
	})
	requireJournalState(t, err, insufficientCash)

	adjustment := dbgen.PostJournalEntryParams{
		SpaceID: space, CurrencyCode: "USD", Kind: "ADJUSTMENT", ActorUserID: f.params.ActorUserID,
		EffectiveDate: f.params.EffectiveDate, LedgerAccountIds: []int64{f.expenseLedger, cashLedger},
		DebitMinor: []int64{1, 0}, CreditMinor: []int64{0, 1},
	}
	_, err = q.PostJournalEntry(t.Context(), adjustment)
	requireJournalState(t, err, insufficientPrivilege)
	owner := dbgen.New(connect(t, "DB_TEST_MIGRATE_URL"))
	_, err = owner.PostJournalEntry(t.Context(), adjustment)
	requireJournalState(t, err, insufficientCash)
	assertCounts(3)
	assertJournalBalance(t, q, space, cashLedger, 14, 14)
	assertJournalBalance(t, q, space, f.incomeLedger, 0, 4)

	mustRecord("EXPENSE", f.params.PrimaryAccountID, 1)
	mustRecord("EXPENSE", other, 2)
	payment := f.params
	payment.Kind, payment.OtherAccountID = "CARD_PAYMENT", f.card
	if _, err := q.RecordFinancialTransaction(t.Context(), payment); err != nil {
		t.Fatal(err)
	}
	assertJournalBalance(t, q, space, f.bankLedger, 0, 11)
	assertJournalBalance(t, q, space, otherLedger, 0, 2)
	assertJournalBalance(t, q, space, f.cardLedger, 10, 0)

	mustRecord("INCOME", cash, 10)
	expense := f.params
	expense.Kind, expense.PrimaryAccountID, expense.AmountMinor = "EXPENSE", cash, 6
	results := runConcurrent(t, func(ctx context.Context, queries *dbgen.Queries) error {
		_, err := queries.RecordFinancialTransaction(ctx, expense)
		return err
	})
	if len(results) != 2 || results[0] != nil || sqlState(results[1]) != insufficientCash {
		t.Fatalf("concurrent expenses: %v", results)
	}
	assertCounts(8)
	assertJournalBalance(t, q, space, cashLedger, 24, 20)
}
