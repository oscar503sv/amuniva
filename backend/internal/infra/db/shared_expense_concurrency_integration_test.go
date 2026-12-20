//go:build integration

package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestSharedExpenseCompetingCommands(t *testing.T) {
	for _, tc := range []struct {
		name             string
		initialPending   bool
		first            string
		second           string
		secondCode       string
		wantStatus       string
		wantPostingCount int64
	}{
		{"double acceptance", false, "ACCEPT", "ACCEPT", "AM133", "CONFIRMED", 1},
		{"accept then void", false, "ACCEPT", "VOID", "", "VOIDING", 1},
		{"void then accept", false, "VOID", "ACCEPT", "AM133", "VOIDED", 0},
		{"payer confirms before registrar voids", true, "CONFIRM_PAYER", "REGISTRAR_VOID", "AM133", "CONFIRMED", 0},
		{"registrar voids before payer confirms", true, "REGISTRAR_VOID", "CONFIRM_PAYER", "AM133", "VOIDED", 0},
		{"removal after acceptance blocks the void response", false, "ACCEPT", "REMOVE", "", "CONFIRMED", 1},
		{"removal blocks pending acceptance", false, "REMOVE", "ACCEPT", "AM130", "CONFIRMED", 0},
		{"concurrent payable provisioning", false, "ACCEPT", "ACCEPT_OTHER", "", "CONFIRMED", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime := connect(t, "DB_TEST_RUNTIME_URL")
			owner := connect(t, "DB_TEST_MIGRATE_URL")
			q := dbgen.New(runtime)
			// The payer always funds the expense from an own account (ADR-049 amendment).
			funding := createMovementFixture(t, runtime)
			payer := funding.params.ActorUserID
			addTestMembership(t, q, funding.params.SpaceID, payer, "PERSONAL", "OWNER")
			member := createTestUser(t, q).ID
			memberSpace := createPersonalTestSpace(t, q, member)
			addTestMembership(t, q, memberSpace, member, "PERSONAL", "OWNER")
			if err := q.ProvisionSystemLedgerAccounts(t.Context(), memberSpace); err != nil {
				t.Fatal(err)
			}
			category := createMovementCategory(t, q, memberSpace, "EXPENSE", "Compra compartida")
			household := createTestHousehold(t, runtime, payer)
			addTestMembership(t, q, household, payer, "HOUSEHOLD", "ADMIN")
			addTestMembership(t, q, household, member, "HOUSEHOLD", "MEMBER")

			register := func() pgtype.UUID {
				t.Helper()
				p := dbgen.CommandSharedExpenseParams{
					HouseholdID: household, ActorID: payer, PayerID: payer, Action: "REGISTER",
					AccountID:   funding.card,
					Description: pgtype.Text{String: "Concurrent expense", Valid: true},
					ExpenseDate: pgtype.Date{Time: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Valid: true},
					TotalMinor:  pgtype.Int8{Int64: 100, Valid: true},
					SplitMethod: pgtype.Text{String: "EQUAL", Valid: true},
					MemberIds:   []pgtype.UUID{member}, SplitParameters: []int64{0}, Allocations: []int64{100},
				}
				if tc.initialPending {
					p.ActorID, p.AccountID = member, pgtype.UUID{}
				}
				id, err := q.CommandSharedExpense(t.Context(), p)
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			expense := register()
			var other pgtype.UUID
			if tc.second == "ACCEPT_OTHER" {
				other = register()
			}

			attempt := func(ctx context.Context, db *dbgen.Queries, op string) error {
				p := dbgen.CommandSharedExpenseParams{HouseholdID: household, ActorID: payer, ExpenseID: expense, Action: op}
				switch op {
				case "ACCEPT", "ACCEPT_OTHER":
					p.ActorID, p.CategoryID, p.Action = member, category, "ACCEPT"
					if op == "ACCEPT_OTHER" {
						p.ExpenseID = other
					}
				case "CONFIRM_PAYER":
					p.AccountID = funding.card
				case "REGISTRAR_VOID":
					p.ActorID, p.Action = member, "VOID"
				case "REMOVE":
					if _, err := db.LockHousehold(ctx, household); err != nil {
						return err
					}
					return db.RemoveHouseholdMember(ctx, dbgen.RemoveHouseholdMemberParams{SpaceID: household, UserID: member})
				}
				_, err := db.CommandSharedExpense(ctx, p)
				return err
			}

			operation := tc.first
			results := runConcurrent(t, func(ctx context.Context, db *dbgen.Queries) error {
				current := operation
				operation = tc.second
				return attempt(ctx, db, current)
			})
			if tc.secondCode == "" {
				if results[1] != nil {
					t.Fatal(results[1])
				}
			} else {
				requireJournalState(t, results[1], tc.secondCode)
			}
			if status := scalar[string](t, runtime, `SELECT status FROM amuniva.shared_expenses WHERE public_id = $1`, expense); status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", status, tc.wantStatus)
			}
			if got := scalar[int64](t, owner, `
				SELECT count(*) FROM amuniva.shared_expense_postings AS p
				JOIN amuniva.shared_expenses AS e ON e.id = p.expense_id
				WHERE e.public_id = $1 AND p.personal_space_id = $2`, expense, memberSpace); got != tc.wantPostingCount {
				t.Fatalf("posting count = %d, want %d", got, tc.wantPostingCount)
			}
			if tc.second == "REMOVE" {
				if err := attempt(t.Context(), q, "VOID"); err != nil {
					t.Fatal(err)
				}
				_, err := q.CommandSharedExpense(t.Context(), dbgen.CommandSharedExpenseParams{
					HouseholdID: household, ActorID: member, ExpenseID: expense, Action: "CONFIRM_VOID",
				})
				requireJournalState(t, err, "AM130")
				if status := scalar[string](t, runtime, `SELECT status FROM amuniva.shared_expenses WHERE public_id = $1`, expense); status != "VOIDING" {
					t.Fatalf("status = %q, want VOIDING", status)
				}
			}
			if other.Valid {
				if got := scalar[int64](t, runtime, `
					SELECT count(*) FROM amuniva.ledger_accounts WHERE space_id = $1 AND counterparty_space_id = $2
					AND system_key = 'HOUSEHOLD_PAYABLE'`, memberSpace, household); got != 1 {
					t.Fatalf("created %d payable accounts, want 1", got)
				}
			}
		})
	}
}

