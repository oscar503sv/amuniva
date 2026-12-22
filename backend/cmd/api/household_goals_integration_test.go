//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
)

type commonGoal struct {
	budgetFixture
	a, b                                      budgetUser
	bank, cash, home, path, goal, pay, accept string
}

func (g commonGoal) fund(user budgetUser, account, kind, amount, key string, code int, failure string) {
	g.t.Helper()
	body := fmt.Sprintf(`{"kind":%q,"amount":%q,"accountId":%q,"contributionDate":"2026-11-30"}`, kind, amount, account)
	g.check(g.send("POST", g.goal+"/contributions", user.token, key, body), code, failure)
}

func newCommonGoal(t *testing.T) commonGoal {
	t.Helper()
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	h := createHouseholdFixture(t, f, a, "new-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, h.ID, b.user, "MEMBER")
	root := "/api/v1/spaces/" + h.ID
	path := root + "/household-goals"
	created := f.send("POST", path, a.token, "new", `{"name":"Viaje","target":"1000"}`)
	f.check(created, 201, "")
	goal := path + "/" + decodeBudgetFixture[struct{ ID string }](t, created).ID
	bank, cash := f.account(a, "BANK", "1200"), f.account(b, "CASH", "500")
	g := commonGoal{f, a, b, bank, cash, root, path, goal,
		fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Viaje","expenseDate":"2026-11-30","totalMinor":"100000"}`, bank, f.category(a, "EXPENSE", 0)),
		fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(b, "EXPENSE", 0))}
	g.fund(a, bank, "CONTRIBUTION", "600", "a", 201, "")
	g.fund(b, cash, "CONTRIBUTION", "400", "b", 201, "")
	return g
}

func (g commonGoal) funds(u budgetUser, id, balance, earmarked, available string) {
	g.t.Helper()
	w := g.send("GET", u.path()+"/accounts/"+id, u.token, "", "")
	g.check(w, 200, "")
	v := decodeBudgetFixture[struct{ Balance, Earmarked, Available string }](g.t, w)
	if v.Balance != balance || v.Earmarked != earmarked || v.Available != available {
		g.t.Fatalf("unexpected account totals %+v", v)
	}
}

func TestHouseholdGoalUse(t *testing.T) {
	g := newCommonGoal(t)
	g.fund(g.b, g.cash, "CONTRIBUTION", "400.00", "b", 201, "")
	g.fund(g.b, g.cash, "CONTRIBUTION", "401", "b", 409, "IDEMPOTENCY_KEY_REUSED")
	g.funds(g.b, g.cash, "500.00", "400.00", "100.00")
	g.fund(g.a, g.cash, "CONTRIBUTION", "1", "foreign", 404, "NOT_FOUND")
	g.fund(g.b, g.cash, "CONTRIBUTION", "101", "excess", 422, "INSUFFICIENT_AVAILABLE")
	w := g.send("GET", g.path, g.a.token, "", "")
	g.check(w, 200, "")
	checkPrivacySentinels(t, w, []string{g.bank, g.cash, g.a.space, g.b.space, "accountId", "BANK", "CASH", "balance", "available"})
	if !strings.Contains(w.Body.String(), `"progress":"1000.00"`) {
		t.Fatal("missing progress")
	}
	pay := g.send("POST", g.goal+"/uses", g.a.token, "pay", g.pay)
	g.check(pay, 201, "")
	replay := g.send("POST", g.goal+"/uses", g.a.token, "pay", g.pay)
	g.check(replay, 201, "")
	if pay.Body.String() != replay.Body.String() {
		t.Fatal("not replayed")
	}
	g.check(g.send("POST", g.goal+"/uses", g.a.token, "pay", strings.Replace(g.pay, g.bank, g.cash, 1)), 404, "NOT_FOUND")
	g.funds(g.a, g.bank, "200.00", "0.00", "200.00")
	g.funds(g.b, g.cash, "500.00", "400.00", "100.00")
	g.fund(g.b, g.cash, "WITHDRAWAL", "1", "withdraw", 422, "INSUFFICIENT_EARMARK")
	path := g.home + "/shared-expenses/" + decodeBudgetFixture[struct{ ID string }](t, pay).ID
	g.check(g.send("POST", path+"/commands", g.b.token, "accept", g.accept), 200, "")
	g.funds(g.b, g.cash, "500.00", "0.00", "500.00")
	result := g.send("GET", path, g.a.token, "", "")
	g.check(result, 200, "")
	for _, part := range []string{"40000", "60000"} {
		if !strings.Contains(result.Body.String(), `"amountMinor":"`+part+`"`) {
			t.Fatal("incorrect allocation")
		}
	}
}

