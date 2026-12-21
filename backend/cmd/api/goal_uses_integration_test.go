//go:build integration

package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type goalUseFixture struct {
	budgetFixture
	user                    budgetUser
	path, account, category string
}

func newGoalUseFixture(t *testing.T, kind string) goalUseFixture {
	t.Helper()
	f := newBudgetFixture(t)
	u := f.register()
	account := f.account(u, kind, "20")
	_, path := createTestGoal(t, f, u, "goal", `{"name":"Trip","target":"10"}`)
	g := goalUseFixture{budgetFixture: f, user: u, path: path, account: account, category: f.category(u, "EXPENSE", 0)}
	f.check(g.contribute("seed", "CONTRIBUTION", "10"), 201, "")
	return g
}

func (g goalUseFixture) useBody(account, amount string) string {
	return fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"amount":%q,"effectiveDate":"2026-11-30","description":"Private ticket"}`, account, g.category, amount)
}

func (g goalUseFixture) use(key, amount string) *httptest.ResponseRecorder {
	return g.send("POST", g.path+"/uses", g.user.token, key, g.useBody(g.account, amount))
}

func (g goalUseFixture) contribute(key, kind, amount string) *httptest.ResponseRecorder {
	return g.send("POST", g.path+"/contributions", g.user.token, key, goalContributionBody(g.account, kind, amount))
}

func (g goalUseFixture) goal() planning.Goal {
	w := g.send("GET", g.path, g.user.token, "", "")
	g.check(w, 200, "")
	return decodeBudgetFixture[planning.Goal](g.t, w)
}

func (g goalUseFixture) history() []planning.GoalContribution {
	w := g.send("GET", g.path+"/contributions", g.user.token, "", "")
	g.check(w, 200, "")
	return decodeBudgetFixture[planning.GoalContributionPage](g.t, w).Contributions
}

func (g goalUseFixture) accountPath() string {
	return g.user.path() + "/accounts/" + g.account
}

func (g goalUseFixture) balance() string {
	w := g.send("GET", g.accountPath(), g.user.token, "", "")
	g.check(w, 200, "")
	return decodeBudgetFixture[struct{ Balance string }](g.t, w).Balance
}

func (g goalUseFixture) reverse(key, movement string) *httptest.ResponseRecorder {
	return g.send("POST", g.user.path()+"/transactions/"+movement+"/reversal", g.user.token, key, "")
}

func (g goalUseFixture) assertBalanced() {
	g.t.Helper()
	var unbalanced bool
	err := g.owner.QueryRow(g.t.Context(), `
		SELECT EXISTS (
			SELECT 1 FROM amuniva.journal_postings
			WHERE space_id = $1 GROUP BY journal_entry_id
			HAVING sum(debit_minor) <> sum(credit_minor)
		)`, g.user.space).Scan(&unbalanced)
	if err != nil || unbalanced {
		g.t.Fatalf("unbalanced ledger: %v, %v", unbalanced, err)
	}
}

func assertUseGoal(t *testing.T, goal planning.Goal, progress, used, earmark string) {
	t.Helper()
	if goal.Progress != progress || goal.Used != used || goal.Achieved != (progress == "10.00") {
		t.Fatalf("goal progress = %s, used = %s, achieved = %t", goal.Progress, goal.Used, goal.Achieved)
	}
	if earmark == "" && len(goal.Earmarks) == 0 {
		return
	}
	if len(goal.Earmarks) != 1 || goal.Earmarks[0].Amount != earmark {
		t.Fatalf("earmarks = %+v, want %q", goal.Earmarks, earmark)
	}
}

func TestGoalUseExpense(t *testing.T) {
	cases := []struct {
		name, amount, spent, used, earmark, balance string
	}{
		{"partial", "4", "4.00", "4.00", "6.00", "16.00"},
		{"entire", "10", "10.00", "10.00", "", "10.00"},
		{"top-up", "14", "14.00", "10.00", "", "6.00"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newGoalUseFixture(t, "CASH")
			budget := g.create(g.user, "budget", `{"period":"2026-11","totalLimit":"30"}`)
			g.check(g.send("PUT", g.user.path()+"/budgets/"+budget.ID+"/allocations/"+g.category,
				g.user.token, "", `{"amount":"30"}`), 204, "")
			first := g.use("use", tc.amount)
			g.check(first, 201, "")
			result := decodeBudgetFixture[planning.GoalUseResult](t, first)
			movement := result.Movement
			location := g.user.path() + "/transactions/" + movement.ID
			if movement.Type != "EXPENSE" || movement.Amount != tc.spent || movement.AccountID != g.account ||
				movement.CategoryID == nil || *movement.CategoryID != g.category || first.Header().Get("Location") != location {
				t.Fatal("unexpected expense or location")
			}
			assertUseGoal(t, result.Goal, "10.00", tc.used, tc.earmark)
			assertUseGoal(t, g.goal(), "10.00", tc.used, tc.earmark)
			if balance := g.balance(); balance != tc.balance {
				t.Fatalf("balance = %s, want %s", balance, tc.balance)
			}
			if detail := g.detail(g.user, budget.ID); detail.Totals.Spent != tc.spent || detail.Allocations[0].Spent != tc.spent {
				t.Fatal("goal use did not count as category spending")
			}
			activity := g.send("GET", g.user.path()+"/transactions?type=EXPENSE", g.user.token, "", "")
			g.check(activity, 200, "")
			if !strings.Contains(activity.Body.String(), movement.ID) {
				t.Fatal("expense missing from activity")
			}
			history := g.history()
			if len(history) != 2 || history[0].Kind != "USE" || history[0].Amount != tc.used ||
				history[0].MovementID == nil || *history[0].MovementID != movement.ID || history[0].Note != nil {
				t.Fatal("goal history did not link the released amount")
			}
			detail := g.send("GET", location, g.user.token, "", "")
			g.check(detail, 200, "")
			preview := decodeBudgetFixture[transactions.Movement](t, detail).GoalUse
			if preview == nil || preview.Amount != tc.used || preview.GoalName != "Trip" ||
				preview.AccountName != "CASH" || preview.GoalArchived || preview.AccountArchived {
				t.Fatalf("unexpected goal reversal preview: %+v", preview)
			}
			g.check(g.send("POST", g.path+"/contributions/"+history[0].ID+"/void", g.user.token, "", ""), 409, "GOAL_USE_REVERSAL_REQUIRED")
			g.check(g.use("use", "1"), 409, "IDEMPOTENCY_KEY_REUSED")
			g.check(g.send("PATCH", location, g.user.token, "", `{"description":"Updated ticket"}`), 200, "")
			g.check(g.send("PATCH", g.path, g.user.token, "", `{"name":"Updated trip"}`), 200, "")
			reversal := g.reverse("reverse", movement.ID)
			g.check(reversal, 201, "")
			if again := g.reverse("reverse", movement.ID); again.Body.String() != reversal.Body.String() {
				t.Fatal("reversal replay changed the response")
			}
			g.check(g.reverse("other-reversal", movement.ID), 409, "ALREADY_REVERSED")
			g.check(g.send("POST", g.accountPath()+"/opening-balance-correction", g.user.token,
				"correct-after-use", `{"openingBalance":"25"}`), 409, "OPENING_BALANCE_NOT_EDITABLE")
			assertUseGoal(t, g.goal(), "10.00", "0.00", "10.00")
			if g.history()[0].VoidedAt == nil || g.balance() != "20.00" ||
				g.detail(g.user, budget.ID).Totals.Spent != "0.00" {
				t.Fatal("reversal did not restore account, budget and history")
			}
			replay := g.use("use", tc.amount)
			g.check(replay, 201, "")
			if replay.Body.String() != first.Body.String() || replay.Header().Get("Location") != location {
				t.Fatal("use replay changed after unrelated edits or reversal")
			}
			g.check(g.contribute("withdraw", "WITHDRAWAL", "2"), 201, "")
			assertUseGoal(t, g.goal(), "8.00", "0.00", "8.00")
			g.assertBalanced()
		})
	}
}

func TestGoalUseFailuresAreAtomic(t *testing.T) {
	t.Run("cash and invalid input", func(t *testing.T) {
		g := newGoalUseFixture(t, "CASH")
		g.check(g.use("too-much", "21"), 422, "INSUFFICIENT_CASH")
		empty := g.send("POST", g.path+"/uses", g.user.token, "future",
			strings.Replace(g.useBody(g.account, "4"), "2026-11-30", "2026-12-01", 1))
		g.check(empty, 400, "VALIDATION_FAILED")
		g.exec("UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1", g.category)
		g.check(g.use("inactive-category", "4"), 400, "VALIDATION_FAILED")
		assertUseGoal(t, g.goal(), "10.00", "0.00", "10.00")
		if g.balance() != "20.00" || len(g.history()) != 1 {
			t.Fatal("failed use mutated the account or goal")
		}
		g.assertBalanced()
	})
	t.Run("free funds exclude other goals", func(t *testing.T) {
		g := newGoalUseFixture(t, "BANK")
		_, other := createTestGoal(t, g.budgetFixture, g.user, "other-goal", `{"name":"Other","target":"8"}`)
		g.check(g.send("POST", other+"/contributions", g.user.token, "other-seed", goalContributionBody(g.account, "CONTRIBUTION", "8")), 201, "")
		g.check(g.use("top-up", "12.01"), 422, "INSUFFICIENT_AVAILABLE")
		assertUseGoal(t, g.goal(), "10.00", "0.00", "10.00")
		if g.balance() != "20.00" || len(g.history()) != 1 {
			t.Fatal("failed top-up mutated the account or goal")
		}
		g.check(g.use("top-up", "12"), 201, "")
		g.check(g.use("spent-all", "1"), 422, "NO_EARMARK")
		g.assertBalanced()
	})
	t.Run("reversal state and funds", func(t *testing.T) {
		g := newGoalUseFixture(t, "BANK")
		used := g.use("use", "10")
		g.check(used, 201, "")
		movement := decodeBudgetFixture[planning.GoalUseResult](t, used).Movement
		g.check(g.send("PATCH", g.path, g.user.token, "", `{"status":"ARCHIVED"}`), 200, "")
		g.check(g.reverse("reverse", movement.ID), 409, "GOAL_STATE_CONFLICT")
		g.check(g.send("PATCH", g.path, g.user.token, "", `{"status":"ACTIVE"}`), 200, "")
		g.check(g.send("POST", g.accountPath()+"/archive", g.user.token, "", ""), 200, "")
		g.check(g.reverse("reverse", movement.ID), 409, "ACCOUNT_ARCHIVED")
		g.check(g.send("POST", g.accountPath()+"/reactivate", g.user.token, "", ""), 200, "")
		g.movement(g.user, "overspend", "EXPENSE", g.account, "", g.category, "15", "2026-11-30")
		g.check(g.reverse("reverse", movement.ID), 422, "INSUFFICIENT_AVAILABLE")
		path := g.user.path() + "/transactions/" + movement.ID
		response := g.send("GET", path, g.user.token, "", "")
		g.check(response, 200, "")
		if decodeBudgetFixture[transactions.Movement](t, response).ReversedBy != nil ||
			g.history()[0].VoidedAt != nil || g.balance() != "-5.00" {
			t.Fatal("failed reversal modified movement, balance or use")
		}
		assertUseGoal(t, g.goal(), "10.00", "10.00", "")
		g.movement(g.user, "income", "INCOME", g.account, "", "", "5", "2026-11-30")
		g.check(g.reverse("reverse", movement.ID), 201, "")
		assertUseGoal(t, g.goal(), "10.00", "0.00", "10.00")
		g.assertBalanced()
	})
}

func TestGoalUsePersonalScopeAndDatabaseGuards(t *testing.T) {
	g := newGoalUseFixture(t, "BANK")
	other := g.register()
	otherAccount := g.budgetFixture.account(other, "BANK", "20")
	var household string
	if err := g.owner.QueryRow(t.Context(), `INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Test household') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	g.exec("INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", household, g.user.user)
	g.exec(`INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN')`, household, g.user.user)
	goalPath := strings.TrimPrefix(g.path, g.user.path()) + "/uses"
	for _, attempt := range []struct{ path, token, account string }{
		{g.path + "/uses", other.token, g.account},
		{other.path() + goalPath, other.token, otherAccount},
		{"/api/v1/spaces/" + household + goalPath, g.user.token, g.account},
		{g.path + "/uses", g.user.token, household},
		{g.path + "/uses", g.user.token, otherAccount},
	} {
		g.check(g.send("POST", attempt.path, attempt.token, "cross", g.useBody(attempt.account, "1")), 404, "NOT_FOUND")
	}

	foreignCategory := g.category
	g.category = g.budgetFixture.category(other, "EXPENSE", 0)
	g.check(g.use("foreign-category", "1"), 404, "NOT_FOUND")
	g.category = foreignCategory
	w := g.use("use", "10")
	g.check(w, 201, "")
	movement := decodeBudgetFixture[planning.GoalUseResult](t, w).Movement
	contribution := g.history()[0]
	for _, statement := range []struct {
		sql  string
		args []any
		code string
	}{
		{`SELECT * FROM amuniva.reverse_financial_transaction_core($1,$2,$3,current_date)`,
			[]any{g.user.space, movement.ID, g.user.user}, "42501"},
		{`UPDATE amuniva.goal_contributions SET voided_at = now(), voided_by = $1 WHERE public_id = $2`,
			[]any{g.user.user, contribution.ID}, "AM173"},
	} {
		_, err := g.runtime.Exec(t.Context(), statement.sql, statement.args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != statement.code {
			t.Fatalf("expected guard %s, got %v", statement.code, err)
		}
	}
	if _, err := g.runtime.Exec(t.Context(), `SELECT * FROM amuniva.reverse_financial_transaction($1,$2,$3,current_date)`,
		g.user.space, movement.ID, g.user.user); err != nil {
		t.Fatal(err)
	}
	assertUseGoal(t, g.goal(), "10.00", "0.00", "10.00")
	g.assertBalanced()
}

