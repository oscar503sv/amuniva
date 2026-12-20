//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestSettledSharedExpenseAdjustments(t *testing.T) {
	f := newBudgetFixture(t)
	payer, member, third := f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, payer, "adjustment-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	addHouseholdFixtureMember(f, home.ID, third.user, "MEMBER")
	root := "/api/v1/spaces/" + home.ID
	expenses := root + "/shared-expenses"
	payerAccount, memberAccount := f.account(payer, "BANK", "0"), f.account(member, "BANK", "0")
	payerCategory := f.category(payer, "EXPENSE", 0)
	memberCategory, thirdCategory := f.category(member, "EXPENSE", 0), f.category(third, "EXPENSE", 0)
	check := func() { assertHouseholdReconciliation(t, f, home.ID, payer, member, third) }
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra original","expenseDate":"2026-11-30","totalMinor":"120","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q},{"userId":%q}]}`,
		payer.user, payerAccount, payerCategory, payer.user, member.user, third.user)
	res := f.send("POST", expenses, payer.token, "original", body)
	f.check(res, 201, "")
	original := decodeBudgetFixture[struct{ ID string }](t, res).ID
	check()
	cmd := func(actor budgetUser, expense, key, action, category string, status int, reason string) {
		t.Helper()
		request := fmt.Sprintf(`{"action":%q}`, action)
		if category != "" {
			request = fmt.Sprintf(`{"action":%q,"categoryId":%q}`, action, category)
		}
		f.check(f.send("POST", expenses+"/"+expense+"/commands", actor.token, key, request), status, reason)
		check()
	}
	cmd(member, original, "accept-original", "ACCEPT", memberCategory, 200, "")
	cmd(third, original, "accept-original", "ACCEPT", thirdCategory, 200, "")

	paymentBody := func(amount string) string {
		return fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"effectiveDate":"2026-11-30","amountMinor":%q}`,
			payer.user, memberAccount, amount)
	}
	res = f.send("POST", root+"/reimbursements", member.token, "payment", paymentBody("20"))
	f.check(res, 201, "")
	check()
	payment := decodeBudgetFixture[struct{ ID string }](t, res).ID
	confirm := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, member.user, payerAccount)
	f.check(f.send("POST", root+"/reimbursements/"+payment+"/commands", payer.token, "confirm-original", confirm), 200, "")
	check()
	cmd(payer, original, "void-original", "VOID", "", 409, "SHARED_EXPENSE_STATE_CONFLICT")

	adjust := func(key, amount, rule string, code int, reason string) string {
		t.Helper()
		request := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Ajuste","expenseDate":"2026-11-30","deltaMinor":%q%s}`,
			payerAccount, payerCategory, amount, rule)
		response := f.send("POST", expenses+"/"+original+"/adjustments", payer.token, key, request)
		f.check(response, code, reason)
		check()
		if code != 201 {
			return ""
		}
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	net := func(want string) {
		t.Helper()
		response := f.send("GET", expenses+"/balances", member.token, "", "")
		f.check(response, 200, "")
		rows := decodeBudgetFixture[[]struct{ CounterpartyID, NetMinor string }](t, response)
		if want == "0" && len(rows) == 0 {
			return
		}
		if len(rows) != 1 || rows[0].CounterpartyID != payer.user || rows[0].NetMinor != want {
			t.Fatalf("member net = %+v, want %s", rows, want)
		}
	}
	positive := adjust("extra-charge", "30", "", 201, "")
	net("-20")
	cmd(member, positive, "accept-extra", "ACCEPT", memberCategory, 200, "")
	net("-30")
	cmd(third, positive, "dispute-extra", "REJECT", "", 200, "")
	net("-30")
	cmd(payer, positive, "void-extra", "VOID", "", 200, "")
	net("-30")
	cmd(member, positive, "reverse-extra", "CONFIRM_VOID", "", 200, "")
	net("-20")

	adjust("negative-total", "-121", "", 409, "SHARED_EXPENSE_STATE_CONFLICT")
	// Forty-one allocated to one member exceeds that member's original share.
	unequal := fmt.Sprintf(`,"splitMethod":"AMOUNTS","members":[{"userId":%q,"amountMinor":"41"},{"userId":%q,"amountMinor":"1"}]`, third.user, payer.user)
	adjust("negative-share", "-42", unequal, 409, "SHARED_EXPENSE_STATE_CONFLICT")
	negative := adjust("merchant-refund", "-24", "", 201, "")
	net("-20")
	detail := f.send("GET", expenses+"/"+negative, payer.token, "", "")
	f.check(detail, 200, "")
	record := decodeBudgetFixture[struct{ AdjustmentOf, DeltaMinor string }](t, detail)
	if record.AdjustmentOf != original || record.DeltaMinor != "-24" {
		t.Fatalf("unexpected adjustment details: %+v", record)
	}
	cmd(member, negative, "accept-refund", "ACCEPT", memberCategory, 200, "")
	net("-12")

	later := adjust("small-refund", "-15", "", 201, "")
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	paid := make(chan *httptest.ResponseRecorder, 1)
	accepted := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		ready <- struct{}{}
		<-start
		paid <- f.send("POST", root+"/reimbursements", member.token, "race-pay", paymentBody("12"))
	}()
	go func() {
		ready <- struct{}{}
		<-start
		request := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, memberCategory)
		accepted <- f.send("POST", expenses+"/"+later+"/commands", member.token, "race-adjustment", request)
	}()
	<-ready
	<-ready
	close(start)
	f.check(<-accepted, 200, "")
	paymentRace := <-paid
	if paymentRace.Code != 201 && paymentRace.Code != 409 {
		t.Fatalf("payment versus adjustment race returned %d", paymentRace.Code)
	}
	check()
	beforeVoid, afterVoid := "-7", "-12"
	if paymentRace.Code == 201 {
		id := decodeBudgetFixture[struct{ ID string }](t, paymentRace).ID
		f.check(f.send("POST", root+"/reimbursements/"+id+"/commands", payer.token, "confirm-race", confirm), 200, "")
		check()
		beforeVoid, afterVoid = "5", "0"
	}
	net(beforeVoid)
	cmd(payer, later, "void-refund", "VOID", "", 200, "")
	net(beforeVoid)
	cmd(member, later, "reverse-refund", "CONFIRM_VOID", "", 200, "")
	net(afterVoid)
}
