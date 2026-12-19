//go:build integration

package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestSharedExpenseCommandsPostAndReverseInEachPersonalSpace(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	payer := createMovementFixture(t, runtime)
	member := createMovementFixture(t, runtime)
	payerID, memberID := payer.params.ActorUserID, member.params.ActorUserID
	addTestMembership(t, q, payer.params.SpaceID, payerID, "PERSONAL", "OWNER")
	addTestMembership(t, q, member.params.SpaceID, memberID, "PERSONAL", "OWNER")
	household := createTestHousehold(t, runtime, payerID)
	addTestMembership(t, q, household, payerID, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, memberID, "HOUSEHOLD", "MEMBER")
	payerCategory := createMovementCategory(t, q, payer.params.SpaceID, "EXPENSE", "Compra compartida")
	memberCategory := createMovementCategory(t, q, member.params.SpaceID, "EXPENSE", "Mi parte")

	const register = `
		SELECT amuniva.command_shared_expense($1, $2, NULL, 'REGISTER', $3, $4, false,
		    $2, 'Compra', CURRENT_DATE, 100, 'EQUAL', ARRAY[$2, $5]::uuid[],
		    ARRAY[0, 0]::bigint[], ARRAY[50, 50]::bigint[])`
	requireSQLState(t, runtime, register, "AM113", household, payerID, member.params.PrimaryAccountID, payerCategory, memberID)

	expense := scalar[pgtype.UUID](t, runtime, register, household, payerID, payer.params.PrimaryAccountID, payerCategory, memberID)
	const command = `
		SELECT amuniva.command_shared_expense($1, $2, $3, $4, NULL, $5, NULL,
		    NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)`
	requireSQLState(t, runtime, command, "AM114", household, memberID, expense, "ACCEPT", payerCategory)
	scalar[pgtype.UUID](t, runtime, command, household, memberID, expense, "ACCEPT", memberCategory)
	requireSQLState(t, runtime, command, "AM133", household, memberID, expense, "ACCEPT", memberCategory)

	const postingFacts = `
		SELECT array_agg(a.class || ':' || coalesce(a.system_key, a.name) || ':' || d.debit_minor || ':' || d.credit_minor ORDER BY a.class, a.system_key)
		FROM amuniva.shared_expenses e
		JOIN amuniva.shared_expense_postings p ON p.expense_id = e.id
		JOIN amuniva.journal_postings d ON d.journal_entry_id = p.journal_entry_id
		JOIN amuniva.ledger_accounts a ON a.id = d.ledger_account_id
		WHERE e.public_id = $1 AND p.actor_user_id = $2 AND d.space_id = $3`
	for _, check := range []struct {
		actor, space pgtype.UUID
		expected     []string
	}{
		{payerID, payer.params.SpaceID, []string{"ASSET:HOUSEHOLD_RECEIVABLE:50:0", "ASSET:Cuenta de prueba:0:100", "EXPENSE:EXPENSE:50:0"}},
		{memberID, member.params.SpaceID, []string{"EXPENSE:EXPENSE:50:0", "LIABILITY:HOUSEHOLD_PAYABLE:0:50"}},
	} {
		got := scalar[[]string](t, owner, postingFacts, expense, check.actor, check.space)
		if len(got) != len(check.expected) {
			t.Fatalf("incorrect number of postings: %v", got)
		}
		for index, want := range check.expected {
			if got[index] != want {
				t.Fatalf("posting %d: got %q, want %q", index, got[index], want)
			}
		}
	}

	const findOriginal = `
		SELECT j.public_id FROM amuniva.shared_expense_postings p
		JOIN amuniva.shared_expenses e ON e.id = p.expense_id
		JOIN amuniva.journal_entries j ON j.id = p.journal_entry_id
		WHERE e.public_id = $1 AND p.actor_user_id = $2`
	original := scalar[pgtype.UUID](t, owner, findOriginal, expense, payerID)
	requireSQLState(t, owner, "SELECT amuniva.reverse_journal_entry($1, $2, $3, CURRENT_DATE)", "AM131",
		payer.params.SpaceID, original, payerID)

	scalar[pgtype.UUID](t, runtime, command, household, payerID, expense, "VOID", nil)
	if status := scalar[string](t, runtime, "SELECT status FROM amuniva.shared_expenses WHERE public_id = $1", expense); status != "VOIDING" {
		t.Fatalf("expense status = %q", status)
	}
	scalar[pgtype.UUID](t, runtime, command, household, memberID, expense, "CONFIRM_VOID", nil)
	if status := scalar[string](t, runtime, "SELECT status FROM amuniva.shared_expenses WHERE public_id = $1", expense); status != "VOIDED" {
		t.Fatalf("expense status = %q", status)
	}
	if count := scalar[int64](t, owner, `
		SELECT count(*) FROM amuniva.journal_entries r
		JOIN amuniva.shared_expense_postings p ON p.journal_entry_id = r.reversal_of_id
		JOIN amuniva.shared_expenses e ON e.id = p.expense_id
		WHERE e.public_id = $1 AND r.space_id = p.personal_space_id AND r.created_by_user_id = p.actor_user_id`, expense); count != 2 {
		t.Fatalf("personal reversals = %d, want 2", count)
	}
}