func (g commonGoal) spend(total string) string {
	g.t.Helper()
	w := g.send("POST", g.goal+"/uses", g.a.token, "use-"+total, strings.Replace(g.pay, "100000", total, 1))
	g.check(w, 201, "")
	return g.home + "/shared-expenses/" + decodeBudgetFixture[struct{ ID string }](g.t, w).ID
}

func (g commonGoal) invariants() {
	g.t.Helper()
	deletionAssert(g.t, g.budgetFixture, `SELECT
 NOT EXISTS(SELECT FROM amuniva.household_goal_lots l WHERE l.user_id IN ($1,$2) AND
 (l.amount_minor-l.withdrawn-l.spent-l.committed<0 OR l.committed<>COALESCE(
 (SELECT sum(x.amount_minor) FROM amuniva.household_goal_uses x WHERE x.lot_id=l.id AND x.state='HELD'),0)))
 AND NOT EXISTS(SELECT FROM amuniva.shared_expenses e WHERE e.payer_user_id=$1 AND
 e.total_minor<>(SELECT sum(a.amount_minor) FROM amuniva.shared_expense_allocations a WHERE a.expense_id=e.id))
 AND NOT EXISTS(SELECT FROM amuniva.journal_postings WHERE space_id IN ($3,$4) GROUP BY journal_entry_id HAVING sum(debit_minor)<>sum(credit_minor))`, g.a.user, g.b.user, g.a.space, g.b.space)
}

func TestHouseholdGoalPartialAndReversal(t *testing.T) {
	g := newCommonGoal(t)
	payer := g.create(g.a, "budget", `{"period":"2026-11","totalLimit":"1000"}`)
	member := g.create(g.b, "budget", `{"period":"2026-11","totalLimit":"1000"}`)
	check := func(a, b string) {
		t.Helper()
		if g.detail(g.a, payer.ID).Totals.Spent != a || g.detail(g.b, member.ID).Totals.Spent != b {
			t.Fatal("incorrect consumption")
		}
		g.invariants()
	}
	check("0.00", "0.00")
	path := g.spend("50001") + "/commands"
	check("300.01", "0.00")
	g.funds(g.a, g.bank, "699.99", "299.99", "400.00")
	g.fund(g.b, g.cash, "WITHDRAWAL", "200.01", "locked", 422, "INSUFFICIENT_EARMARK")
	g.fund(g.b, g.cash, "WITHDRAWAL", "200", "rest", 201, "")
	g.check(g.send("POST", path, g.b.token, "accept", g.accept), 200, "")
	check("300.01", "200.00")
	g.funds(g.b, g.cash, "500.00", "0.00", "500.00")
	g.movement(g.b, "spend", "EXPENSE", g.cash, "", g.category(g.b, "EXPENSE", 0), "500", "2026-11-30")
	g.check(g.send("POST", path, g.a.token, "void", `{"action":"VOID"}`), 200, "")
	g.check(g.send("POST", path, g.b.token, "confirm", `{"action":"CONFIRM_VOID"}`), 200, "")
	g.funds(g.b, g.cash, "0.00", "0.00", "0.00")
	check("0.00", "500.00")
	notice := g.send("GET", g.b.path()+"/household-earmarks", g.b.token, "", "")
	g.check(notice, 200, "")
	if !strings.Contains(notice.Body.String(), `"reversed":true`) {
		t.Fatal("missing private notification")
	}
}

