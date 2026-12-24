//go:build integration

package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestSharedExpenseConsumptionInBudgetsAndHistory(t *testing.T) {
	f := newBudgetFixture(t)
	payer, participant := f.register(), f.register()
	home := createHouseholdFixture(t, f, payer, "projection-household", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, participant.user, "MEMBER")
	path := "/api/v1/spaces/" + home.ID + "/shared-expenses"
	card := f.account(payer, "CREDIT_CARD", "0")
	payerCategory := f.category(payer, "EXPENSE", 0)
	participantCategory := f.category(participant, "EXPENSE", 1)
	payerBudget := f.create(payer, "projection-payer", `{"period":"2026-11","totalLimit":"200"}`)
	participantBudget := f.create(participant, "projection-participant", `{"period":"2026-11","totalLimit":"200"}`)
	f.check(f.send("PUT", payer.path()+"/budgets/"+payerBudget.ID+"/allocations/"+payerCategory, payer.token, "", `{"amount":"200"}`), 204, "")
	f.check(f.send("PUT", participant.path()+"/budgets/"+participantBudget.ID+"/allocations/"+participantCategory, participant.token, "", `{"amount":"200"}`), 204, "")

	assertBudget := func(payerSpent, participantSpent string) {
		t.Helper()
		for _, tc := range []struct {
			user                      budgetUser
			budgetID, category, spent string
		}{
			{payer, payerBudget.ID, payerCategory, payerSpent},
			{participant, participantBudget.ID, participantCategory, participantSpent},
		} {
			detail := f.detail(tc.user, tc.budgetID)
			if detail.Totals.Spent != tc.spent || len(detail.Allocations) != 1 ||
				detail.Allocations[0].CategoryID != tc.category || detail.Allocations[0].Spent != tc.spent ||
				detail.Unbudgeted.Spent != "0.00" {
				t.Fatalf("budget %s: total and category must be %s, got %+v", tc.budgetID, tc.spent, detail)
			}
		}
	}

	register := func(key, funding string) string {
		t.Helper()
		body := fmt.Sprintf(`{"payerId":%q,%s,"description":"Compra compartida","expenseDate":"2026-11-30",
			"totalMinor":"10000","splitMethod":"AMOUNTS","members":[{"userId":%q,"amountMinor":"4000"},{"userId":%q,"amountMinor":"6000"}]}`,
			payer.user, funding, payer.user, participant.user)
		response := f.send("POST", path, payer.token, key, body)
		f.check(response, 201, "")
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	command := func(user budgetUser, id, key, body string) {
		t.Helper()
		f.check(f.send("POST", path+"/"+id+"/commands", user.token, key, body), 200, "")
	}
	type page struct {
		Transactions []transactions.Movement
		NextCursor   *string
	}
	history := func(user budgetUser, suffix string) page {
		t.Helper()
		response := f.send("GET", user.path()+"/transactions"+suffix, user.token, "", "")
		f.check(response, 200, "")
		return decodeBudgetFixture[page](t, response)
	}
	find := func(user budgetUser, expenseID, kind string) transactions.Movement {
		t.Helper()
		rows := history(user, "").Transactions
		matches := slices.DeleteFunc(rows, func(m transactions.Movement) bool {
			return m.SharedExpense == nil || m.SharedExpense.ExpenseID != expenseID || m.Type != kind
		})
		if len(matches) != 1 {
			t.Fatalf("want one %s for %s, got %+v", kind, expenseID, matches)
		}
		return matches[0]
	}

	funding := fmt.Sprintf(`"accountId":%q,"categoryId":%q`, card, payerCategory)
	expense := register("card-projection", funding)
	assertBudget("40.00", "0.00")
	if len(history(participant, "").Transactions) != 0 {
		t.Fatal("pending share appeared in history")
	}

	command(participant, expense, "accept-projection", fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, participantCategory))
	assertBudget("40.00", "60.00")
	payerMovement, participantMovement := find(payer, expense, "EXPENSE"), find(participant, expense, "EXPENSE")
	event := f.createEvent(payer, "event")
	f.check(f.send("PUT", eventPath(payer, event.ID)+"/movements/"+payerMovement.ID, payer.token, "", ""), 409, "EVENT_EXPENSE_SHARED")
	if payerMovement.Amount != "40.00" || payerMovement.AccountID != card ||
		participantMovement.Amount != "60.00" || participantMovement.AccountID != "" ||
		participantMovement.CategoryID == nil || *participantMovement.CategoryID != participantCategory ||
		participantMovement.SharedExpense.HouseholdID != home.ID || participantMovement.EffectiveDate != "2026-11-30" {
		t.Fatalf("wrong personal history: payer %+v participant %+v", payerMovement, participantMovement)
	}
	for _, check := range []struct {
		suffix string
		count  int
	}{
		{"?categoryId=" + participantCategory, 1},
		{"?categoryId=" + payerCategory, 0},
		{"?accountId=" + card, 0},
	} {
		if got := len(history(participant, check.suffix).Transactions); got != check.count {
			t.Fatalf("history %s returned %d movements, want %d", check.suffix, got, check.count)
		}
	}
	// Only the payer has a funding account; the filter matches it for the payer alone.
	if got := history(payer, "?accountId="+card).Transactions; len(got) != 1 || got[0].ID != payerMovement.ID {
		t.Fatalf("payer account filter should return the funded share, got %+v", got)
	}
	if got := history(payer, "?accountId="+card+"&categoryId="+participantCategory).Transactions; len(got) != 0 {
		t.Fatalf("category filter must not match another owner's category: %+v", got)
	}
	own := f.send("GET", participant.path()+"/transactions/"+participantMovement.ID, participant.token, "", "")
	f.check(own, 200, "")
	if !strings.Contains(own.Body.String(), `"accountId":null`) {
		t.Fatal("a participant must not expose a financial account")
	}
	checkPrivacySentinels(t, own, []string{card, payerCategory, payer.space, payerMovement.ID})
	f.check(f.send("GET", payer.path()+"/transactions/"+participantMovement.ID, payer.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", payer.path()+"/budgets/"+participantBudget.ID, payer.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", participant.path()+"/budgets/"+participantBudget.ID, payer.token, "", ""), 404, "NOT_FOUND")
	activity := f.send("GET", participant.path()+"/shared-expense-activity", participant.token, "", "")
	f.check(activity, 200, "")
	items := decodeBudgetFixture[struct{ Items []struct{ MovementID string } }](t, activity).Items
	if len(items) != 1 || items[0].MovementID != participantMovement.ID {
		t.Fatal("history and legacy activity should identify the same journal movement")
	}

	cash := f.account(payer, "BANK", "0")
	ordinary := f.movement(payer, "ordinary-projection", "EXPENSE", cash, "", payerCategory, "1", "2026-11-30")
	older := f.movement(payer, "older-projection", "INCOME", cash, "", "", "1", "2026-11-29")
	first := history(payer, "?limit=1")
	if len(first.Transactions) != 1 || first.Transactions[0].ID != ordinary.ID || first.NextCursor == nil {
		t.Fatalf("unexpected first merged page: %+v", first)
	}
	next := history(payer, "?limit=1&cursor="+*first.NextCursor)
	if len(next.Transactions) != 1 || next.Transactions[0].ID != payerMovement.ID || next.NextCursor == nil {
		t.Fatalf("unexpected second merged page: %+v", next)
	}
	last := history(payer, "?limit=1&cursor="+*next.NextCursor)
	if len(last.Transactions) != 1 || last.Transactions[0].ID != older.ID || last.NextCursor != nil {
		t.Fatalf("unexpected third merged page: %+v", last)
	}

	command(payer, expense, "void-projection", `{"action":"VOID"}`)
	assertBudget("1.00", "60.00")
	reversal := find(payer, expense, "REVERSAL")
	original := find(payer, expense, "EXPENSE")
	if reversal.ReversalOf == nil || *reversal.ReversalOf != payerMovement.ID ||
		original.ReversedBy == nil || *original.ReversedBy != reversal.ID {
		t.Fatal("shared movement reversal is not auditable in history")
	}
	command(participant, expense, "confirm-void-projection", `{"action":"CONFIRM_VOID"}`)
	assertBudget("1.00", "0.00")
	find(participant, expense, "REVERSAL")

	// Without an external-payment option the payer's share always counts: a pending
	// expense already weighs on the payer budget, a dispute keeps it, and only voiding
	// it takes the payer movement back.
	rejected := register("rejected-projection", funding)
	assertBudget("41.00", "0.00")
	find(payer, rejected, "EXPENSE")
	command(participant, rejected, "reject-projection", `{"action":"REJECT"}`)
	assertBudget("41.00", "0.00") // a dispute does not take back the payer's own consumption
	command(payer, rejected, "void-rejected-projection", `{"action":"VOID"}`)
	assertBudget("1.00", "0.00")
	funded := register("funded-projection", funding)
	assertBudget("41.00", "0.00")
	command(participant, funded, "accept-funded-projection", fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, participantCategory))
	assertBudget("41.00", "60.00")
	if got := find(payer, funded, "EXPENSE"); got.Amount != "40.00" || got.AccountID != card {
		t.Fatalf("the payer share must always have its own entry and account: %+v", got)
	}
	find(participant, funded, "EXPENSE")

	// The database facades reject any space/actor pair other than the active owner
	// of that personal space, so a household or another member never sees a share.
	outsider := f.register()
	for _, tc := range []struct {
		name         string
		space, actor string
		want         int
	}{
		{"owner", participant.space, participant.user, 1},
		{"payer reading participant space", participant.space, payer.user, 0},
		{"participant reading payer space", payer.space, participant.user, 0},
		{"outsider reading participant space", participant.space, outsider.user, 0},
		{"household space", home.ID, participant.user, 0},
	} {
		var movements, consumption int
		err := f.runtime.QueryRow(t.Context(), `
			SELECT (SELECT count(*) FROM amuniva.read_shared_expense_movements($1::uuid, $2::uuid, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 100)),
			       (SELECT count(*) FROM amuniva.get_shared_expense_budget_consumption($1::uuid, $2::uuid, DATE '2026-11-01', DATE '2026-12-01'))`,
			tc.space, tc.actor).Scan(&movements, &consumption)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if (tc.want == 0 && (movements != 0 || consumption != 0)) || (tc.want > 0 && (movements == 0 || consumption == 0)) {
			t.Fatalf("%s: got %d movements and %d consumption rows, want visible=%v", tc.name, movements, consumption, tc.want > 0)
		}
	}
}