func TestConcurrentSharedExpenseCardFunding(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	payer := createMovementFixture(t, runtime)
	actor := payer.params.ActorUserID
	addTestMembership(t, q, payer.params.SpaceID, actor, "PERSONAL", "OWNER")
	category := createMovementCategory(t, q, payer.params.SpaceID, "EXPENSE", "Consumo compartido")
	member := createTestUser(t, q).ID
	household := createTestHousehold(t, runtime, actor)
	addTestMembership(t, q, household, actor, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, member, "HOUSEHOLD", "MEMBER")

	for _, err := range runConcurrent(t, func(ctx context.Context, db *dbgen.Queries) error {
		_, err := db.CommandSharedExpense(ctx, dbgen.CommandSharedExpenseParams{
			HouseholdID: household, ActorID: actor, PayerID: actor, Action: "REGISTER", AccountID: payer.card,
			CategoryID:  category,
			Description: pgtype.Text{String: "Tarjeta", Valid: true}, ExpenseDate: payer.params.EffectiveDate,
			TotalMinor: pgtype.Int8{Int64: 100, Valid: true}, SplitMethod: pgtype.Text{String: "EQUAL", Valid: true},
			MemberIds: []pgtype.UUID{actor, member}, SplitParameters: []int64{0, 0}, Allocations: []int64{50, 50},
		})
		return err
	}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	receivable := scalar[int64](t, runtime, `
		SELECT id FROM amuniva.ledger_accounts WHERE space_id = $1 AND counterparty_space_id = $2 AND system_key = 'HOUSEHOLD_RECEIVABLE'`,
		payer.params.SpaceID, household)
	assertJournalBalance(t, q, payer.params.SpaceID, payer.cardLedger, 0, 200)
	assertJournalBalance(t, q, payer.params.SpaceID, payer.expenseLedger, 100, 0)
	assertJournalBalance(t, q, payer.params.SpaceID, receivable, 100, 0)
	assertJournalConsistency(t, q, payer.params.SpaceID)
}

// ADR-049 amendment: the facade itself rejects a payer without an own funding
// account, so no caller can reintroduce an external payment.
func TestSharedExpenseRequiresFundingAccountForThePayer(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(runtime)
	funding := createMovementFixture(t, runtime)
	payer := funding.params.ActorUserID
	addTestMembership(t, q, funding.params.SpaceID, payer, "PERSONAL", "OWNER")
	category := createMovementCategory(t, q, funding.params.SpaceID, "EXPENSE", "Compra")
	member := createTestUser(t, q).ID
	household := createTestHousehold(t, runtime, payer)
	addTestMembership(t, q, household, payer, "HOUSEHOLD", "ADMIN")
	addTestMembership(t, q, household, member, "HOUSEHOLD", "MEMBER")

	register := func(actor pgtype.UUID, account pgtype.UUID) (pgtype.UUID, error) {
		return q.CommandSharedExpense(t.Context(), dbgen.CommandSharedExpenseParams{
			HouseholdID: household, ActorID: actor, PayerID: payer, Action: "REGISTER", AccountID: account,
			Description: pgtype.Text{String: "Sin cuenta", Valid: true},
			ExpenseDate: pgtype.Date{Time: time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), Valid: true},
			TotalMinor:  pgtype.Int8{Int64: 100, Valid: true}, SplitMethod: pgtype.Text{String: "EQUAL", Valid: true},
			MemberIds: []pgtype.UUID{payer, member}, SplitParameters: []int64{0, 0}, Allocations: []int64{50, 50},
		})
	}
	// The payer registering without an account is refused and leaves no expense.
	_, err := register(payer, pgtype.UUID{})
	requireJournalState(t, err, "AM135")
	if got := scalar[int64](t, runtime, `SELECT count(*) FROM amuniva.shared_expenses WHERE space_id = $1`, household); got != 0 {
		t.Fatalf("a refused registration left %d expenses", got)
	}
	// A third party registers on behalf of the payer, who then cannot confirm
	// without an account either, and the expense stays pending.
	expense, err := register(member, pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	confirm := dbgen.CommandSharedExpenseParams{HouseholdID: household, ActorID: payer, ExpenseID: expense, Action: "CONFIRM_PAYER"}
	_, err = q.CommandSharedExpense(t.Context(), confirm)
	requireJournalState(t, err, "AM135")
	if status := scalar[string](t, runtime, `SELECT status FROM amuniva.shared_expenses WHERE public_id = $1`, expense); status != "PENDING_PAYER" {
		t.Fatalf("status = %q after a refused confirmation", status)
	}
	confirm.AccountID, confirm.CategoryID = funding.card, category
	if _, err = q.CommandSharedExpense(t.Context(), confirm); err != nil {
		t.Fatal(err)
	}
}
