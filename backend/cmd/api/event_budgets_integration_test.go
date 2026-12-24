//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

const eventBody = `{"name":"Viaje","startDate":"2027-03-01","endDate":"2027-03-01","target":"10"}`

func eventUpdate(status string) string {
	return strings.TrimSuffix(eventBody, "}") + `,"status":"` + status + `"}`
}

func eventPath(u budgetUser, id string) string { return u.path() + "/event-budgets/" + id }

func (f budgetFixture) createEvent(u budgetUser, key string) planning.EventBudget {
	f.t.Helper()
	r := f.send("POST", u.path()+"/event-budgets", u.token, key, eventBody)
	f.check(r, 201, "")
	return decodeBudgetFixture[planning.EventBudget](f.t, r)
}

func (f budgetFixture) event(u budgetUser, id string) planning.EventBudget {
	f.t.Helper()
	r := f.send("GET", eventPath(u, id), u.token, "", "")
	f.check(r, 200, "")
	return decodeBudgetFixture[planning.EventBudget](f.t, r)
}

func TestEventBudgetLifecycle(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	events := a.path() + "/event-budgets"
	for _, body := range []string{strings.Replace(eventBody, "Viaje", " ", 1), strings.Replace(eventBody, "2027-03-01", "2027-03-02", 1), strings.Replace(eventBody, "10", "0", 1), strings.Replace(eventBody, "10", "92233720368547758.08", 1)} {
		f.check(f.send("POST", events, a.token, "invalid", body), 400, "VALIDATION_FAILED")
	}
	x, y := f.createEvent(a, "x"), f.createEvent(a, "y")
	if x != f.createEvent(a, "x") || x.Target != "10.00" || x.Status != "ACTIVE" {
		t.Fatal("bad replay")
	}
	f.check(f.send("POST", events, a.token, "x", strings.Replace(eventBody, "10", "11", 1)), 409, "IDEMPOTENCY_KEY_REUSED")
	monthly := f.create(a, "month", `{"period":"2026-11"}`)
	card := f.account(a, "CREDIT_CARD", "0")
	bank := f.account(a, "BANK", "100")
	const date = "2026-11-30"
	purchase := f.movement(a, "buy", "EXPENSE", card, "", "", "12", date)
	foreign := f.movement(b, "buy", "EXPENSE", f.account(b, "BANK", "0"), "", "", "1", date)
	path := eventPath(a, x.ID)
	link := func(method, budget, movement string) *httptest.ResponseRecorder {
		return f.send(method, eventPath(a, budget)+"/movements/"+movement, a.token, "", "")
	}
	for _, method := range []string{"PUT", "DELETE"} {
		f.check(link(method, x.ID, foreign.ID), 404, "NOT_FOUND")
		f.check(link(method, f.createEvent(b, "z").ID, purchase.ID), 404, "NOT_FOUND")
	}
	snapshot := func() string {
		var v string
		if err := f.runtime.QueryRow(t.Context(), `SELECT jsonb_agg(jsonb_build_array(to_jsonb(e),to_jsonb(p)) ORDER BY e.id,p.id)::text
 FROM amuniva.journal_entries e JOIN amuniva.journal_postings p ON e.id=p.journal_entry_id WHERE e.space_id=$1`, a.space).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before, ledger := f.detail(a, monthly.ID), snapshot()
	for range 2 {
		f.check(link("PUT", x.ID, purchase.ID), 204, "")
	}
	if !reflect.DeepEqual(before, f.detail(a, monthly.ID)) || ledger != snapshot() {
		t.Fatal("assignment changed monthly budget or journal")
	}
	if d := f.event(a, x.ID); d.Spent != "12.00" || d.Available != "-2.00" {
		t.Fatal("wrong spend")
	}
	for _, tc := range []struct{ budget, movement, code string }{{y.ID, purchase.ID, "23505"}, {x.ID, foreign.ID, "23503"}} {
		_, err := f.runtime.Exec(t.Context(), `INSERT INTO amuniva.event_budget_movements(space_id,budget_id,transaction_id)
 SELECT $1,$2,id FROM amuniva.financial_transactions WHERE public_id=$3`, a.space, tc.budget, tc.movement)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != tc.code {
			t.Fatal("missing link constraint", err)
		}
	}
	f.check(link("PUT", y.ID, purchase.ID), 204, "")
	f.check(link("DELETE", x.ID, purchase.ID), 204, "")
	if f.event(a, x.ID).Spent != "0.00" || f.event(a, y.ID).Spent != "12.00" {
		t.Fatal("move lost or duplicated")
	}
	f.check(f.editHomeBudget(a, "PUT", path, x.Version, eventUpdate("ARCHIVED")), 204, "")
	f.check(f.editHomeBudget(a, "DELETE", path, x.Version, ""), 409, "BUDGET_VERSION_CONFLICT")
	f.check(link("PUT", x.ID, purchase.ID), 409, "EVENT_BUDGET_ARCHIVED")
	post := func(event string) *httptest.ResponseRecorder {
		return f.send("POST", a.path()+"/transactions", a.token, "atomic", fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"eventBudgetId":%q,"amount":"3","effectiveDate":"2026-11-30"}`, bank, event))
	}
	f.check(post(x.ID), 409, "EVENT_BUDGET_ARCHIVED")
	f.check(post(f.createEvent(b, "z").ID), 404, "NOT_FOUND")
	if ledger != snapshot() {
		t.Fatal("failed event assignment left a posting")
	}
	r := post(y.ID)
	f.check(r, 201, "")
	m := decodeBudgetFixture[transactions.Movement](t, r)
	if m.EventBudgetID == nil || *m.EventBudgetID != y.ID || post(y.ID).Body.String() != r.Body.String() {
		t.Fatal("non-atomic replay")
	}
	f.check(post(x.ID), 409, "IDEMPOTENCY_KEY_REUSED")
	list := eventPath(a, y.ID) + "/movements?limit=1"
	page := decodeBudgetFixture[planning.EventPage](t, f.send("GET", list, a.token, "", ""))
	if len(page.Movements) != 1 || page.NextCursor == nil || page.Movements[0].ID != m.ID {
		t.Fatal("wrong first page")
	}
	page = decodeBudgetFixture[planning.EventPage](t, f.send("GET", list+"&cursor="+*page.NextCursor, a.token, "", ""))
	if len(page.Movements) != 1 || page.NextCursor != nil || page.Movements[0].ID != purchase.ID {
		t.Fatal("wrong last page")
	}
	rev := f.send("POST", a.path()+"/transactions/"+m.ID+"/reversal", a.token, "reverse", "")
	f.check(rev, 201, "")
	if f.event(a, y.ID).Spent != "12.00" {
		t.Fatal("reversal counted")
	}
	for _, id := range []string{m.ID, decodeBudgetFixture[transactions.Movement](t, rev).ID} {
		f.check(link("PUT", y.ID, id), 409, "EVENT_EXPENSE_INELIGIBLE")
	}
	f.check(f.editHomeBudget(a, "PUT", eventPath(a, y.ID), y.Version, eventUpdate("ARCHIVED")), 204, "")
	if f.event(a, y.ID).Spent != "12.00" {
		t.Fatal("archive changed spend")
	}
	for range 2 {
		f.check(link("DELETE", y.ID, m.ID), 204, "")
	}
	ledger = snapshot()
	f.check(f.editHomeBudget(a, "DELETE", eventPath(a, y.ID), f.event(a, y.ID).Version, ""), 204, "")
	f.check(f.send("POST", events, a.token, "y", eventBody), 404, "NOT_FOUND")
	detail := f.send("GET", a.path()+"/transactions/"+purchase.ID, a.token, "", "")
	f.check(detail, 200, "")
	if decodeBudgetFixture[transactions.Movement](t, detail).EventBudgetID != nil || ledger != snapshot() {
		t.Fatal("delete damaged movement")
	}
}

func TestEventBudgetEligibility(t *testing.T) {
	f := newBudgetFixture(t)
	u := f.register()
	event := f.createEvent(u, "event")
	bank, card := f.account(u, "BANK", "100"), f.account(u, "CREDIT_CARD", "0")
	cat := f.category(u, "EXPENSE", 0)
	const day = "2026-11-30"
	loan := f.createLoanAccount(u, "loan", loanAccountBody("LOAN", "100", "Bank", "100", `"annualRate":"10","termMonths":12,"paymentDay":10,"startDate":"2026-11-01"`))
	read := func(w *httptest.ResponseRecorder) string {
		f.check(w, 201, "")
		return decodeBudgetFixture[transactions.Movement](t, w).ID
	}
	link := func(id string) *httptest.ResponseRecorder {
		return f.send("PUT", eventPath(u, event.ID)+"/movements/"+id, u.token, "", "")
	}
	f.check(link(read(f.loanPayment(u, loan.ID, "interest", loanPaymentBody(bank, "10", "2", "1", cat, day, "")))), 204, "")
	if f.event(u, event.ID).Spent != "3.00" {
		t.Fatal("principal counted")
	}
	rec := f.createReceivable(u, "rec", receivableBody("Receivable", "40", "Debtor", "40"))
	for _, id := range []string{
		read(f.loanPayment(u, loan.ID, "principal", loanPaymentBody(bank, "10", "0", "0", "", day, ""))),
		read(f.loanDisbursement(u, loan.ID, "loan-out", fmt.Sprintf(`{"accountId":%q,"amount":"1"}`, bank))),
		read(f.receivableCollection(u, rec.ID, "collect", collectionBody(bank, "1", "0", "", day, ""))),
		read(f.send("POST", u.path()+"/accounts/"+bank+"/balance-adjustment", u.token, "adjust", `{"actualBalance":"50"}`)),
		f.movement(u, "income", "INCOME", bank, "", "", "10", day).ID,
		f.movement(u, "transfer", "TRANSFER", bank, f.account(u, "CASH", "0"), "", "1", day).ID,
		f.movement(u, "pay", "CARD_PAYMENT", bank, card, "", "1", day).ID,
	} {
		f.check(link(id), 409, "EVENT_EXPENSE_INELIGIBLE")
	}
}

func TestEventBudgetLimit(t *testing.T) {
	f := newSupport(t).limits(true)
	u := f.register()
	create := func(key string) *httptest.ResponseRecorder {
		return f.send("POST", u.path()+"/event-budgets", u.token, key, eventBody)
	}
	race := obligationRace(func() *httptest.ResponseRecorder { return create("a") }, func() *httptest.ResponseRecorder { return create("b") })
	f.limited(planRace(t, race, 201), "eventBudgets", 1)
	winner := race[0]
	if winner.Code != 201 {
		winner = race[1]
	}
	first := decodeBudgetFixture[planning.EventBudget](t, winner)
	change := func(e planning.EventBudget, status string) *httptest.ResponseRecorder {
		return f.editHomeBudget(u, "PUT", eventPath(u, e.ID), e.Version, eventUpdate(status))
	}
	f.check(change(first, "ARCHIVED"), 204, "")
	second := f.createEvent(u, "second")
	first = f.event(u, first.ID)
	f.limited(change(first, "ACTIVE"), "eventBudgets", 1)
	f.exec("INSERT INTO amuniva.plan_grants(space_id,version,granted_by) VALUES ($1,1,$2)", u.space, u.user)
	f.check(change(first, "ACTIVE"), 204, "")
	f.exec("UPDATE amuniva.plan_grants SET revoked_by=$1,revoked_at=statement_timestamp() WHERE space_id=$2", u.user, u.space)
	if f.plan(u, u.space).Usage[3].Used != 2 {
		t.Fatal("downgrade lost usage")
	}
	f.limited(create("over"), "eventBudgets", 1)
	f.check(f.editHomeBudget(u, "PUT", eventPath(u, second.ID), second.Version, strings.Replace(eventUpdate("ACTIVE"), "10", "22", 1)), 204, "")
	expense := f.movement(u, "expense", "EXPENSE", f.account(u, "BANK", "0"), "", "", "1", "2026-11-30")
	f.check(f.send("PUT", eventPath(u, second.ID)+"/movements/"+expense.ID, u.token, "", ""), 204, "")
	if f.event(u, second.ID).Available != "21.00" {
		t.Fatal("resource unusable after downgrade")
	}
}

// Exercise the aggregate boundary with real PostgreSQL numeric accumulation
// without manufacturing an invalid ledger or disabling immutability triggers.
func TestPostgresNumericSumToBigintOverflow(t *testing.T) {
	db := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	var amount int64
	err := db.QueryRow(t.Context(), `SELECT COALESCE(SUM(contribution),0)::bigint
 FROM (VALUES ($1::bigint),($2::bigint)) amounts(contribution)`, int64(1<<63-1), 1).Scan(&amount)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "22003" {
		t.Fatal("expected checked aggregate overflow", err)
	}
}

func TestEventBudgetInstallmentAndConcurrentMove(t *testing.T) {
	f := newBudgetFixture(t)
	u := f.register()
	first, second, third := f.createEvent(u, "first"), f.createEvent(u, "second"), f.createEvent(u, "third")
	card := f.installmentCard(u, "card", "20")
	buy := func(event string) *httptest.ResponseRecorder {
		return f.installmentPost(u, card.ID, "purchase", fmt.Sprintf(`{"amount":"30","installments":3,"categoryId":%q,"effectiveDate":"2026-11-30","eventBudgetId":%q}`, f.category(u, "EXPENSE", 0), event))
	}
	result := buy(first.ID)
	f.check(result, 201, "")
	expense := decodeBudgetFixture[transactions.Movement](t, result)
	if expense.EventBudgetID == nil || *expense.EventBudgetID != first.ID || f.event(u, first.ID).Spent != "30.00" {
		t.Fatal("purchase was not linked in full")
	}
	f.check(buy(second.ID), 409, "IDEMPOTENCY_KEY_REUSED")
	move := func(id string) *httptest.ResponseRecorder {
		return f.send("PUT", eventPath(u, id)+"/movements/"+expense.ID, u.token, "", "")
	}
	for _, w := range obligationRace(func() *httptest.ResponseRecorder { return move(second.ID) }, func() *httptest.ResponseRecorder { return move(third.ID) }) {
		f.check(w, 204, "")
	}
	f.check(buy(first.ID), 201, "")
	d := f.send("GET", u.path()+"/transactions/"+expense.ID, u.token, "", "")
	f.check(d, 200, "")
	assignment := decodeBudgetFixture[transactions.Movement](t, d).EventBudgetID
	if assignment == nil || (*assignment != second.ID && *assignment != third.ID) {
		t.Fatal("replay undid move")
	}
	for _, id := range []string{first.ID, second.ID, third.ID} {
		want := "0.00"
		if id == *assignment {
			want = "30.00"
		}
		if f.event(u, id).Spent != want {
			t.Fatal("multiple events counted the same purchase")
		}
	}
}

// Queue the reversal first on the original movement. The event writer then
// owns the event while waiting for that same movement. Posting before locking
// the event would now hold the card balance needed by the reversal.
func TestEventBudgetPostingLockOrder(t *testing.T) {
	for _, first := range []string{"regular", "installments"} {
		t.Run(first, func(t *testing.T) {
			f := newBudgetFixture(t)
			u := f.register()
			card := f.installmentCard(u, "card", "20")
			category := f.category(u, "EXPENSE", 0)
			event, other := f.createEvent(u, "event"), f.createEvent(u, "other")
			path := eventPath(u, event.ID) + "/movements/"
			txs := u.path() + "/transactions"
			for i := range 4 {
				key := fmt.Sprint(i)
				original := f.movement(u, "original"+key, "EXPENSE", card.ID, "", category, "10", "2026-11-30")
				move := f.movement(u, "move"+key, "EXPENSE", card.ID, "", category, "1", "2026-11-30")
				f.check(f.send("PUT", path+original.ID, u.token, "", ""), 204, "")
				f.check(f.send("PUT", eventPath(u, other.ID)+"/movements/"+move.ID, u.token, "", ""), 204, "")
				regular := func() *httptest.ResponseRecorder {
					return f.send("POST", txs, u.token, "buy"+key, fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"amount":"2","eventBudgetId":%q,"effectiveDate":"2026-11-30"}`, card.ID, event.ID))
				}
				installments := func() *httptest.ResponseRecorder {
					return f.installmentPost(u, card.ID, "plan"+key, fmt.Sprintf(`{"amount":"30","installments":3,"categoryId":%q,"effectiveDate":"2026-11-30","eventBudgetId":%q}`, category, event.ID))
				}
				if first == "installments" {
					regular, installments = installments, regular
				}
				requests := []func() *httptest.ResponseRecorder{
					func() *httptest.ResponseRecorder {
						return f.send("POST", txs+"/"+original.ID+"/reversal", u.token, "reverse"+key, "")
					},
					func() *httptest.ResponseRecorder { return f.send("DELETE", path+original.ID, u.token, "", "") },
					regular, installments,
					func() *httptest.ResponseRecorder { return f.send("PUT", path+move.ID, u.token, "", "") },
				}
				runEventRace(t, f, original.ID, requests)
			}
			if f.event(u, event.ID).Spent != "132.00" || f.event(u, other.ID).Spent != "0.00" {
				t.Fatal("unexpected spend after concurrent writes")
			}
		})
	}
}

