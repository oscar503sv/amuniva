//go:build integration

package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestAccountArchiveLocksAgainstPosting(t *testing.T) {
	for _, operation := range []string{"record", "reverse"} {
		for _, archiveFirst := range []bool{true, false} {
			order := "posting-first"
			if archiveFirst {
				order = "archive-first"
			}
			t.Run(operation+"/"+order, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				archiveConn := connect(t, "DB_TEST_RUNTIME_URL")
				postConn := connect(t, "DB_TEST_RUNTIME_URL")
				observer := connect(t, "DB_TEST_RUNTIME_URL")
				// Keep the contenders waiting past the observer's three-second deadline.
				for _, conn := range []*pgx.Conn{archiveConn, postConn} {
					if _, err := conn.Exec(ctx, "SET lock_timeout = '6s'"); err != nil {
						t.Fatal(err)
					}
				}
				f := createMovementFixture(t, archiveConn)
				f.params.Kind = "TRANSFER"
				f.params.OtherAccountID = f.destination
				q := dbgen.New(postConn)
				original, err := q.RecordFinancialTransaction(ctx, f.params)
				if err != nil {
					t.Fatal(err)
				}
				post := func(q *dbgen.Queries) error {
					if operation == "record" {
						_, err := q.RecordFinancialTransaction(ctx, f.params)
						return err
					}
					_, err := q.ReverseFinancialTransaction(ctx, dbgen.ReverseFinancialTransactionParams{
						SpaceID: f.params.SpaceID, ActorUserID: f.params.ActorUserID,
						TransactionPublicID: original.TransactionPublicID, EffectiveDate: f.params.EffectiveDate,
					})
					return err
				}
				archive, err := archiveConn.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = archive.Rollback(ctx) }()
				lockAndArchive := func() error {
					_, err := dbgen.New(archive).LockUserFinancialAccount(ctx, dbgen.LockUserFinancialAccountParams{
						SpaceID: f.params.SpaceID, ID: f.destination,
					})
					if err != nil {
						return err
					}
					_, err = archive.Exec(ctx, "UPDATE amuniva.financial_accounts SET status = 'ARCHIVED' WHERE space_id = $1 AND id = $2", f.params.SpaceID, f.destination)
					return err
				}
				finishArchive := func() {
					t.Helper()
					if _, err := archive.Exec(ctx, "UPDATE amuniva.ledger_accounts SET status = 'ARCHIVED' WHERE space_id = $1 AND id = $2", f.params.SpaceID, f.destinationLedger); err != nil {
						t.Fatal(err)
					}
					if err := archive.Commit(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if archiveFirst {
					if err := lockAndArchive(); err != nil {
						t.Fatal(err)
					}
					result := make(chan error, 1)
					go func() { result <- post(q) }()
					if err := waitForAccountBlock(ctx, observer, postConn.PgConn().PID(), archiveConn.PgConn().PID()); err != nil {
						cancel()
						t.Fatal(errors.Join(err, <-result))
					}
					finishArchive()
					requireJournalState(t, <-result, "AM106")
				} else {
					postTx, err := postConn.Begin(ctx)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = postTx.Rollback(ctx) }()
					if err := post(dbgen.New(postTx)); err != nil {
						t.Fatal(err)
					}
					result := make(chan error, 1)
					go func() { result <- lockAndArchive() }()
					if err := waitForAccountBlock(ctx, observer, archiveConn.PgConn().PID(), postConn.PgConn().PID()); err != nil {
						cancel()
						t.Fatal(errors.Join(err, <-result))
					}
					if err := postTx.Commit(ctx); err != nil {
						t.Fatal(err)
					}
					if err := <-result; err != nil {
						t.Fatal(err)
					}
					finishArchive()
				}
				wantCount := 2
				if archiveFirst {
					wantCount = 1
				}
				count := scalar[int](t, observer, "SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1", f.params.SpaceID)
				if count != wantCount {
					t.Fatalf("movement count = %d, want %d", count, wantCount)
				}
				var debit, credit int64
				switch {
				case archiveFirst:
					debit = 10
				case operation == "record":
					debit = 20
				default:
					debit, credit = 10, 10
				}
				assertJournalBalance(t, dbgen.New(observer), f.params.SpaceID, f.destinationLedger, debit, credit)
			})
		}
	}
}

func waitForAccountBlock(ctx context.Context, observer *pgx.Conn, waitingPID, blockingPID uint32) error {
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		err := observer.QueryRow(deadline, "SELECT $2::int = ANY(pg_blocking_pids($1::int))", int64(waitingPID), int64(blockingPID)).Scan(&blocked)
		if err != nil {
			return err
		}
		if blocked {
			return nil
		}
		select {
		case <-deadline.Done():
			return errors.New("expected a database lock between the account operations")
		case <-tick.C:
		}
	}
}
