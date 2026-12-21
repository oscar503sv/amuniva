//go:build integration

package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func openingCorrectionFixture(t *testing.T, runtime *pgx.Conn) movementFixture {
	t.Helper()
	f := createMovementFixture(t, runtime)
	if _, err := dbgen.New(runtime).CreateMembership(t.Context(), dbgen.CreateMembershipParams{
		SpaceID: f.params.SpaceID, SpaceKind: "PERSONAL", UserID: f.params.ActorUserID, Role: "OWNER",
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestOpeningBalanceCorrectionRejectsMultipleCurrentOpenings(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := dbgen.New(connect(t, "DB_TEST_MIGRATE_URL"))
	f := openingCorrectionFixture(t, runtime)

	// Run the privileged journal routine directly to create a second opening
	// without a visible movement. The runtime account creation path forbids this.
	for _, amount := range []int64{100, 200} {
		if _, err := owner.PostJournalEntry(t.Context(), dbgen.PostJournalEntryParams{
			SpaceID: f.params.SpaceID, ActorUserID: f.params.ActorUserID, CurrencyCode: "USD",
			Kind: "OPENING", EffectiveDate: f.params.EffectiveDate,
			LedgerAccountIds: []int64{f.bankLedger, f.openingLedger},
			DebitMinor:       []int64{amount, 0}, CreditMinor: []int64{0, amount},
		}); err != nil {
			t.Fatal(err)
		}
	}

	q := dbgen.New(runtime)
	err := q.CorrectFinancialAccountOpening(t.Context(), dbgen.CorrectFinancialAccountOpeningParams{
		SpaceID: f.params.SpaceID, ActorUserID: f.params.ActorUserID,
		AccountID: f.params.PrimaryAccountID, Amount: 123,
	})
	requireJournalState(t, err, "AM118")
	assertJournalCounts(t, runtime, f.params.SpaceID, 2, 4)
	assertJournalBalance(t, q, f.params.SpaceID, f.bankLedger, 300, 0)
	assertJournalBalance(t, q, f.params.SpaceID, f.openingLedger, 0, 300)
	assertJournalConsistency(t, q, f.params.SpaceID)
	if events := scalar[int](t, runtime, "SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1", f.params.SpaceID); events != 0 {
		t.Fatalf("ambiguous opening correction wrote %d audit events", events)
	}
}

func TestOpeningBalanceCorrectionSerializesWithAccountOperations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string
		next  string
	}{
		{"movement wins", "movement", "correction"},
		{"archive wins", "archive", "correction"},
		{"correction wins", "correction", "movement"},
		{"two corrections", "correction", "correction"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			first := connect(t, "DB_TEST_RUNTIME_URL")
			second := connect(t, "DB_TEST_RUNTIME_URL")
			observer := connect(t, "DB_TEST_RUNTIME_URL")
			f := openingCorrectionFixture(t, first)
			f.params.Kind = "INCOME"
			if _, err := second.Exec(ctx, "SET lock_timeout = '6s'"); err != nil {
				t.Fatal(err)
			}
			correct := func(q *dbgen.Queries, amount int64) error {
				return q.CorrectFinancialAccountOpening(ctx, dbgen.CorrectFinancialAccountOpeningParams{
					SpaceID: f.params.SpaceID, ActorUserID: f.params.ActorUserID,
					AccountID: f.params.PrimaryAccountID, Amount: amount,
				})
			}
			if err := correct(dbgen.New(first), 100); err != nil {
				t.Fatal(err)
			}
			observation := dbgen.New(observer)
			assertJournalBalance(t, observation, f.params.SpaceID, f.bankLedger, 100, 0)
			assertJournalConsistency(t, observation, f.params.SpaceID)
			run := func(q *dbgen.Queries, operation string, amount int64) error {
				switch operation {
				case "correction":
					return correct(q, amount)
				case "archive":
					archived := pgtype.Text{String: "ARCHIVED", Valid: true}
					if err := q.UpdateUserFinancialAccount(ctx, dbgen.UpdateUserFinancialAccountParams{
						SpaceID: f.params.SpaceID, ID: f.params.PrimaryAccountID, Status: archived,
					}); err != nil {
						return err
					}
					_, err := q.UpdateUserLedgerAccount(ctx, dbgen.UpdateUserLedgerAccountParams{
						SpaceID: f.params.SpaceID, ID: f.bankLedger, Status: archived,
					})
					return err
				default:
					_, err := q.RecordFinancialTransaction(ctx, f.params)
					return err
				}
			}

			tx, err := first.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if err := run(dbgen.New(tx), tc.first, 200); err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			go func() { result <- run(dbgen.New(second), tc.next, 300) }()
			if err := waitForAccountBlock(ctx, observer, second.PgConn().PID(), first.PgConn().PID()); err != nil {
				cancel()
				t.Fatal(errors.Join(err, <-result))
			}
			assertJournalBalance(t, observation, f.params.SpaceID, f.bankLedger, 100, 0)
			assertJournalConsistency(t, observation, f.params.SpaceID)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-result; tc.first == "archive" {
				requireJournalState(t, err, "AM118")
				account, err := observation.GetUserFinancialAccount(t.Context(), dbgen.GetUserFinancialAccountParams{
					SpaceID: f.params.SpaceID, ActorID: f.params.ActorUserID, ID: f.params.PrimaryAccountID,
				})
				if err != nil || account.Status != "ARCHIVED" || account.OpeningBalanceEditable {
					t.Fatalf("expected archived account with correction disabled, got status %q (%v)", account.Status, err)
				}
				assertJournalBalance(t, observation, f.params.SpaceID, f.bankLedger, 100, 0)
				assertJournalCounts(t, observer, f.params.SpaceID, 1, 2)
			} else if tc.first == "movement" {
				requireJournalState(t, err, "AM118")
				assertJournalBalance(t, observation, f.params.SpaceID, f.bankLedger, 110, 0)
				assertJournalCounts(t, observer, f.params.SpaceID, 2, 4)
			} else if err != nil {
				t.Fatal(err)
			} else if tc.next == "movement" {
				assertJournalBalance(t, observation, f.params.SpaceID, f.bankLedger, 310, 100)
				assertJournalCounts(t, observer, f.params.SpaceID, 4, 8)
			} else {
				assertJournalBalance(t, observation, f.params.SpaceID, f.bankLedger, 600, 300)
				assertJournalCounts(t, observer, f.params.SpaceID, 5, 10)
			}
			assertJournalConsistency(t, observation, f.params.SpaceID)
			if unbalanced := scalar[int](t, observer, `
				SELECT count(*) FROM (
				    SELECT journal_entry_id
				    FROM amuniva.journal_postings WHERE space_id = $1
				    GROUP BY journal_entry_id HAVING sum(debit_minor) <> sum(credit_minor)
				) AS unbalanced
			`, f.params.SpaceID); unbalanced != 0 {
				t.Fatalf("unbalanced journal entries: %d", unbalanced)
			}
		})
	}
}