func TestGoalUseConcurrentCommands(t *testing.T) {
	for _, competing := range []string{"use", "partial-uses", "withdraw", "archive-account", "archive-goal"} {
		t.Run(competing, func(t *testing.T) {
			g := newGoalUseFixture(t, "BANK")
			var first, second *httptest.ResponseRecorder
			amount := "10"
			if competing == "partial-uses" {
				amount = "6"
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Go(func() {
				<-start
				first = g.use("first", amount)
			})
			wg.Go(func() {
				<-start
				switch competing {
				case "use", "partial-uses":
					second = g.use("second", amount)
				case "withdraw":
					second = g.contribute("second", "WITHDRAWAL", "10")
				case "archive-account":
					second = g.send("POST", g.accountPath()+"/archive", g.user.token, "", "")
				case "archive-goal":
					second = g.send("PATCH", g.path, g.user.token, "", `{"status":"ARCHIVED"}`)
				}
			})
			close(start)
			wg.Wait()
			switch competing {
			case "use":
				if first.Code != 201 {
					first, second = second, first
				}
				g.check(first, 201, "")
				g.check(second, 422, "NO_EARMARK")
				assertUseGoal(t, g.goal(), "10.00", "10.00", "")
			case "partial-uses":
				g.check(first, 201, "")
				g.check(second, 201, "")
				assertUseGoal(t, g.goal(), "10.00", "10.00", "")
				if len(g.history()) != 3 || g.balance() != "8.00" {
					t.Fatal("partial uses did not post exactly two expenses")
				}
				g.assertBalanced()
				return
			case "withdraw":
				if first.Code == 201 {
					g.check(second, 422, "INSUFFICIENT_EARMARK")
					assertUseGoal(t, g.goal(), "10.00", "10.00", "")
				} else {
					g.check(first, 422, "NO_EARMARK")
					g.check(second, 201, "")
					assertUseGoal(t, g.goal(), "0.00", "0.00", "")
				}
			case "archive-account", "archive-goal":
				g.check(first, 201, "")
				if second.Code != 200 {
					code := "ACCOUNT_HAS_EARMARKS"
					if competing == "archive-goal" {
						code = "GOAL_HAS_EARMARKS"
					}
					g.check(second, 409, code)
				}
				assertUseGoal(t, g.goal(), "10.00", "10.00", "")
			}
			if len(g.history()) != 2 {
				t.Fatal("competing commands modified the earmark twice")
			}
			g.assertBalanced()
		})
	}
}

func runConcurrentGoalRequests(requests ...func() *httptest.ResponseRecorder) []*httptest.ResponseRecorder {
	start := make(chan struct{})
	responses := make([]*httptest.ResponseRecorder, len(requests))
	var wg sync.WaitGroup
	for i, request := range requests {
		wg.Go(func() {
			<-start
			responses[i] = request()
		})
	}
	close(start)
	wg.Wait()
	return responses
}

func TestGoalUseConcurrentReversal(t *testing.T) {
	t.Run("distinct keys", func(t *testing.T) {
		g := newGoalUseFixture(t, "BANK")
		used := g.use("use", "6")
		g.check(used, 201, "")
		id := decodeBudgetFixture[planning.GoalUseResult](t, used).Movement.ID
		results := runConcurrentGoalRequests(
			func() *httptest.ResponseRecorder { return g.reverse("first", id) },
			func() *httptest.ResponseRecorder { return g.reverse("second", id) },
		)
		if results[0].Code != 201 {
			results[0], results[1] = results[1], results[0]
		}
		g.check(results[0], 201, "")
		g.check(results[1], 409, "ALREADY_REVERSED")
		assertUseGoal(t, g.goal(), "10.00", "0.00", "10.00")
		if g.balance() != "20.00" || g.history()[0].VoidedAt == nil {
			t.Fatal("the single reversal did not restore the funds")
		}
		g.assertBalanced()
	})
	t.Run("against another use", func(t *testing.T) {
		g := newGoalUseFixture(t, "BANK")
		used := g.use("use", "6")
		g.check(used, 201, "")
		id := decodeBudgetFixture[planning.GoalUseResult](t, used).Movement.ID
		results := runConcurrentGoalRequests(
			func() *httptest.ResponseRecorder { return g.reverse("reverse", id) },
			func() *httptest.ResponseRecorder { return g.use("another-use", "5") },
		)
		g.check(results[0], 201, "")
		g.check(results[1], 201, "")
		goal := g.goal()
		switch goal.Used {
		case "4.00":
			assertUseGoal(t, goal, "10.00", "4.00", "6.00")
		case "5.00":
			assertUseGoal(t, goal, "10.00", "5.00", "5.00")
		default:
			t.Fatalf("unexpected released amount: %s", goal.Used)
		}
		if g.balance() != "15.00" {
			t.Fatal("only the new expense should affect the balance")
		}
		g.assertBalanced()
	})
}

func TestGoalUseConcurrentStress(t *testing.T) {
	g := newGoalUseFixture(t, "BANK")
	requests := make([]func() *httptest.ResponseRecorder, 12)
	for i := range requests {
		requests[i] = func() *httptest.ResponseRecorder { return g.use(fmt.Sprintf("stress-%d", i), "1") }
	}
	var posted int
	for _, response := range runConcurrentGoalRequests(requests...) {
		if response.Code == 201 {
			posted++
			continue
		}
		g.check(response, 422, "NO_EARMARK")
	}
	if posted != 10 || len(g.history()) != 11 || g.balance() != "10.00" {
		t.Fatal("twelve competing uses should spend and release exactly the ten reserved dollars")
	}
	assertUseGoal(t, g.goal(), "10.00", "10.00", "")
	g.assertBalanced()
}

func TestGoalUseRejectsIneligibleInputs(t *testing.T) {
	g := newGoalUseFixture(t, "BANK")
	card := g.installmentCard(g.user, "card", "").ID
	loan := g.createLoanAccount(g.user, "loan", loanAccountBody("LOAN", "0", "Fixture", "20",
		`"annualRate":"12","termMonths":12,"paymentDay":15,"startDate":"2026-11-01"`)).ID
	for _, account := range []string{card, loan} {
		g.check(g.send("POST", g.path+"/uses", g.user.token, "ineligible", g.useBody(account, "1")), 422, "NO_EARMARK")
	}
	for _, amount := range []string{"0", "-0.01", "0.001", "1000000000000.01", "92233720368547758.08"} {
		requireValidationField(t, g.use("invalid-amount", amount), "amount")
	}
	income := g
	income.category = g.budgetFixture.category(g.user, "INCOME", 0)
	requireValidationField(t, income.use("income-category", "1"), "categoryId")

	g.movement(g.user, "deficit", "EXPENSE", g.account, "", g.category, "15", "2026-11-30")
	g.check(g.use("no-free-funds", "11"), 422, "INSUFFICIENT_AVAILABLE")
	goal := g.goal()
	assertUseGoal(t, goal, "10.00", "0.00", "10.00")
	if g.balance() != "5.00" || len(g.history()) != 1 || !goal.Earmarks[0].Overdrawn {
		t.Fatal("rejected uses changed the balance or history")
	}
	g.assertBalanced()
}

func TestGoalUsePurgePreservesHistory(t *testing.T) {
	g := newGoalUseFixture(t, "BANK")
	w := g.use("use", "6")
	g.check(w, 201, "")
	used := decodeBudgetFixture[planning.GoalUseResult](t, w)
	tx, err := g.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	// Clone the completed attempt with an already expired timestamp. Keeping it
	// in this transaction prevents other integration tests from purging it.
	var expiredID int64
	err = tx.QueryRow(t.Context(), `
		WITH original AS (
			SELECT i.*, r.response FROM amuniva.idempotency_records i
			JOIN amuniva.goal_use_responses r ON r.reservation_id = i.id
			WHERE i.actor_user_id = $1 AND i.operation = 'goal.use' AND i.idempotency_key = 'use'
		), expired AS (
			INSERT INTO amuniva.idempotency_records
				(actor_user_id, operation, idempotency_key, request_hash, expires_at, resource_type, resource_public_id, response_code)
			SELECT actor_user_id, operation, 'expired-use', request_hash, '-infinity', resource_type, resource_public_id, response_code
			FROM original RETURNING id
		)
		INSERT INTO amuniva.goal_use_responses (reservation_id, response)
		SELECT expired.id, original.response FROM expired CROSS JOIN original RETURNING reservation_id`, g.user.user).Scan(&expiredID)
	if err != nil {
		t.Fatal(err)
	}
	var purged int
	if err := tx.QueryRow(t.Context(), "SELECT amuniva.purge_idempotency_records(1)").Scan(&purged); err != nil || purged != 1 {
		t.Fatalf("expiry purge returned %d: %v", purged, err)
	}
	var reservation, snapshot, history bool
	err = tx.QueryRow(t.Context(), `
		SELECT EXISTS (SELECT 1 FROM amuniva.idempotency_records WHERE id = $1),
		       EXISTS (SELECT 1 FROM amuniva.goal_use_responses WHERE reservation_id = $1),
		       EXISTS (
		           SELECT 1 FROM amuniva.goal_contributions c
		           JOIN amuniva.financial_transactions t ON t.id = c.financial_transaction_id AND t.space_id = c.space_id
		           WHERE t.space_id = $2 AND t.public_id = $3 AND c.kind = 'USE'
		       )`, expiredID, g.user.space, used.Movement.ID).Scan(&reservation, &snapshot, &history)
	if err != nil || reservation || snapshot || !history {
		t.Fatalf("unexpected state after purge: reservation=%t snapshot=%t history=%t err=%v", reservation, snapshot, history, err)
	}
}