func TestHouseholdGoalExcessRejectionAndArchive(t *testing.T) {
	g := newCommonGoal(t)
	rule := fmt.Sprintf(`{"splitMethod":"PERCENT","weights":[{"userId":%q,"basisPoints":2500},{"userId":%q,"basisPoints":7500}]}`, g.a.user, g.b.user)
	g.check(g.send("PUT", g.home+"/shared-expenses/default-split", g.a.token, "", rule), 204, "")
	path := g.spend("110000")
	detail := g.send("GET", path, g.b.token, "", "")
	g.check(detail, 200, "")
	for _, amount := range []string{"62500", "47500"} {
		if !strings.Contains(detail.Body.String(), `"amountMinor":"`+amount+`"`) {
			t.Fatal("wrong excess allocation")
		}
	}
	const archive = `{"name":"Viaje","target":"1000","status":"ARCHIVED"}`
	g.check(g.send("PUT", g.goal, g.b.token, "", archive), 404, "NOT_FOUND")
	g.check(g.send("PUT", g.goal, g.a.token, "", archive), 409, "GOAL_HAS_EARMARKS")
	g.check(g.send("POST", path+"/commands", g.b.token, "reject", `{"action":"REJECT"}`), 200, "")
	g.fund(g.b, g.cash, "WITHDRAWAL", "400", "free", 201, "")
	g.check(g.send("PUT", g.goal, g.a.token, "", archive), 200, "")
	g.fund(g.b, g.cash, "CONTRIBUTION", "1", "archived", 409, "GOAL_STATE_CONFLICT")
	g.check(g.send("POST", path+"/commands", g.a.token, "void", `{"action":"VOID"}`), 200, "")
	g.invariants()
}

func TestHouseholdGoalBoundaries(t *testing.T) {
	g := newCommonGoal(t)
	other := g.register()
	h := createHouseholdFixture(t, g.budgetFixture, other, "another", `{"name":"Otra"}`)
	personal, _ := createTestGoal(t, g.budgetFixture, g.a, "other", `{"name":"Personal","target":"1"}`)
	for _, path := range []string{g.path + "/" + personal.ID, strings.Replace(g.goal, g.home, privacySpacePrefix+h.ID, 1)} {
		user := g.a
		if strings.Contains(path, h.ID) {
			user = other
		}
		g.check(g.send("POST", path+"/uses", user.token, "foreign", g.pay), 404, "NOT_FOUND")
	}
	g.check(g.send("GET", g.a.path()+"/goals/"+strings.TrimPrefix(g.goal, g.path+"/"), g.a.token, "", ""), 404, "NOT_FOUND")
	g.check(g.send("POST", g.goal+"/uses", g.b.token, "wrong-account", g.pay), 404, "NOT_FOUND")
	g.check(g.send("GET", g.b.path()+"/household-earmarks", g.a.token, "", ""), 404, "NOT_FOUND")
	g.check(g.send("POST", g.b.path()+"/accounts/"+g.cash+"/archive", g.b.token, "", ""), 409, "ACCOUNT_HAS_EARMARKS")
	g.check(g.send("DELETE", g.home+"/membership", g.b.token, "", ""), 204, "")
	g.funds(g.b, g.cash, "500.00", "0.00", "500.00")
	g.fund(g.b, g.cash, "CONTRIBUTION", "400", "b", 404, "NOT_FOUND")
	g.check(g.send("GET", g.path, g.b.token, "", ""), 404, "NOT_FOUND")
	w := g.send("GET", g.path, g.a.token, "", "")
	if !strings.Contains(w.Body.String(), `"progress":"600.00"`) {
		t.Fatal("stale progress")
	}
}

