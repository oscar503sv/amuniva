//go:build integration

package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func homeBudgetPath(home string) string { return privacySpacePrefix + home + "/household-budgets" }

func (f budgetFixture) createHomeBudget(user budgetUser, home, period string, copyPrevious bool) planning.HouseholdDetail {
	f.t.Helper()
	base := homeBudgetPath(home)
	w := f.send("POST", base, user.token, "home-budget-"+period, fmt.Sprintf(`{"period":%q,"copyFromPrevious":%t}`, period, copyPrevious))
	f.check(w, 201, "")
	id := decodeBudgetFixture[planning.Budget](f.t, w).ID
	if w.Header().Get("Location") != base+"/"+id {
		f.t.Fatal("unexpected household budget Location")
	}
	return f.homeDetail(user, base+"/"+id)
}

func (f budgetFixture) homeDetail(user budgetUser, path string) planning.HouseholdDetail {
	f.t.Helper()
	w := f.send("GET", path, user.token, "", "")
	f.check(w, 200, "")
	d := decodeBudgetFixture[planning.HouseholdDetail](f.t, w)
	if len(d.Categories) != 7 || !planning.ParseID(d.Version).Valid {
		f.t.Fatal("missing household catalog or version")
	}
	checkSum := func(payments []planning.Contribution, spent string) {
		f.t.Helper()
		var sum int64
		for _, p := range payments {
			minor, err := money.Parse(strings.TrimPrefix(p.Paid, "-"), 2)
			if err != nil {
				f.t.Fatal(err)
			}
			if strings.HasPrefix(p.Paid, "-") {
				minor = -minor
			}
			sum += minor
		}
		if money.Format(sum, 2) != spent {
			f.t.Fatal("contributions differ from spending")
		}
	}
	checkSum(d.Contributions, d.Totals.Spent)
	for _, c := range d.Categories {
		checkSum(c.Contributions, c.Spent)
	}
	return d
}