func runEventRace(t *testing.T, f budgetFixture, original string, requests []func() *httptest.ResponseRecorder) {
	t.Helper()
	blocker, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer func() { _ = blocker.Rollback(context.Background()); wg.Wait() }()
	if _, err := blocker.Exec(t.Context(), `SELECT 1 FROM amuniva.financial_transactions WHERE public_id=$1 FOR NO KEY UPDATE`, original); err != nil {
		t.Fatal(err)
	}
	results := make([]*httptest.ResponseRecorder, len(requests))
	for i, request := range requests {
		wg.Go(func() { results[i] = request() })
		// pgx defaults to four connections on small CI machines. Additional
		// requests queue in the pool until a connection is released.
		if i < int(f.runtime.Config().MaxConns) {
			waitForEarmarkBlockers(t, blocker, i+1)
		}
	}
	if err := blocker.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	for i, want := range []int{201, 204, 201, 201, 204} {
		f.check(results[i], want, "")
	}
}

func TestEventBudgetReplayAfterArchiveAndDelete(t *testing.T) {
	f := newBudgetFixture(t)
	u := f.register()
	card := f.installmentCard(u, "card", "20")
	category := f.category(u, "EXPENSE", 0)
	event := f.createEvent(u, "plan")
	path := eventPath(u, event.ID)
	buy := func(id string) *httptest.ResponseRecorder {
		return f.send("POST", u.path()+"/transactions", u.token, "buy", fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"amount":"2","eventBudgetId":%q,"effectiveDate":"2026-11-30"}`, card.ID, id))
	}
	installments := func(id string) *httptest.ResponseRecorder {
		return f.installmentPost(u, card.ID, "installments", fmt.Sprintf(`{"amount":"30","installments":3,"categoryId":%q,"effectiveDate":"2026-11-30","eventBudgetId":%q}`, category, id))
	}
	var ids [2]string
	for stage := range 3 {
		switch stage {
		case 1:
			f.check(f.editHomeBudget(u, "PUT", path, event.Version, eventUpdate("ARCHIVED")), 204, "")
		case 2:
			f.check(f.editHomeBudget(u, "DELETE", path, f.event(u, event.ID).Version, ""), 204, "")
		}
		for i, post := range []func(string) *httptest.ResponseRecorder{buy, installments} {
			r := post(event.ID)
			f.check(r, 201, "")
			id := decodeBudgetFixture[transactions.Movement](t, r).ID
			if stage == 0 {
				ids[i] = id
			} else if ids[i] != id {
				t.Fatal("replay created another movement")
			}
			f.check(post(card.ID), 409, "IDEMPOTENCY_KEY_REUSED")
		}
	}
}