type projectionHousehold struct {
	f                    budgetFixture
	home                 householdResponse
	payer, participant   budgetUser
	payerCat, partnerCat string
	payerCard            string
	path                 string
}

func newProjectionHousehold(t *testing.T, key string) projectionHousehold {
	t.Helper()
	f := newBudgetFixture(t)
	payer, participant := f.register(), f.register()
	home := createHouseholdFixture(t, f, payer, key, `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, participant.user, "MEMBER")
	return projectionHousehold{
		f: f, home: home, payer: payer, participant: participant,
		payerCat: f.category(payer, "EXPENSE", 0), partnerCat: f.category(participant, "EXPENSE", 1),
		payerCard: f.account(payer, "CREDIT_CARD", "0"),
		path:      "/api/v1/spaces/" + home.ID + "/shared-expenses",
	}
}

// share registers an expense dated date where the payer's share, funded by the
// payer's card, is 40 and the participant's is 60, and the participant accepts it. It returns the expense ID.
func (h projectionHousehold) share(t *testing.T, key, date string) string {
	t.Helper()
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra %s","expenseDate":%q,
		"totalMinor":"10000","splitMethod":"AMOUNTS","members":[{"userId":%q,"amountMinor":"4000"},{"userId":%q,"amountMinor":"6000"}]}`,
		h.payer.user, h.payerCard, h.payerCat, key, date, h.payer.user, h.participant.user)
	response := h.f.send("POST", h.path, h.payer.token, key, body)
	h.f.check(response, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, response).ID
	h.f.check(h.f.send("POST", h.path+"/"+id+"/commands", h.participant.token, key+"-accept",
		fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, h.partnerCat)), 200, "")
	return id
}

