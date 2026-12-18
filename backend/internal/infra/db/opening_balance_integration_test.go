//go:build integration

package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestOpeningBalanceCorrectionSerializesWithPosting(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string
		next  string
	}{
		{"movement wins", "movement", "correction"},
		{"correction wins", "correction", "movement"},
		{"two corrections", "correction", "correction"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			first := connect(t, "DB_TEST_RUNTIME_URL")
			second := connect(t, "DB_TEST_RUNTIME_URL")
			observer := connect(t, "DB_TEST_RUNTIME_URL")
			f := createMovementFixture(t, first)
			f.params.Kind = "INCOME"
			if _, err := dbgen.New(first).CreateMembership(ctx, dbgen.CreateMembershipParams{
				SpaceID: f.params.SpaceID, SpaceKind: "PERSONAL", UserID: f.params.ActorUserID, Role: "OWNER",
			}); err != nil {
				t.Fatal(err)
			}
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
				if operation == "correction" {
					return correct(q, amount)
				}
				_, err := q.RecordFinancialTransaction(ctx, f.params)
				return err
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
			if err := <-result; tc.first == "movement" {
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
