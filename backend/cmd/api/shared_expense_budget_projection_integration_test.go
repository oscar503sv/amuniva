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

	funding := fmt.Sprintf(`"accountId":%q,"categoryId":%q,"externalPayment":false`, card, payerCategory)
	expense := register("card-projection", funding)
	assertBudget("40.00", "0.00")
	if len(history(participant, "").Transactions) != 0 {
		t.Fatal("pending share appeared in history")
	}

	command(participant, expense, "accept-projection", fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, participantCategory))
	assertBudget("40.00", "60.00")
	payerMovement, participantMovement := find(payer, expense, "EXPENSE"), find(participant, expense, "EXPENSE")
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

	rejected := register("external-rejected-projection", `"externalPayment":true`)
	command(participant, rejected, "reject-projection", `{"action":"REJECT"}`)
	assertBudget("1.00", "0.00")
	external := register("external-projection", `"externalPayment":true`)
	command(participant, external, "accept-external-projection", fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, participantCategory))
	assertBudget("1.00", "60.00")
	find(participant, external, "EXPENSE")
	if slices.ContainsFunc(history(payer, "").Transactions, func(m transactions.Movement) bool {
		return m.SharedExpense != nil && m.SharedExpense.ExpenseID == external
	}) {
		t.Fatal("external payment created a personal movement for the payer")
	}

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