type historyPage struct {
	Transactions []transactions.Movement
	NextCursor   *string
}

func (h projectionHousehold) history(t *testing.T, user budgetUser, suffix string) historyPage {
	t.Helper()
	response := h.f.send("GET", user.path()+"/transactions"+suffix, user.token, "", "")
	h.f.check(response, 200, "")
	return decodeBudgetFixture[historyPage](t, response)
}

func TestSharedExpenseHistoryPagesSameDayWithoutLossOrDuplicates(t *testing.T) {
	h := newProjectionHousehold(t, "paging-household")
	f := h.f
	for _, key := range []string{"paging-a", "paging-b", "paging-c", "paging-d"} {
		h.share(t, key, "2026-11-30")
	}
	cash := f.account(h.participant, "BANK", "0")
	f.movement(h.participant, "paging-ordinary-1", "EXPENSE", cash, "", h.partnerCat, "1", "2026-11-30")
	f.movement(h.participant, "paging-ordinary-2", "EXPENSE", cash, "", h.partnerCat, "2", "2026-11-30")
	f.movement(h.participant, "paging-older", "INCOME", cash, "", "", "1", "2026-11-29")

	want := h.history(t, h.participant, "?limit=100")
	if len(want.Transactions) != 7 || want.NextCursor != nil {
		t.Fatalf("expected 7 movements in one page, got %d", len(want.Transactions))
	}
	for _, limit := range []int{1, 2, 3, 4} {
		var got []string
		suffix := fmt.Sprintf("?limit=%d", limit)
		for pages := 0; ; pages++ {
			page := h.history(t, h.participant, suffix)
			for _, m := range page.Transactions {
				got = append(got, m.ID)
			}
			if page.NextCursor == nil {
				break
			}
			if pages > 10 {
				t.Fatalf("limit %d never ended", limit)
			}
			suffix = fmt.Sprintf("?limit=%d&cursor=%s", limit, *page.NextCursor)
		}
		wantIDs := make([]string, len(want.Transactions))
		for i, m := range want.Transactions {
			wantIDs[i] = m.ID
		}
		if !slices.Equal(got, wantIDs) {
			t.Fatalf("limit %d paged differently from the full list:\n got %v\nwant %v", limit, got, wantIDs)
		}
	}
}

