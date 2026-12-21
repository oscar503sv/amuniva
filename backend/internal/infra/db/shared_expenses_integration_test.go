//go:build integration

package db_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestSharedExpenseSnapshots(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(owner)
	payer := createTestUser(t, q).ID
	member := createTestUser(t, q).ID
	outsider := createTestUser(t, q).ID
	household := createTestHousehold(t, owner, payer)
	addTestMembership(t, q, household, payer, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, member, "HOUSEHOLD", "MEMBER")
	personal := createPersonalTestSpace(t, q, payer)
	addTestMembership(t, q, personal, payer, "PERSONAL", "OWNER")

	const insertExpense = `
		INSERT INTO amuniva.shared_expenses
		    (space_id, registered_by_user_id, payer_user_id, description, expense_date, total_minor, split_method, status)
		VALUES ($1, $2, $2, 'Compra compartida', CURRENT_DATE, 101, 'EQUAL', $3)
		RETURNING id`
	const insertAllocation = `
		INSERT INTO amuniva.shared_expense_allocations
		    (expense_id, space_id, user_id, member_order, split_parameter, amount_minor, status)
		VALUES ($1, $2, $3, $4, 0, $5, $6)`
	const insertPayment = `
		INSERT INTO amuniva.shared_expense_payments (expense_id, space_id, payer_user_id, amount_minor)
		VALUES ($1, $2, $3, $4)`

	requireSQLState(t, owner, insertExpense, fkViolation, personal, payer, "PENDING_PAYER")
	requireSQLState(t, owner, insertExpense, fkViolation, household, outsider, "PENDING_PAYER")

	for _, test := range []struct {
		name       string
		status     string
		payerPart  int64
		memberPart int64
		payment    bool
		expected   string
	}{
		{"confirmed", "CONFIRMED", 51, 50, true, ""},
		{"pending payer", "PENDING_PAYER", 51, 50, false, ""},
		{"allocations too low", "CONFIRMED", 51, 49, true, checkViolation},
		{"remainder assigned to wrong member", "CONFIRMED", 50, 51, true, checkViolation},
		{"confirmed without payment", "CONFIRMED", 51, 50, false, checkViolation},
		{"pending with payment", "PENDING_PAYER", 51, 50, true, checkViolation},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, err := owner.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(t.Context()) }()
			id := scalar[int64](t, tx, insertExpense, household, payer, test.status)
			payerStatus := "PENDING"
			if test.status == "CONFIRMED" {
				payerStatus = "PAYER"
			}
			mustExec(t, tx, insertAllocation, id, household, payer, 2, test.payerPart, payerStatus)

			savepoint, err := tx.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			requireSQLState(t, savepoint, insertAllocation, fkViolation, id, household, outsider, 1, test.memberPart, "PENDING")
			if err := savepoint.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}

			mustExec(t, tx, insertAllocation, id, household, member, 1, test.memberPart, "PENDING")
			if test.payment {
				mustExec(t, tx, insertPayment, id, household, payer, 101)
			}

			err = tx.Commit(t.Context())
			if test.expected != "" {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != test.expected {
					t.Fatalf("expected SQLSTATE %s, got %v", test.expected, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			requireSQLState(t, owner, `UPDATE amuniva.shared_expenses SET description = 'changed' WHERE id = $1`,
				"AM001", id)
			requireSQLState(t, owner, `UPDATE amuniva.shared_expense_allocations SET amount_minor = 0 WHERE expense_id = $1`,
				"AM001", id)
			requireSQLState(t, owner, insertAllocation, "AM002", id, household, member, 3, 0, "PENDING")

			if test.payment {
				requireSQLState(t, owner, `DELETE FROM amuniva.shared_expense_payments WHERE expense_id = $1`,
					"AM002", id)
				got := scalar[bool](t, owner, `
					SELECT p.amount_minor = e.total_minor
					    AND p.amount_minor = sum(a.amount_minor)
					FROM amuniva.shared_expenses AS e
					JOIN amuniva.shared_expense_payments AS p ON p.expense_id = e.id
					JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
					WHERE e.id = $1
					GROUP BY p.amount_minor, e.total_minor`, id)
				if !got {
					t.Fatal("allocated, total and paid must agree")
				}
			}
		})
	}
}

func TestSharedExpenseReplacementConstraints(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(owner)
	snapshots := func(count int) []int64 {
		user := createTestUser(t, q).ID
		home := createTestHousehold(t, owner, user)
		addTestMembership(t, q, home, user, "HOUSEHOLD", "ADMIN")
		var ids []int64
		for range count {
			ids = append(ids, scalar[int64](t, owner, `
   WITH created AS (
     INSERT INTO amuniva.shared_expenses (space_id, registered_by_user_id,payer_user_id,description,expense_date,total_minor,split_method)
     VALUES ($1,$2,$2,'Compra',CURRENT_DATE,100,'EQUAL') RETURNING id
   )
   INSERT INTO amuniva.shared_expense_allocations (expense_id,space_id,user_id,member_order,split_parameter,amount_minor)
   SELECT id,$1,$2,1,0,100 FROM created RETURNING expense_id`, home, user))
		}
		return ids
	}
	ids, foreign := snapshots(3), snapshots(1)
	const link = `INSERT INTO amuniva.shared_expense_replacements(original_id,replacement_id,space_id)
 SELECT id,$2,space_id FROM amuniva.shared_expenses WHERE id=$1`
	requireSQLState(t, runtime, link, "42501", ids[0], ids[1])
	requireSQLState(t, owner, link, "23514", ids[0], ids[0])
	requireSQLState(t, owner, link, "23514", ids[2], ids[0])
	requireSQLState(t, owner, link, fkViolation, ids[0], foreign[0])
	requireSQLState(t, owner, link, "", ids[0], ids[2])
	requireSQLState(t, owner, link, "23505", ids[0], ids[1])
	requireSQLState(t, owner, link, "23505", ids[1], ids[2])
	requireSQLState(t, owner, `DELETE FROM amuniva.shared_expense_replacements WHERE original_id=$1`, "AM002", ids[0])
}
