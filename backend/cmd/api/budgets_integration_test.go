//go:build integration

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

const budgetOrigin = "https://amuniva.example.test"

type budgetUser struct {
	user, space, token string
}

func (u budgetUser) path() string { return "/api/v1/spaces/" + u.space }

type budgetFixture struct {
	t       *testing.T
	owner   *pgxpool.Pool
	runtime *pgxpool.Pool
	handler http.Handler
}

func newBudgetFixture(t *testing.T) budgetFixture {
	return newBudgetFixtureWithClock(t, func() time.Time { return time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC) })
}

func newBudgetFixtureWithClock(t *testing.T, now func() time.Time) budgetFixture {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	owner := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	cfg := config.API{MaxBodyBytes: 1 << 20, AllowedOrigin: budgetOrigin}
	return budgetFixture{t: t, owner: owner, runtime: runtime,
		handler: newServerWithMovementClock(cfg, slog.New(slog.DiscardHandler), runtime, now).Handler}
}

func (f budgetFixture) register() budgetUser {
	f.t.Helper()
	sessions := identity.New(f.runtime, 0)
	email := "budget-" + strings.ToLower(rand.Text()) + "@example.test"
	const password = "budget-long-test-passphrase"
	if err := sessions.Register(f.t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		f.t.Fatal(err)
	}
	session, err := sessions.Login(f.t.Context(), email, password)
	if err != nil {
		f.t.Fatal(err)
	}
	result := budgetUser{token: session.Token}
	if err := f.runtime.QueryRow(f.t.Context(), `
		SELECT u.id::text,s.id::text FROM amuniva.users u
		JOIN amuniva.spaces s ON s.personal_owner_user_id=u.id WHERE u.email=$1`, email).Scan(&result.user, &result.space); err != nil {
		f.t.Fatal(err)
	}
	f.exec("UPDATE amuniva.users SET time_zone = 'America/El_Salvador' WHERE id = $1", result.user)
	return result
}