func TestHouseholdGoalClosureAndPurge(t *testing.T) {
	g := newCommonGoal(t)
	g.check(g.send("POST", deletePath, g.b.token, "close", deleteBody), 202, "")
	g.exec("UPDATE amuniva.users SET deletion_scheduled_at=now()-interval '1 day' WHERE id=$1", g.b.user)
	worker := db.NewOutboxStore(spaceTestPool(t, "DB_TEST_WORKER_URL"))
	if ok, err := worker.PurgeDueAccount(t.Context()); err != nil || !ok {
		t.Fatalf("purge: %v %v", ok, err)
	}
	deletionAssert(t, g.budgetFixture, `SELECT account_id IS NULL AND personal_id IS NULL AND released_at IS NOT NULL FROM amuniva.household_goal_lots WHERE user_id=$1`, g.b.user)
	g.check(g.send("DELETE", g.home+"/membership", g.a.token, "", ""), 204, "")
	g.funds(g.a, g.bank, "1200.00", "0.00", "1200.00")
}

func TestHouseholdGoalRaces(t *testing.T) {
	for _, test := range []string{"uses", "replay", "withdraw", "accept-void", "leave"} {
		t.Run(test, func(t *testing.T) {
			g := newCommonGoal(t)
			use := func() *httptest.ResponseRecorder { return g.send("POST", g.goal+"/uses", g.a.token, "pay", g.pay) }
			var pair [2]*httptest.ResponseRecorder
			switch test {
			case "uses":
				pair = obligationRace(use, func() *httptest.ResponseRecorder { return g.send("POST", g.goal+"/uses", g.a.token, "second", g.pay) })
				if pair[0].Code != 201 {
					pair[0], pair[1] = pair[1], pair[0]
				}
				g.check(pair[0], 201, "")
				g.check(pair[1], 409, "SHARED_EXPENSE_STATE_CONFLICT")
			case "replay":
				pair = obligationRace(use, use)
				g.check(pair[0], 201, "")
				g.check(pair[1], 201, "")
				if pair[0].Body.String() != pair[1].Body.String() {
					t.Fatal("duplicate payment")
				}
			case "withdraw":
				body := fmt.Sprintf(`{"accountId":%q,"amount":"400","contributionDate":"2026-11-30","kind":"WITHDRAWAL"}`, g.cash)
				pair = obligationRace(use, func() *httptest.ResponseRecorder {
					return g.send("POST", g.goal+"/contributions", g.b.token, "withdraw", body)
				})
				g.check(pair[0], 201, "")
				if pair[1].Code != 201 {
					g.check(pair[1], 422, "INSUFFICIENT_EARMARK")
				}
			case "leave":
				pair = obligationRace(use, func() *httptest.ResponseRecorder { return g.send("DELETE", g.home+"/membership", g.b.token, "", "") })
				g.check(pair[0], 201, "")
				g.check(pair[1], 204, "")
				g.funds(g.b, g.cash, "500.00", "0.00", "500.00")
			case "accept-void":
				path := g.spend("100000") + "/commands"
				pair = obligationRace(func() *httptest.ResponseRecorder { return g.send("POST", path, g.b.token, "accept", g.accept) }, func() *httptest.ResponseRecorder { return g.send("POST", path, g.a.token, "void", `{"action":"VOID"}`) })
				g.check(pair[1], 200, "")
				if pair[0].Code == 200 {
					g.check(g.send("POST", path, g.b.token, "confirm", `{"action":"CONFIRM_VOID"}`), 200, "")
				} else {
					g.check(pair[0], 409, "SHARED_EXPENSE_STATE_CONFLICT")
				}
			}
			g.invariants()
		})
	}
}