func TestSharedExpenseHistoryCursorsAreOwnerScoped(t *testing.T) {
	h := newProjectionHousehold(t, "cursor-household")
	f := h.f
	id := h.share(t, "cursor-share", "2026-11-30")
	h.share(t, "cursor-share-2", "2026-11-29")
	first := h.history(t, h.participant, "?limit=1")
	if len(first.Transactions) != 1 || first.Transactions[0].SharedExpense == nil ||
		first.Transactions[0].SharedExpense.ExpenseID != id || first.NextCursor == nil {
		t.Fatalf("expected the newest share first with a cursor: %+v", first)
	}
	shared, cursor := first.Transactions[0], "&cursor="+*first.NextCursor
	// Another user's shared movement is not a valid cursor and is indistinguishable
	// from a malformed one.
	for name, user := range map[string]budgetUser{"payer": h.payer, "outsider": f.register()} {
		foreign := f.send("GET", user.path()+"/transactions?limit=1"+cursor, user.token, "", "")
		f.check(foreign, 400, "VALIDATION_FAILED")
		malformed := f.send("GET", user.path()+"/transactions?limit=1&cursor=invalid", user.token, "", "")
		f.check(malformed, 400, "VALIDATION_FAILED")
		if foreign.Body.String() != malformed.Body.String() {
			t.Fatalf("%s: a foreign cursor differs from a malformed one:\n%s\n%s", name, foreign.Body, malformed.Body)
		}
		checkPrivacySentinels(t, foreign, []string{shared.ID, id, h.home.ID, h.participant.space})
	}
	next := f.send("GET", h.participant.path()+"/transactions?limit=1"+cursor, h.participant.token, "", "")
	f.check(next, 200, "")
}