func TestSharedExpenseCommandsExternalPayerAndDispute(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	payer := createTestUser(t, q).ID
	member := createTestUser(t, q).ID
	other := createTestUser(t, q).ID
	household := createTestHousehold(t, runtime, member)
	addTestMembership(t, q, household, member, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, payer, "HOUSEHOLD", "MEMBER")
	addTestMembership(t, q, household, other, "HOUSEHOLD", "MEMBER")

	const register = `
		SELECT amuniva.command_shared_expense($1, $2, NULL, 'REGISTER', NULL, NULL, NULL,
		    $3, 'Compra externa', CURRENT_DATE, 1, 'EQUAL', ARRAY[$2, $4]::uuid[],
		    ARRAY[0, 0]::bigint[], ARRAY[1, 0]::bigint[])`
	const command = `
		SELECT amuniva.command_shared_expense($1, $2, $3, $4, NULL, NULL, $5,
		    NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)`
	checkStatus := func(id pgtype.UUID, want string) {
		t.Helper()
		got := scalar[string](t, runtime, "SELECT status FROM amuniva.shared_expenses WHERE public_id = $1", id)
		if got != want {
			t.Fatalf("expense status = %q, want %q", got, want)
		}
	}

	rejected := scalar[pgtype.UUID](t, runtime, register, household, member, payer, other)
	requireSQLState(t, runtime, command, "AM133", household, member, rejected, "REJECT", nil)
	requireSQLState(t, runtime, command, "AM133", household, member, rejected, "CONFIRM_PAYER", true)
	scalar[pgtype.UUID](t, runtime, command, household, payer, rejected, "REJECT_PAYER", nil)
	checkStatus(rejected, "REJECTED")

	expense := scalar[pgtype.UUID](t, runtime, register, household, member, payer, other)
	scalar[pgtype.UUID](t, runtime, command, household, payer, expense, "CONFIRM_PAYER", true)
	checkStatus(expense, "CONFIRMED")
	if status := scalar[string](t, runtime, `
		SELECT a.status FROM amuniva.shared_expenses AS e
		JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
		WHERE e.public_id = $1 AND a.user_id = $2`, expense, other); status != "ACCEPTED" {
		t.Fatalf("zero allocation status = %q", status)
	}
	scalar[pgtype.UUID](t, runtime, command, household, member, expense, "REJECT", nil)
	checkStatus(expense, "DISPUTED")
	requireSQLState(t, runtime, command, "AM133", household, member, expense, "VOID", nil)
	scalar[pgtype.UUID](t, runtime, command, household, payer, expense, "VOID", nil)
	checkStatus(expense, "VOIDED")

	pending := scalar[pgtype.UUID](t, runtime, register, household, member, payer, other)
	scalar[pgtype.UUID](t, runtime, command, household, member, pending, "VOID", nil)
	checkStatus(pending, "VOIDED")

	if count := scalar[int64](t, owner, `
		SELECT count(*) FROM amuniva.shared_expense_postings WHERE household_id = $1`, household); count != 0 {
		t.Fatalf("private postings for external and rejected commands = %d", count)
	}
}