func TestHouseholdGoalReplacementGiftAndAdminClosure(t *testing.T) {
	for _, scenario := range []string{"gift", "edit", "admin", "suspended"} {
		t.Run(scenario, func(t *testing.T) {
			g := newCommonGoal(t)
			if scenario == "suspended" {
				g.exec("UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1", g.b.user)
				rule := fmt.Sprintf(`{"splitMethod":"PERCENT","weights":[{"userId":%q,"basisPoints":10000}]}`, g.b.user)
				g.check(g.send("PUT", g.home+"/shared-expenses/default-split", g.a.token, "", rule), 204, "")
				goals := g.send("GET", g.path, g.a.token, "", "")
				g.check(goals, 200, "")
				if !strings.Contains(goals.Body.String(), `"spendable":"600.00"`) {
					t.Fatal("frozen funds shown as spendable")
				}
				path := g.spend("70000")
				w := g.send("GET", path, g.a.token, "", "")
				g.check(w, 200, "")
				if strings.Contains(w.Body.String(), g.b.user) {
					t.Fatal("suspended member in new allocation")
				}
				g.exec("UPDATE amuniva.users SET status='ACTIVE' WHERE id=$1", g.b.user)
				g.funds(g.b, g.cash, "500.00", "400.00", "100.00")
				return
			}
			path := g.spend("100000")
			if scenario == "gift" {
				body := fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, g.b.user, g.category(g.a, "EXPENSE", 0))
				g.check(g.send("POST", path+"/gift", g.a.token, "gift", body), 204, "")
				g.fund(g.b, g.cash, "WITHDRAWAL", "400", "free", 201, "")
			} else {
				g.check(g.send("POST", path+"/commands", g.b.token, "accept", g.accept), 200, "")
				if scenario == "edit" {
					body := fmt.Sprintf(`{"payerId":%q,"description":"Cambio","expenseDate":"2026-11-30","totalMinor":"10000","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}],"accountId":%q,"categoryId":%q}`, g.a.user, g.a.user, g.b.user, g.bank, g.category(g.a, "EXPENSE", 0))
					w := g.send("POST", path+"/replacements", g.a.token, "edit", body)
					g.check(w, 201, "")
					next := g.home + "/shared-expenses/" + decodeBudgetFixture[struct{ ID string }](t, w).ID
					g.check(g.send("POST", next+"/commands", g.b.token, "edit-accept", strings.Replace(g.accept, "ACCEPT", "ACCEPT_EDIT", 1)), 200, "")
				} else {
					g.check(g.send("POST", path+"/commands", g.a.token, "void", `{"action":"VOID"}`), 200, "")
					g.check(g.send("DELETE", g.home+"/membership", g.b.token, "", ""), 204, "")
					g.check(g.send("POST", path+"/commands", g.a.token, "close", `{"action":"ADMIN_CLOSE"}`), 200, "")
					personal := "/api/v1/me/shared-expense-inbox/" + strings.TrimPrefix(g.home, privacySpacePrefix) + "/" + strings.TrimPrefix(path, g.home+"/shared-expenses/") + "/confirm-void"
					g.check(g.send("POST", personal, g.b.token, "confirm", ""), 204, "")
				}
				deletionAssert(t, g.budgetFixture, `SELECT bool_and(state='REVERSED') FROM amuniva.household_goal_uses WHERE user_id IN ($1,$2)`, g.a.user, g.b.user)
			}
			g.invariants()
		})
	}
}

// Holding a row lock on another member's private account must not delay
// reading the household, rejecting foreign accounts or committing a split.
func TestHouseholdGoalPrivateAccountLock(t *testing.T) {
	g := newCommonGoal(t)
	ctx := t.Context()
	tx, err := g.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL idle_in_transaction_session_timeout='5s'"); err != nil {
		t.Fatal(err)
	}
	if tag, err := tx.Exec(ctx, "SELECT id FROM amuniva.financial_accounts WHERE id=$1 FOR UPDATE", g.cash); err != nil || tag.RowsAffected() != 1 {
		t.Fatal("could not lock private source", err)
	}
	g.check(g.send("GET", g.path, g.a.token, "", ""), 200, "")
	g.fund(g.a, g.cash, "WITHDRAWAL", "1", "foreign", 404, "NOT_FOUND")
	g.spend("100000")
	if _, err := tx.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal("private source lock expired", err)
	}
}
