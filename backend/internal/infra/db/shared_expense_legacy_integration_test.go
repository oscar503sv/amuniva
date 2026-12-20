//go:build integration

package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestLegacyExternalSharedExpenseProjection(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	payer, member := createTestUser(t, q).ID, createTestUser(t, q).ID
	payerSpace, memberSpace := createPersonalTestSpace(t, q, payer), createPersonalTestSpace(t, q, member)
	addTestMembership(t, q, payerSpace, payer, "PERSONAL", "OWNER")
	addTestMembership(t, q, memberSpace, member, "PERSONAL", "OWNER")
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), memberSpace); err != nil {
		t.Fatal(err)
	}
	category := createMovementCategory(t, q, memberSpace, "EXPENSE", "Legacy")
	household := createTestHousehold(t, runtime, payer)
	addTestMembership(t, q, household, payer, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, member, "HOUSEHOLD", "MEMBER")

	tx, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	expense := scalar[int64](t, tx, `
		INSERT INTO amuniva.shared_expenses (space_id, registered_by_user_id, payer_user_id, description, expense_date, total_minor, split_method, status)
		VALUES ($1,$2,$2,'Legacy externo',DATE '2026-11-30',100,'EQUAL','CONFIRMED') RETURNING id`, household, payer)
	mustExec(t, tx, `INSERT INTO amuniva.shared_expense_allocations (expense_id, space_id, user_id, member_order, split_parameter, amount_minor, status)
		VALUES ($1,$2,$3,1,0,50,'PENDING'), ($1,$2,$4,2,0,50,'PAYER')`, expense, household, member, payer)
	mustExec(t, tx, `INSERT INTO amuniva.shared_expense_payments (expense_id, space_id, payer_user_id, amount_minor)
		VALUES ($1,$2,$3,100)`, expense, household, payer)
	id := scalar[pgtype.UUID](t, tx, "SELECT public_id FROM amuniva.shared_expenses WHERE id = $1", expense)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	command := func(actor pgtype.UUID, action string, categoryID pgtype.UUID) {
		t.Helper()
		if _, err := q.CommandSharedExpense(t.Context(), dbgen.CommandSharedExpenseParams{
			HouseholdID: household, ActorID: actor, ExpenseID: id, Action: action, CategoryID: categoryID,
		}); err != nil {
			t.Fatal(err)
		}
	}
	budget := func(space, actor pgtype.UUID) int64 {
		t.Helper()
		return scalar[int64](t, runtime, `SELECT coalesce(sum(amount_minor),0)::bigint
			FROM amuniva.get_shared_expense_budget_consumption($1,$2,DATE '2026-11-01',DATE '2026-12-01')`, space, actor)
	}
	history := func(space, actor pgtype.UUID) []dbgen.ReadSharedExpenseMovementsRow {
		t.Helper()
		rows, err := q.ReadSharedExpenseMovements(t.Context(), dbgen.ReadSharedExpenseMovementsParams{
			SpaceID: space, ActorID: actor, PageSize: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	status := func(want string) {
		t.Helper()
		if got := scalar[string](t, runtime, "SELECT status FROM amuniva.shared_expenses WHERE public_id = $1", id); got != want {
			t.Fatalf("status = %q, want %q", got, want)
		}
	}
	before := budget(memberSpace, member)
	command(member, "ACCEPT", category)
	if got := budget(memberSpace, member); got != before+50 {
		t.Fatalf("member budget = %d, want %d", got, before+50)
	}
	if budget(memberSpace, payer) != 0 || budget(payerSpace, member) != 0 {
		t.Fatal("cross-space budget unexpectedly contains the accepted share")
	}
	command(payer, "VOID", pgtype.UUID{})
	status("VOIDING")
	if got := budget(memberSpace, member); got != before+50 {
		t.Fatalf("pending void changed member budget: %d", got)
	}
	command(member, "CONFIRM_VOID", pgtype.UUID{})
	status("VOIDED")
	if got := budget(memberSpace, member); got != before {
		t.Fatalf("member budget after void = %d, want %d", got, before)
	}
	rows := history(memberSpace, member)
	if len(rows) != 2 || rows[0].Kind != "REVERSAL" || rows[1].Kind != "EXPENSE" ||
		rows[0].ReversalOf != rows[1].PublicID || rows[0].ExpenseID != id || rows[1].ExpenseID != id {
		t.Fatalf("unexpected member history: %+v", rows)
	}
	for _, pair := range [][2]pgtype.UUID{{payerSpace, payer}, {payerSpace, member}, {memberSpace, payer}} {
		if len(history(pair[0], pair[1])) != 0 || budget(pair[0], pair[1]) != 0 {
			t.Fatal("payer or cross-space projection unexpectedly contains consumption")
		}
	}
}