func TestSharedExpenseBudgetUsesCivilExpenseDateAcrossTimeZones(t *testing.T) {
	h := newProjectionHousehold(t, "timezone-household")
	f := h.f
	// The fixture clock is 2026-12-01 00:30 UTC: it is already December in Tokyo
	// but still 30 November in El Salvador, where the participant lives.
	f.exec("UPDATE amuniva.users SET time_zone = 'Asia/Tokyo' WHERE id = $1", h.payer.user)
	f.exec("UPDATE amuniva.users SET time_zone = 'Pacific/Honolulu' WHERE id = $1", h.participant.user)

	november := f.create(h.participant, "timezone-november", `{"period":"2026-11","totalLimit":"200"}`)
	december := f.create(h.participant, "timezone-december", `{"period":"2026-12","totalLimit":"200"}`)
	for _, budget := range []string{november.ID, december.ID} {
		f.check(f.send("PUT", h.participant.path()+"/budgets/"+budget+"/allocations/"+h.partnerCat, h.participant.token, "", `{"amount":"200"}`), 204, "")
	}
	h.share(t, "timezone-first-of-month", "2026-12-01")
	if got := f.detail(h.participant, november.ID).Totals.Spent; got != "0.00" {
		t.Fatalf("a 1 December expense counted in November: %s", got)
	}
	if got := f.detail(h.participant, december.ID).Totals.Spent; got != "60.00" {
		t.Fatalf("a 1 December expense did not count in December: %s", got)
	}
	h.share(t, "timezone-last-of-month", "2026-11-30")
	if got := f.detail(h.participant, november.ID).Totals.Spent; got != "60.00" {
		t.Fatalf("a 30 November expense did not count in November: %s", got)
	}
	if got := f.detail(h.participant, december.ID).Totals.Spent; got != "60.00" {
		t.Fatalf("a 30 November expense counted in December: %s", got)
	}
	moved := h.history(t, h.participant, "?from=2026-12-01&to=2026-12-01").Transactions
	if len(moved) != 1 || moved[0].EffectiveDate != "2026-12-01" {
		t.Fatalf("history ignores the civil expense date: %+v", moved)
	}
}

func TestSharedExpenseHistoryAndBudgetSurviveLeavingTheHousehold(t *testing.T) {
	h := newProjectionHousehold(t, "leave-household")
	f := h.f
	budget := f.create(h.participant, "leave-budget", `{"period":"2026-11","totalLimit":"200"}`)
	f.check(f.send("PUT", h.participant.path()+"/budgets/"+budget.ID+"/allocations/"+h.partnerCat, h.participant.token, "", `{"amount":"200"}`), 204, "")
	id := h.share(t, "leave-share", "2026-11-30")

	f.check(f.send("DELETE", "/api/v1/spaces/"+h.home.ID+"/members/"+h.participant.user, h.payer.token, "", ""), 204, "")
	f.check(f.send("GET", h.path+"/"+id, h.participant.token, "", ""), 404, "NOT_FOUND")

	rows := h.history(t, h.participant, "").Transactions
	if len(rows) != 1 || rows[0].SharedExpense == nil || rows[0].SharedExpense.ExpenseID != id || rows[0].Amount != "60.00" {
		t.Fatalf("own history lost after leaving the household: %+v", rows)
	}
	f.check(f.send("GET", h.participant.path()+"/transactions/"+rows[0].ID, h.participant.token, "", ""), 200, "")
	if got := f.detail(h.participant, budget.ID).Totals.Spent; got != "60.00" {
		t.Fatalf("budget lost the share after leaving the household: %s", got)
	}
	// The payer's history never exposes the departed participant's entry.
	for _, m := range h.history(t, h.payer, "").Transactions {
		if m.ID == rows[0].ID {
			t.Fatal("payer history exposes the participant movement")
		}
	}
}
