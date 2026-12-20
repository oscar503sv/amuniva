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
		SELECT amuniva.command_shared_expense($1, $2, NULL, 'REGISTER', $3, $4,
		    $2, 'Compra', CURRENT_DATE, 100, 'EQUAL', ARRAY[$2, $5]::uuid[],
		    ARRAY[0, 0]::bigint[], ARRAY[50, 50]::bigint[])`
	requireSQLState(t, runtime, register, "AM113", household, payerID, member.params.PrimaryAccountID, payerCategory, memberID)

	expense := scalar[pgtype.UUID](t, runtime, register, household, payerID, payer.params.PrimaryAccountID, payerCategory, memberID)
	const command = `
		SELECT amuniva.command_shared_expense($1, $2, $3, $4, NULL, $5,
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

func TestSharedExpenseCommandsPayerWithoutOwnShareAndDispute(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	// The payer funds the expense from an own account even with no personal share.
	funding := createMovementFixture(t, runtime)
	payer := funding.params.ActorUserID
	addTestMembership(t, q, funding.params.SpaceID, payer, "PERSONAL", "OWNER")
	member := createTestUser(t, q).ID
	other := createTestUser(t, q).ID
	household := createTestHousehold(t, runtime, member)
	addTestMembership(t, q, household, member, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, payer, "HOUSEHOLD", "MEMBER")
	addTestMembership(t, q, household, other, "HOUSEHOLD", "MEMBER")

	const register = `
		SELECT amuniva.command_shared_expense($1, $2, NULL, 'REGISTER', NULL, NULL,
		    $3, 'Compra sin parte del pagador', CURRENT_DATE, 1, 'EQUAL', ARRAY[$2, $4]::uuid[],
		    ARRAY[0, 0]::bigint[], ARRAY[1, 0]::bigint[])`
	const command = `
		SELECT amuniva.command_shared_expense($1, $2, $3, $4, $5, NULL,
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
	requireSQLState(t, runtime, command, "AM133", household, member, rejected, "CONFIRM_PAYER", funding.card)
	scalar[pgtype.UUID](t, runtime, command, household, payer, rejected, "REJECT_PAYER", nil)
	checkStatus(rejected, "REJECTED")

	expense := scalar[pgtype.UUID](t, runtime, register, household, member, payer, other)
	scalar[pgtype.UUID](t, runtime, command, household, payer, expense, "CONFIRM_PAYER", funding.card)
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

	// Only the payer posted anything: neither the rejected nor the pending expense,
	// nor the participants who never accepted, left private entries.
	if count := scalar[int64](t, owner, `
		SELECT count(*) FROM amuniva.shared_expense_postings WHERE household_id = $1 AND actor_user_id <> $2`, household, payer); count != 0 {
		t.Fatalf("participant postings for rejected and disputed commands = %d", count)
	}
	if count := scalar[int64](t, owner, `
		SELECT count(*) FROM amuniva.shared_expense_postings WHERE household_id = $1 AND actor_user_id = $2`, household, payer); count != 1 {
		t.Fatalf("payer postings = %d, want the one funded confirmation", count)
	}
}

func TestSharedExpenseInvalidTransitionMatrix(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	funding := createMovementFixture(t, runtime)
	payer := funding.params.ActorUserID
	addTestMembership(t, q, funding.params.SpaceID, payer, "PERSONAL", "OWNER")
	registrar := createTestUser(t, q).ID
	participant := createTestUser(t, q).ID
	outsider := createTestUser(t, q).ID
	home := createTestHousehold(t, runtime, registrar)
	addTestMembership(t, q, home, registrar, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, home, payer, "HOUSEHOLD", "MEMBER")
	addTestMembership(t, q, home, participant, "HOUSEHOLD", "MEMBER")
	space := createPersonalTestSpace(t, q, participant)
	addTestMembership(t, q, space, participant, "PERSONAL", "OWNER")
	if err := q.ProvisionSystemLedgerAccounts(t.Context(), space); err != nil {
		t.Fatal(err)
	}
	category := createMovementCategory(t, q, space, "EXPENSE", "Compartido")

	const register = `
		SELECT amuniva.command_shared_expense($1, $2, NULL, 'REGISTER', NULL, NULL,
		  $3, 'Compra', DATE '2026-11-30', 100, 'EQUAL', ARRAY[$4]::uuid[], ARRAY[0]::bigint[], ARRAY[100]::bigint[])`
	const execute = `
		SELECT amuniva.command_shared_expense($1, $2, $3, $4, $5, $6,
		  NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)`
	const snapshot = `
		SELECT jsonb_build_object(
		  'status', e.status,
		  'allocations', (SELECT jsonb_agg(to_jsonb(a) ORDER BY a.member_order)
		       FROM amuniva.shared_expense_allocations a WHERE a.expense_id = e.id),
		  'payments', (SELECT jsonb_agg(to_jsonb(p)) FROM amuniva.shared_expense_payments p WHERE p.expense_id = e.id),
		  'events', (SELECT count(*) FROM amuniva.shared_expense_events h WHERE h.expense_id = e.id),
		  'postings', (SELECT count(*) FROM amuniva.shared_expense_postings j WHERE j.expense_id = e.id)
		)::text FROM amuniva.shared_expenses e WHERE e.public_id = $1`

	for _, tc := range []struct {
		state, action string
		actor         pgtype.UUID
		code          string
	}{
		{"PENDING_PAYER", "CONFIRM_PAYER", registrar, "AM133"},
		{"PENDING_PAYER", "CONFIRM_PAYER", payer, "AM135"},
		{"PENDING_PAYER", "ACCEPT", participant, "AM133"},
		{"PENDING_PAYER", "VOID", outsider, "AM130"},
		{"REJECTED", "CONFIRM_PAYER", payer, "AM133"},
		{"CONFIRMED", "REJECT_PAYER", payer, "AM133"},
		{"CONFIRMED", "VOID", registrar, "AM133"},
		{"DISPUTED", "ACCEPT", participant, "AM133"},
		{"VOIDING", "CONFIRM_VOID", registrar, "AM130"},
		{"VOIDING", "VOID", payer, "AM133"},
		{"VOIDED", "CONFIRM_VOID", participant, "AM133"},
	} {
		t.Run(tc.state+"/"+tc.action+"/"+tc.code, func(t *testing.T) {
			id := scalar[pgtype.UUID](t, runtime, register, home, registrar, payer, participant)
			apply := func(actor pgtype.UUID, action string, account, categoryID any) {
				t.Helper()
				scalar[pgtype.UUID](t, runtime, execute, home, actor, id, action, account, categoryID)
			}
			switch tc.state {
			case "REJECTED":
				apply(payer, "REJECT_PAYER", nil, nil)
			case "CONFIRMED", "DISPUTED", "VOIDING", "VOIDED":
				apply(payer, "CONFIRM_PAYER", funding.card, nil)
				switch tc.state {
				case "DISPUTED":
					apply(participant, "REJECT", nil, nil)
				case "VOIDING", "VOIDED":
					apply(participant, "ACCEPT", nil, category)
					apply(payer, "VOID", nil, nil)
					if tc.state == "VOIDED" {
						apply(participant, "CONFIRM_VOID", nil, nil)
					}
				}
			}
			before := scalar[string](t, owner, snapshot, id)
			requireSQLState(t, runtime, execute, tc.code, home, tc.actor, id, tc.action, nil, nil)
			if after := scalar[string](t, owner, snapshot, id); after != before {
				t.Fatal("invalid command changed the expense snapshot")
			}
		})
	}
	requireSQLState(t, runtime, `SELECT amuniva.put_household_split_rule($1, $2, 'EQUAL', '{}'::uuid[], '{}'::integer[])`,
		"AM134", home, participant)
}