func TestSharedPostingBlocksConcurrentOpeningCorrection(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	p := openingCorrectionFixture(t, runtime).params
	household := createTestHousehold(t, runtime, p.ActorUserID)
	member := createTestUser(t, q).ID
	addTestMembership(t, q, household, p.ActorUserID, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, member, "HOUSEHOLD", "MEMBER")
	const eligible = "SELECT amuniva.can_correct_account_opening($1, $2, $3)"
	if !scalar[bool](t, runtime, eligible, p.SpaceID, p.ActorUserID, p.PrimaryAccountID) ||
		scalar[bool](t, runtime, eligible, p.SpaceID, member, p.PrimaryAccountID) ||
		scalar[bool](t, runtime, eligible, household, p.ActorUserID, p.PrimaryAccountID) {
		t.Fatal("opening eligibility must be scoped to the personal account owner")
	}
	first := true
	results := runConcurrent(t, func(ctx context.Context, db *dbgen.Queries) error {
		if first {
			first = false
			_, err := db.CommandSharedExpense(ctx, dbgen.CommandSharedExpenseParams{
				HouseholdID: household, ActorID: p.ActorUserID, PayerID: p.ActorUserID, Action: "REGISTER",
				AccountID: p.PrimaryAccountID, Description: pgtype.Text{String: "Advance", Valid: true},
				ExpenseDate: p.EffectiveDate, TotalMinor: pgtype.Int8{Int64: 100, Valid: true},
				SplitMethod: pgtype.Text{String: "EQUAL", Valid: true}, MemberIds: []pgtype.UUID{member},
				SplitParameters: []int64{0}, Allocations: []int64{100},
			})
			return err
		}
		return db.CorrectFinancialAccountOpening(ctx, dbgen.CorrectFinancialAccountOpeningParams{
			SpaceID: p.SpaceID, ActorUserID: p.ActorUserID, AccountID: p.PrimaryAccountID, Amount: 123,
		})
	})
	requireJournalState(t, results[1], "AM118")
	assertJournalCounts(t, runtime, p.SpaceID, 1, 2)
	assertJournalConsistency(t, q, p.SpaceID)
}