func (f budgetFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.owner.Exec(f.t.Context(), query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f budgetFixture) send(method, path, token, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Request-ID", "budget-fixture")
	req.Header.Set("Origin", budgetOrigin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Cookie", "__Host-amuniva_session="+token)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func (f budgetFixture) check(w *httptest.ResponseRecorder, status int, code string) {
	f.t.Helper()
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" ||
		(code != "" && !strings.Contains(w.Body.String(), fmt.Sprintf(`"code":%q`, code))) {
		f.t.Fatalf("want %d %s, got %d: %s", status, code, w.Code, w.Body)
	}
}

func decodeBudgetFixture[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func (f budgetFixture) create(user budgetUser, key, body string) planning.Budget {
	f.t.Helper()
	w := f.send("POST", user.path()+"/budgets", user.token, key, body)
	f.check(w, 201, "")
	item := decodeBudgetFixture[planning.Budget](f.t, w)
	if !planning.ParseID(item.ID).Valid || item.ID[14] != '7' ||
		w.Header().Get("Location") != user.path()+"/budgets/"+item.ID {
		f.t.Fatal("wrong budget ID or Location")
	}
	return item
}

func (f budgetFixture) detail(user budgetUser, id string) planning.Detail {
	f.t.Helper()
	w := f.send("GET", user.path()+"/budgets/"+id, user.token, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[planning.Detail](f.t, w)
}

func (f budgetFixture) category(user budgetUser, kind string, offset int) string {
	f.t.Helper()
	var id string
	if err := f.runtime.QueryRow(f.t.Context(), `SELECT public_id::text FROM amuniva.transaction_categories
		WHERE space_id=$1 AND kind=$2 ORDER BY id LIMIT 1 OFFSET $3`, user.space, kind, offset).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f budgetFixture) account(user budgetUser, kind, opening string) string {
	f.t.Helper()
	w := f.send("POST", user.path()+"/accounts", user.token, kind, fmt.Sprintf(`{"type":%q,"name":%q,"openingBalance":%q}`, kind, kind, opening))
	f.check(w, 201, "")
	return decodeBudgetFixture[struct{ ID string }](f.t, w).ID
}

func (f budgetFixture) movement(user budgetUser, key, kind, account, counter, category, amount, date string) transactions.Movement {
	f.t.Helper()
	fields := map[string]string{"type": kind, "accountId": account, "amount": amount, "effectiveDate": date}
	if counter != "" {
		fields["counterAccountId"] = counter
	}
	if category != "" {
		fields["categoryId"] = category
	}
	body, err := json.Marshal(fields)
	if err != nil {
		f.t.Fatal(err)
	}
	w := f.send("POST", user.path()+"/transactions", user.token, key, string(body))
	f.check(w, 201, "")
	return decodeBudgetFixture[transactions.Movement](f.t, w)
}

func TestBudgetMonthlySpend(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	bank, cash, card := f.account(a, "BANK", "0"), f.account(a, "CASH", "200"), f.account(a, "CREDIT_CARD", "0")
	food, other, unallocated := f.category(a, "EXPENSE", 0), f.category(a, "EXPENSE", 1), f.category(a, "EXPENSE", 2)
	nov := f.create(a, "nov-budget", `{"period":"2026-11","totalLimit":"20"}`)
	oct := f.create(a, "oct-budget", `{"period":"2026-10"}`)
	dec := f.create(a, "dec-budget", `{"period":"2026-12"}`)
	f.create(b, "nov-budget", `{"period":"2026-11"}`)
	base := a.path() + "/budgets/" + nov.ID
	f.check(f.send("PUT", base+"/allocations/"+food, a.token, "", `{"amount":"15"}`), 204, "")
	f.check(f.send("PUT", base+"/allocations/"+other, a.token, "", `{"amount":"7"}`), 204, "")
	f.movement(a, "oct-last", "EXPENSE", cash, "", food, "80", "2026-10-31")
	f.movement(a, "nov-first", "EXPENSE", cash, "", food, "10", "2026-11-01")
	f.movement(a, "nov-last", "EXPENSE", card, "", food, "9", "2026-11-30")
	f.movement(a, "uncategorized", "EXPENSE", cash, "", "", "5", "2026-11-30")
	f.movement(a, "unallocated", "EXPENSE", cash, "", unallocated, "6", "2026-11-29")
	f.movement(a, "income", "INCOME", bank, "", "", "50", "2026-11-30")
	f.movement(a, "transfer", "TRANSFER", bank, cash, "", "30", "2026-11-30")
	f.movement(a, "payment", "CARD_PAYMENT", bank, card, "", "4", "2026-11-30")
	reversed := f.movement(a, "old", "EXPENSE", cash, "", food, "8", "2026-10-30")
	recategorized := f.movement(a, "recategorized", "EXPENSE", card, "", food, "3", "2026-11-30")
	f.check(f.send("POST", a.path()+"/transactions/"+reversed.ID+"/reversal", a.token, "reverse", ""), 201, "")
	f.check(f.send("PATCH", a.path()+"/transactions/"+recategorized.ID, a.token, "", fmt.Sprintf(`{"categoryId":%q}`, other)), 200, "")
	f.movement(b, "foreign", "EXPENSE", f.account(b, "BANK", "0"), "", "", "99", "2026-11-30")
	f.check(f.send("POST", a.path()+"/transactions", a.token, "dec-first", fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"amount":"1","effectiveDate":"2026-12-01"}`, cash)), 400, "VALIDATION_FAILED")
	f.exec("UPDATE amuniva.users SET time_zone = 'UTC' WHERE id = $1", a.user)
	f.movement(a, "dec-first", "EXPENSE", cash, "", food, "1", "2026-12-01")
	f.exec("UPDATE amuniva.transaction_categories SET active=false WHERE public_id=$1", other)

	got := f.detail(a, nov.ID)
	if got.Currency != "USD" || got.TotalLimit == nil || *got.TotalLimit != "20.00" ||
		got.Totals.Available == nil || *got.Totals.Available != "-13.00" || got.Totals.Allocated != "22.00" ||
		got.Totals.Spent != "33.00" || got.Unbudgeted.Spent != "11.00" || !got.Totals.AllocationsExceedTotal {
		t.Fatalf("unexpected monthly totals: %+v", got)
	}
	want := []planning.Allocation{
		{CategoryID: food, Allocated: "15.00", Spent: "19.00", Available: "-4.00", Overspent: true},
		{CategoryID: other, Allocated: "7.00", Spent: "3.00", Available: "4.00"},
	}
	if len(got.Allocations) != len(want) || !slices.Contains(got.Allocations, want[0]) || !slices.Contains(got.Allocations, want[1]) {
		t.Fatalf("unexpected allocations: %+v", got.Allocations)
	}
	if d := f.detail(a, oct.ID); d.Totals.Spent != "80.00" || d.Unbudgeted.Spent != "80.00" {
		t.Fatalf("reversal should net in October: %+v", d)
	}
	if d := f.detail(a, dec.ID); d.Totals.Spent != "1.00" || d.Totals.Allocated != "0.00" || d.Totals.Available != nil {
		t.Fatalf("December should start without carryover: %+v", d)
	}
}

func TestBudgetCommandsAndIsolation(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	base, foreignBase := a.path()+"/budgets", b.path()+"/budgets"
	const list = "?from=2026-01&to=2027-12"
	food, archived := f.category(a, "EXPENSE", 0), f.category(a, "EXPENSE", 1)
	income, foreignCategory := f.category(a, "INCOME", 0), f.category(b, "EXPENSE", 0)
	const request = `{"period":"2026-08","totalLimit":"30","copyFromPrevious":true}`
	first := f.create(a, "first", request)
	if d := f.detail(a, first.ID); len(d.Allocations) != 0 {
		t.Fatal("copy without source should be empty")
	}
	if replay := f.create(a, "first", `{"period":"2026-08","totalLimit":"30.00","copyFromPrevious":true}`); replay.ID != first.ID {
		t.Fatal("replay created another budget")
	}
	f.check(f.send("POST", base, a.token, "first", `{"period":"2026-09"}`), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("POST", base, a.token, "duplicate", request), 409, "BUDGET_PERIOD_EXISTS")
	f.check(f.send("POST", base, a.token, "future", `{"period":"2027-12"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", base, a.token, "past", `{"period":"2021-10"}`), 400, "VALIDATION_FAILED")
	f.create(a, "past", `{"period":"2021-11"}`)
	f.create(a, "future", `{"period":"2027-11"}`)
	f.check(f.send("GET", base+"?from=2026-01&to=2028-01", a.token, "", ""), 400, "VALIDATION_FAILED")
	f.check(f.send("GET", base+"?from=2026-01&from=2026-02&to=2026-03", a.token, "", ""), 400, "VALIDATION_FAILED")

	firstPath := base + "/" + first.ID
	f.check(f.send("PUT", firstPath+"/allocations/"+food, a.token, "", `{"amount":"40"}`), 204, "")
	f.check(f.send("PUT", firstPath+"/allocations/"+archived, a.token, "", `{"amount":"1"}`), 204, "")
	f.exec("UPDATE amuniva.transaction_categories SET active=false WHERE public_id=$1", archived)
	f.check(f.send("PUT", firstPath+"/allocations/"+archived, a.token, "", `{"amount":"2"}`), 204, "")
	copied := f.create(a, "copied", `{"period":"2026-10","copyFromPrevious":true}`)
	copiedPath := base + "/" + copied.ID
	if d := f.detail(a, copied.ID); len(d.Allocations) != 1 || d.Allocations[0].CategoryID != food ||
		d.Allocations[0].Allocated != "40.00" || d.TotalLimit == nil || *d.TotalLimit != "30.00" {
		t.Fatalf("copy should carry active allocations and the previous cap: %+v", d)
	}
	override := f.create(a, "override", `{"period":"2026-09","copyFromPrevious":true,"totalLimit":"12"}`)
	if override.TotalLimit == nil || *override.TotalLimit != "12.00" {
		t.Fatal("explicit cap should override copy")
	}
	for _, category := range []string{archived, income} {
		f.check(f.send("PUT", copiedPath+"/allocations/"+category, a.token, "", `{"amount":"1"}`), 400, "VALIDATION_FAILED")
	}
	f.check(f.send("PUT", copiedPath+"/allocations/"+food, a.token, "", `{"amount":"0"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", copiedPath, a.token, "", `{}`), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", copiedPath, a.token, "", `{"totalLimit":null}`), 204, "")
	f.check(f.send("PATCH", copiedPath, a.token, "", `{"totalLimit":null}`), 204, "")
	if d := f.detail(a, copied.ID); d.TotalLimit != nil {
		t.Fatal("PATCH null should clear the limit")
	}
	f.check(f.send("DELETE", copiedPath+"/allocations/"+food, a.token, "", ""), 204, "")
	f.check(f.send("DELETE", copiedPath+"/allocations/"+food, a.token, "", ""), 404, "NOT_FOUND")

	budgetB := f.create(b, "foreign", `{"period":"2026-10"}`)
	var household string
	if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.spaces (kind,currency_code,name)
		VALUES ('HOUSEHOLD','USD','Hogar') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	f.exec("INSERT INTO amuniva.households (space_id,created_by_user_id) VALUES ($1,$2)", household, a.user)
	f.exec("INSERT INTO amuniva.space_memberships (space_id,space_kind,user_id,role) VALUES ($1,'HOUSEHOLD',$2,'ADMIN')", household, a.user)
	missing := f.send("GET", base+"/00000000-0000-0000-0000-000000000000", a.token, "", "")
	f.check(missing, 404, "NOT_FOUND")
	for _, route := range []struct{ method, suffix, body string }{
		{"GET", list, ""}, {"POST", "", request}, {"GET", "/" + first.ID, ""},
		{"PATCH", "/" + first.ID, `{"totalLimit":"1"}`}, {"DELETE", "/" + first.ID, ""},
		{"PUT", "/" + first.ID + "/allocations/" + food, `{"amount":"4"}`}, {"DELETE", "/" + first.ID + "/allocations/" + food, ""},
	} {
		for _, w := range []*httptest.ResponseRecorder{
			f.send(route.method, base+route.suffix, b.token, "denied", route.body),
			f.send(route.method, "/api/v1/spaces/"+household+"/budgets"+route.suffix, a.token, "denied", route.body),
		} {
			f.check(w, 404, "NOT_FOUND")
			if w.Body.String() != missing.Body.String() {
				t.Fatal("space denial differs from a missing resource")
			}
		}
	}
	for _, route := range []struct{ method, suffix, body string }{
		{"GET", "", ""}, {"PATCH", "", `{"totalLimit":"1"}`}, {"DELETE", "", ""},
		{"PUT", "/allocations/" + food, `{"amount":"4"}`}, {"DELETE", "/allocations/" + food, ""},
	} {
		w := f.send(route.method, base+"/"+budgetB.ID+route.suffix, a.token, "", route.body)
		f.check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatal("foreign budget differs from a missing resource")
		}
	}
	for _, method := range []string{"PUT", "DELETE"} {
		w := f.send(method, firstPath+"/allocations/"+foreignCategory, a.token, "", `{"amount":"4"}`)
		f.check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatal("foreign category differs from a missing resource")
		}
	}
	for _, category := range []string{income, foreignCategory} {
		_, err := f.runtime.Exec(t.Context(), `INSERT INTO amuniva.budget_allocations (space_id,budget_id,category_id,amount)
			SELECT $1,$2,id,100 FROM amuniva.transaction_categories WHERE public_id=$3`, a.space, first.ID, category)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
			t.Fatalf("expected category FK violation, got %v", err)
		}
	}
	w := f.send("GET", foreignBase+list, b.token, "", "")
	f.check(w, 200, "")
	budgets := decodeBudgetFixture[struct{ Budgets []planning.Budget }](t, w).Budgets
	if len(budgets) != 1 || budgets[0].ID != budgetB.ID {
		t.Fatal("foreign budgets leaked into list")
	}
	f.check(f.send("DELETE", copiedPath, a.token, "", ""), 204, "")
	f.check(f.send("GET", copiedPath, a.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("POST", base, a.token, "copied", `{"period":"2026-10","copyFromPrevious":true}`), 404, "NOT_FOUND")

	var actions []string
	if err := f.owner.QueryRow(t.Context(), `
		SELECT array_agg(action ORDER BY id) FROM amuniva.audit_events
		WHERE resource_type='BUDGET' AND resource_id=$1 AND space_id=$2 AND actor_user_id=$3 AND request_id='budget-fixture'`,
		copied.ID, a.space, a.user).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(actions, []string{"BUDGET_CREATED", "BUDGET_LIMIT_UPDATED", "BUDGET_ALLOCATION_DELETED", "BUDGET_DELETED"}) {
		t.Fatalf("unexpected audited changes: %v", actions)
	}
}

func TestConcurrentBudgetWrites(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	base := a.path() + "/budgets"
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"parallel-a", "parallel-b"} {
		go func() {
			<-start
			results <- f.send("POST", base, a.token, key, `{"period":"2026-11"}`)
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.Code != 201 {
		first, second = second, first
	}
	f.check(first, 201, "")
	f.check(second, 409, "BUDGET_PERIOD_EXISTS")
	item := decodeBudgetFixture[planning.Budget](t, first)
	start = make(chan struct{})
	food, travel := f.category(a, "EXPENSE", 0), f.category(a, "EXPENSE", 1)
	for _, category := range []string{food, travel, food} {
		go func() {
			<-start
			results <- f.send("PUT", base+"/"+item.ID+"/allocations/"+category, a.token, "", `{"amount":"4"}`)
		}()
	}
	close(start)
	for range 3 {
		f.check(<-results, 204, "")
	}
	if detail := f.detail(a, item.ID); len(detail.Allocations) != 2 || detail.Totals.Allocated != "8.00" {
		t.Fatalf("incorrect allocations after concurrent updates: %+v", detail)
	}
}