func (f budgetFixture) editHomeBudget(user budgetUser, method, path, version, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Origin", budgetOrigin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "__Host-amuniva_session="+user.token)
	if version != "" {
		req.Header.Set("Budget-Version", version)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func TestHouseholdBudgetIsolationAndConcurrency(t *testing.T) {
	h := newProjectionHousehold(t, "budget-home")
	f, a, b := h.f, h.payer, h.participant
	outsider, other := f.register(), f.register()
	second := createHouseholdFixture(t, f, other, "other-budget-home", `{"name":"Other"}`)
	d := f.createHomeBudget(b, h.home.ID, "2026-11", false)
	p := homeBudgetPath(h.home.ID) + "/" + d.ID
	if f.createHomeBudget(b, h.home.ID, "2026-11", false).ID != d.ID {
		t.Fatal("creation was not idempotent")
	}
	f.check(f.send("POST", homeBudgetPath(h.home.ID), a.token, "duplicate", `{"period":"2026-11"}`), 409, "BUDGET_PERIOD_EXISTS")
	foreign := f.createHomeBudget(other, second.ID, "2026-11", false)
	personal := f.create(a, "personal-plan", `{"period":"2026-11"}`)
	const patch = `{"totalLimit":"150"}`
	for _, test := range []struct {
		actor budgetUser
		path  string
	}{
		{outsider, p}, {other, p}, {other, homeBudgetPath(second.ID) + "/" + d.ID}, {b, homeBudgetPath(h.home.ID) + "/" + foreign.ID}, {b, homeBudgetPath(h.home.ID) + "/" + personal.ID}, {b, a.path() + "/budgets/" + personal.ID},
	} {
		f.check(f.send("GET", test.path, test.actor.token, "", ""), 404, "NOT_FOUND")
		f.check(f.editHomeBudget(test.actor, "PATCH", test.path, d.Version, patch), 404, "NOT_FOUND")
	}
	for _, category := range []string{h.payerCat, h.partnerCat, foreign.Categories[0].ID} {
		f.check(f.editHomeBudget(b, "PUT", p+"/allocations/"+category, d.Version, `{"amount":"5"}`), 404, "NOT_FOUND")
	}
	f.check(f.editHomeBudget(b, "PATCH", p, "", patch), 409, "BUDGET_VERSION_CONFLICT")
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for i, actor := range []budgetUser{a, b} {
		go func() {
			<-start
			results <- f.editHomeBudget(actor, "PATCH", p, d.Version, fmt.Sprintf(`{"totalLimit":"%d"}`, 150+i))
		}()
	}
	close(start)
	first, next := <-results, <-results
	if first.Code == 409 {
		first, next = next, first
	}
	f.check(first, 204, "")
	f.check(next, 409, "BUDGET_VERSION_CONFLICT")
	f.check(f.editHomeBudget(b, "DELETE", p, d.Version, ""), 409, "BUDGET_VERSION_CONFLICT")
	d = f.homeDetail(a, p)
	alloc := "/allocations/" + d.Categories[0].ID
	f.check(f.editHomeBudget(b, "PUT", p+alloc, d.Version, `{"amount":"5.15"}`), 204, "")
	f.check(f.editHomeBudget(a, "DELETE", p+alloc, d.Version, ""), 409, "BUDGET_VERSION_CONFLICT")
	updated := f.homeDetail(b, p)
	f.check(f.editHomeBudget(b, "PUT", p+alloc, updated.Version, `{"amount":"5.15"}`), 204, "")
	if unchanged := f.homeDetail(a, p); unchanged.Version != updated.Version || !unchanged.UpdatedAt.Equal(updated.UpdatedAt) {
		t.Fatal("unchanged allocation advanced budget version")
	}
	copied := f.createHomeBudget(b, h.home.ID, "2027-01", true)
	if copied.TotalLimit == nil || d.TotalLimit == nil || *copied.TotalLimit != *d.TotalLimit || len(copied.Allocations) != 1 || copied.Allocations[0].Allocated != "5.15" || copied.Totals.Spent != "0.00" {
		t.Fatal("wrong copy")
	}
	cp := homeBudgetPath(h.home.ID) + "/" + copied.ID
	f.check(f.editHomeBudget(b, "DELETE", cp+alloc, copied.Version, ""), 204, "")
	removed := f.homeDetail(b, cp)
	f.check(f.editHomeBudget(b, "DELETE", cp+alloc, removed.Version, ""), 404, "NOT_FOUND")
	f.check(f.editHomeBudget(b, "DELETE", cp, removed.Version, ""), 204, "")
	f.check(f.send("POST", homeBudgetPath(h.home.ID), b.token, "home-budget-2027-01", `{"period":"2027-01","copyFromPrevious":true}`), 404, "NOT_FOUND")
	var edits, memberWrites int
	err := f.owner.QueryRow(t.Context(), `SELECT count(*) FILTER(WHERE action='BUDGET_LIMIT_UPDATED'), count(*) FILTER(WHERE actor_user_id=$2 AND action<>'BUDGET_LIMIT_UPDATED') FROM amuniva.audit_events WHERE resource_type='BUDGET' AND space_id=$1`, h.home.ID, b.user).Scan(&edits, &memberWrites)
	if err != nil || edits != 1 || memberWrites != 5 {
		t.Fatalf("unexpected audit counts %d %d %v", edits, memberWrites, err)
	}
}

func TestHouseholdBudgetSpendingAndFormerMembers(t *testing.T) {
	h := newProjectionHousehold(t, "budget-consumption")
	f, a, b := h.f, h.payer, h.participant
	f.exec("UPDATE amuniva.users SET display_name='Former fixture' WHERE id=$1", b.user)
	first := h.share(t, "first", "2026-11-01")
	otherMonth := h.share(t, "outside", "2026-10-31")
	second := h
	second.payer, second.participant = b, a
	second.payerCat, second.partnerCat = h.partnerCat, h.payerCat
	second.payerCard = f.account(b, "CREDIT_CARD", "0")
	another := second.share(t, "second", "2026-11-30")
	f.movement(a, "personal-only", "EXPENSE", h.payerCard, "", h.payerCat, "123.45", "2026-11-08")
	d := f.createHomeBudget(a, h.home.ID, "2026-11", false)
	p := homeBudgetPath(h.home.ID) + "/" + d.ID
	if d.Totals.Spent != "200.00" || d.Unbudgeted.Spent != "200.00" || len(d.Uncategorized) != 2 {
		t.Fatal("wrong unclassified spending")
	}
	formerIndex := slices.IndexFunc(d.Uncategorized, func(c planning.Contribution) bool { return c.DisplayName == "Former fixture" })
	if formerIndex < 0 || len(d.Uncategorized[formerIndex].MemberKey) != 64 || d.Uncategorized[0].MemberKey == d.Uncategorized[1].MemberKey {
		t.Fatal("missing or duplicate membership key")
	}
	memberKey := d.Uncategorized[formerIndex].MemberKey
	cat := d.Categories[0].ID
	assign := fmt.Sprintf(`{"categoryId":%q}`, cat)
	f.check(f.editHomeBudget(b, "PUT", p+"/expenses/"+otherMonth, d.Version, assign), 404, "NOT_FOUND")
	f.check(f.editHomeBudget(b, "PUT", p+"/expenses/"+first, d.Version, fmt.Sprintf(`{"categoryId":%q}`, h.payerCat)), 404, "NOT_FOUND")
	f.check(f.editHomeBudget(a, "PUT", p+"/allocations/"+cat, d.Version, `{"amount":"125.50"}`), 204, "")
	for _, id := range []string{first, another} {
		f.check(f.editHomeBudget(b, "PUT", p+"/expenses/"+id, f.homeDetail(b, p).Version, assign), 204, "")
	}
	d = f.homeDetail(b, p)
	if len(d.Allocations) != 1 || d.Allocations[0].Available != "-74.50" || d.Categories[0].Spent != "200.00" || d.Unbudgeted.Spent != "0.00" || len(d.Categories[0].Contributions) != 2 || !slices.Contains(d.Contributions, planning.Contribution{MemberKey: memberKey, DisplayName: "Former fixture", Paid: "100.00"}) || !slices.Equal(d.Contributions, d.Categories[0].Contributions) {
		t.Fatal("payment attribution must ignore 40/60 shares")
	}
	w := f.send("GET", p, b.token, "", "")
	checkPrivacySentinels(t, w, []string{a.space, b.space, a.user, b.user, h.payerCard, second.payerCard, h.payerCat, h.partnerCat, "123.45", "@example.test", "Compra first"})
	f.check(f.send("POST", h.path+"/"+first+"/commands", a.token, "void-first", `{"action":"VOID"}`), 200, "")
	if f.homeDetail(b, p).Totals.Spent != "100.00" {
		t.Fatal("VOIDING still counted")
	}
	f.check(f.send("POST", h.path+"/"+first+"/commands", b.token, "finish-void", `{"action":"CONFIRM_VOID"}`), 200, "")
	principal, err := identity.New(f.runtime, 0).ValidateSession(t.Context(), b.token)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := spaces.New(f.runtime).Authorize(t.Context(), principal, planning.ParseID(h.home.ID))
	if err != nil {
		t.Fatal(err)
	}
	f.check(f.send("DELETE", privacySpacePrefix+h.home.ID+"/members/"+b.user, a.token, "", ""), 204, "")
	// Simulate removal after the middleware authorized the request.
	service := planning.New(f.runtime, time.Now)
	edit := planning.HouseholdEdit{ID: planning.ParseID(d.ID), Version: planning.ParseID(d.Version)}
	if _, err := service.GetHousehold(t.Context(), stale, edit.ID); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("stale read grant: %v", err)
	}
	if err := service.DeleteHouseholdBudget(t.Context(), stale, edit); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("stale write grant: %v", err)
	}
	f.check(f.send("GET", p, b.token, "", ""), 404, "NOT_FOUND")
	f.check(f.editHomeBudget(b, "DELETE", p, d.Version, ""), 404, "NOT_FOUND")
	f.check(f.send("POST", homeBudgetPath(h.home.ID), b.token, "after-removal", `{"period":"2026-12"}`), 404, "NOT_FOUND")
	w = f.send("GET", p, a.token, "", "")
	checkPrivacySentinels(t, w, []string{"Former fixture", memberKey, b.user, b.space, h.partnerCat})
	d = f.homeDetail(a, p)
	if d.Totals.Spent != "100.00" || len(d.Contributions) != 1 || !d.Contributions[0].Former || d.Contributions[0].MemberKey != "" || !d.Categories[0].Contributions[0].Former {
		t.Fatal("missing anonymous former payer")
	}
}

func TestHouseholdBudgetRefund(t *testing.T) {
	h := newRefundFixture(t)
	oct := h.f.createHomeBudget(h.payer, h.home.ID, "2026-10", false)
	nov := h.f.createHomeBudget(h.participant, h.home.ID, "2026-11", false)
	if oct.Totals.Spent != "100.00" || nov.Totals.Spent != "-20.00" || nov.Contributions[0].Paid != "-20.00" {
		t.Fatal("reimbursement or signed adjustment miscounted")
	}
	h.voidRefund()
	if h.f.homeDetail(h.payer, homeBudgetPath(h.home.ID)+"/"+nov.ID).Totals.Spent != "0.00" {
		t.Fatal("voided refund counted")
	}
}
