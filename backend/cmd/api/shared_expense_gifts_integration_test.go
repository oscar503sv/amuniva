//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSharedExpenseGiftAfterDeparture(t *testing.T) {
	f := newBudgetFixture(t)
	payer, participant, third := f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, payer, "gift-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, participant.user, "MEMBER")
	addHouseholdFixtureMember(f, home.ID, third.user, "MEMBER")
	root := "/api/v1/spaces/" + home.ID
	payerAccount := f.account(payer, "BANK", "0")
	payerCategory := f.category(payer, "EXPENSE", 0)
	participantAccount := f.account(participant, "BANK", "0")
	participantCategory := f.category(participant, "EXPENSE", 0)
	check := func() { assertHouseholdReconciliation(t, f, home.ID, payer, participant, third) }
	create := func(target budgetUser, policy, key string) string {
		t.Helper()
		body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"gift-expense-sentinel","expenseDate":"2026-11-30","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q,"settlementPolicy":%q}]}`,
			payer.user, payerAccount, payerCategory, payer.user, target.user, policy)
		res := f.send("POST", root+"/shared-expenses", payer.token, key, body)
		f.check(res, 201, "")
		check()
		return decodeBudgetFixture[struct{ ID string }](t, res).ID
	}
	accept := func(user budgetUser, category, expense, key string, expected int, reason string) {
		t.Helper()
		body := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, category)
		f.check(f.send("POST", root+"/shared-expenses/"+expense+"/commands", user.token, key, body), expected, reason)
		check()
	}
	fromStart := create(third, "NO_REIMBURSEMENT", "gift-at-registration")
	accept(third, f.category(third, "EXPENSE", 0), fromStart, "invalid-accept", 409, "SHARED_EXPENSE_STATE_CONFLICT")
	expense := create(participant, "REIMBURSE", "fund")
	accept(participant, participantCategory, expense, "accept", 200, "")

	payment := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"effectiveDate":"2026-11-30","amountMinor":"50"}`, payer.user, participantAccount)
	gift := fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, participant.user, payerCategory)
	giftPath := root + "/shared-expenses/" + expense + "/gift"
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	paid := make(chan *httptest.ResponseRecorder, 1)
	gifted := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		ready <- struct{}{}
		<-start
		paid <- f.send("POST", root+"/reimbursements", participant.token, "race-payment", payment)
	}()
	go func() {
		ready <- struct{}{}
		<-start
		gifted <- f.send("POST", giftPath, payer.token, "race-gift", gift)
	}()
	<-ready
	<-ready
	close(start)
	paymentResponse, giftResponse := <-paid, <-gifted
	switch {
	case paymentResponse.Code == 201:
		f.check(giftResponse, 409, "SHARED_EXPENSE_STATE_CONFLICT")
		id := decodeBudgetFixture[struct{ ID string }](t, paymentResponse).ID
		cancel := fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, payer.user)
		f.check(f.send("POST", root+"/reimbursements/"+id+"/commands", participant.token, "cancel", cancel), 200, "")
	case giftResponse.Code == 204:
		f.check(paymentResponse, 404, "NOT_FOUND")
	default:
		t.Fatalf("payment and gift race returned %d and %d", paymentResponse.Code, giftResponse.Code)
	}
	check()
	f.check(f.send("DELETE", root+"/membership", participant.token, "", ""), 204, "")
	if giftResponse.Code != 204 {
		f.check(f.send("POST", giftPath, payer.token, "after-departure", gift), 204, "")
	}
	check()
	var consumption int64
	budgetConsumption := func(want int64) {
		t.Helper()
		if err := f.runtime.QueryRow(t.Context(), `
			SELECT coalesce(sum(amount_minor), 0)::bigint FROM amuniva.get_shared_expense_budget_consumption(
			    $1, $2, DATE '2026-11-01', DATE '2026-12-01'
			)`, participant.space, participant.user).Scan(&consumption); err != nil || consumption != want {
			t.Fatalf("participant consumption = %d, want %d, error = %v", consumption, want, err)
		}
	}
	budgetConsumption(50)
	inboxPath := "/api/v1/me/shared-expense-inbox"
	inbox := f.send("GET", inboxPath, participant.token, "", "")
	f.check(inbox, 200, "")
	checkPrivacySentinels(t, inbox, []string{payerAccount, payerCategory, "gift-expense-sentinel"})
	items := decodeBudgetFixture[struct {
		Items []struct{ Action, ExpenseID string }
	}](t, inbox).Items
	if len(items) != 1 || items[0].Action != "GIFT_CONFIRMATION" || items[0].ExpenseID != expense {
		t.Fatalf("expected gift confirmation in personal inbox, got %+v", items)
	}
	confirm := inboxPath + "/" + home.ID + "/" + expense + "/confirm-gift"
	func() {
		tx, err := f.owner.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if _, err := tx.Exec(t.Context(), "SELECT amuniva.lock_household($1)", home.ID); err != nil {
			t.Fatal(err)
		}
		missing := inboxPath + "/" + home.ID + "/" + privacyMissingID + "/confirm-gift"
		checkPrivacy404(t, f, f.send("POST", confirm, third.token, "foreign", ""),
			f.send("POST", missing, third.token, "missing", ""))
	}()
	f.check(f.send("POST", confirm, participant.token, "confirm", ""), 204, "")
	f.check(f.send("POST", confirm, participant.token, "confirm", ""), 204, "")
	f.check(f.send("POST", confirm, participant.token, "confirm-again", ""), 409, "SHARED_EXPENSE_STATE_CONFLICT")
	assertLifecycleAudit(t, f, home.ID, expense, "SHARED_EXPENSE_GIFT_MARKED", payer.user, participant.user, "")
	assertLifecycleAudit(t, f, home.ID, expense, "SHARED_EXPENSE_GIFT_CONFIRMED", participant.user, payer.user, "")
	assertOrdinaryHouseholdReversalBlocked(t, f, `
		SELECT gift.payer_entry_id FROM amuniva.shared_expense_gifts AS gift
		JOIN amuniva.shared_expenses AS e ON e.id = gift.expense_id WHERE e.public_id = $1`, expense)
	budgetConsumption(0)
	check()
}

func TestGiftSettlementActionsMatchCommands(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	path := f.expensePath(f.original)
	checkAction := func(actor, participant budgetUser, want string) {
		t.Helper()
		response := f.send("GET", path, actor.token, "", "")
		f.check(response, 200, "")
		detail := decodeBudgetFixture[struct {
			Allocations []struct {
				UserID                   string
				AllowedSettlementActions []string
			}
		}](t, response)
		for _, allocation := range detail.Allocations {
			if allocation.UserID == participant.user {
				if allocation.AllowedSettlementActions == nil || strings.Join(allocation.AllowedSettlementActions, ",") != want {
					t.Fatalf("allocation actions = %v, want %q", allocation.AllowedSettlementActions, want)
				}
				return
			}
		}
		t.Fatalf("missing participant allocation: %+v", detail)
	}
	list := f.send("GET", "/api/v1/spaces/"+f.home+"/shared-expenses", f.payer.token, "", "")
	f.check(list, 200, "")
	page := decodeBudgetFixture[struct {
		Items []struct {
			Allocations []struct{ AllowedSettlementActions []string }
		}
	}](t, list)
	if len(page.Items) != 1 || len(page.Items[0].Allocations) != 3 {
		t.Fatalf("unexpected expense page: %+v", page)
	}
	for _, allocation := range page.Items[0].Allocations {
		if allocation.AllowedSettlementActions == nil || len(allocation.AllowedSettlementActions) != 0 {
			t.Fatalf("list allocation must return an empty array: %+v", allocation)
		}
	}

	checkAction(f.payer, f.member, "FORGIVE")
	checkAction(f.member, f.member, "")

	f.accept(f.member, f.original, "accept")
	payment := f.registerPayment()
	checkAction(f.payer, f.member, "")
	checkAction(f.payer, f.third, "FORGIVE")
	gift := fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, f.member.user, f.payerCategory)
	f.check(f.send("POST", path+"/gift", f.payer.token, "paid", gift), 409, "SHARED_EXPENSE_STATE_CONFLICT")

	cancel := fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.payer.user)
	f.check(f.send("POST", payment, f.member.token, "cancel", cancel), 200, "")
	checkAction(f.payer, f.member, "FORGIVE")
	f.check(f.send("POST", path+"/gift", f.payer.token, "gift", gift), 204, "")
	checkAction(f.payer, f.member, "")
	f.check(f.send("POST", path+"/gift", f.payer.token, "already-gifted", gift), 409, "SHARED_EXPENSE_STATE_CONFLICT")
}
