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
	checkInbox := func(id, delta, share, total, absoluteShare string) {
		t.Helper()
		for _, item := range contractInbox(t, f, member, "") {
			if item.ExpenseID != id {
				continue
			}
			if item.AdjustmentOf != original || item.DeltaMinor != delta || item.AllocationDeltaMinor != share ||
				item.TotalMinor != total || item.AllocationMinor == nil || *item.AllocationMinor != absoluteShare {
				t.Fatalf("unexpected adjustment inbox item: %+v", item)
			}
			return
		}
		t.Fatalf("adjustment %s missing from inbox", id)
	}
	positive := adjust("extra-charge", "30", "", 201, "")
	checkInbox(positive, "30", "10", "30", "10")
	assertLifecycleAudit(t, f, home.ID, positive, "SHARED_EXPENSE_ADJUSTMENT_REGISTERED", payer.user, "", original)
	adjust("cannot-use-unaccepted-positive", "-150", "", 409, "SHARED_EXPENSE_STATE_CONFLICT")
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
	checkInbox(negative, "-24", "-8", "24", "8")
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

func FuzzSharedExpenseRefundFloor(fuzz *testing.F) {
	fuzz.Add(uint8(0), uint8(39))
	fuzz.Add(uint8(0), uint8(79))
	fuzz.Add(uint8(1), uint8(119))
	fuzz.Add(uint8(2), uint8(80))
	fuzz.Add(uint8(3), uint8(79))
	fuzz.Fuzz(func(t *testing.T, inputState, inputAmount uint8) {
		state := inputState % 4
		amount := int(inputAmount%160) + 1
		f := newBudgetFixture(t)
		payer, member, third := f.register(), f.register(), f.register()
		home := createHouseholdFixture(t, f, payer, "refund-floor-home", `{"name":"Casa"}`)
		addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
		addHouseholdFixtureMember(f, home.ID, third.user, "MEMBER")
		root := "/api/v1/spaces/" + home.ID
		expenses := root + "/shared-expenses"
		payerAccount, payerCategory := f.account(payer, "BANK", "0"), f.category(payer, "EXPENSE", 0)
		memberAccount, memberCategory := f.account(member, "BANK", "0"), f.category(member, "EXPENSE", 0)
		body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Original","expenseDate":"2026-11-30","totalMinor":"120","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q},{"userId":%q}]}`,
			payer.user, payerAccount, payerCategory, payer.user, member.user, third.user)
		expense := f.send("POST", expenses, payer.token, "original", body)
		f.check(expense, 201, "")
		id := decodeBudgetFixture[struct{ ID string }](t, expense).ID
		original := expenses + "/" + id
		accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, memberCategory)
		f.check(f.send("POST", original+"/commands", member.token, "accept", accept), 200, "")
		payment := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"20","effectiveDate":"2026-11-30"}`,
			payer.user, memberAccount)
		pay := f.send("POST", root+"/reimbursements", member.token, "pay", payment)
		f.check(pay, 201, "")
		paymentID := decodeBudgetFixture[struct{ ID string }](t, pay).ID
		confirm := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, member.user, payerAccount)
		f.check(f.send("POST", root+"/reimbursements/"+paymentID+"/commands", payer.token, "confirm", confirm), 200, "")

		switch state {
		case 1:
			f.check(f.send("POST", original+"/commands", third.token, "reject", `{"action":"REJECT"}`), 200, "")
			f.check(f.send("POST", original+"/commands", payer.token, "void", `{"action":"VOID"}`), 409, "SHARED_EXPENSE_STATE_CONFLICT")
		case 2:
			gift := fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, third.user, payerCategory)
			f.check(f.send("POST", original+"/gift", payer.token, "gift", gift), 204, "")
		case 3:
			thirdAccept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(third, "EXPENSE", 0))
			f.check(f.send("POST", original+"/commands", third.token, "accept", thirdAccept), 200, "")
			f.check(f.send("DELETE", root+"/membership", third.token, "", ""), 204, "")
			manual := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Manual","expenseDate":"2026-11-30","deltaMinor":"-1","splitMethod":"AMOUNTS","members":[{"userId":%q,"amountMinor":"1"}]}`,
				payerAccount, payerCategory, third.user)
			f.check(f.send("POST", original+"/adjustments", payer.token, "manual-third", manual), 400, "VALIDATION_FAILED")
		}
		assertHouseholdReconciliation(t, f, home.ID, payer, member, third)

		extra := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Extra pendiente","expenseDate":"2026-11-30","deltaMinor":"30"}`, payerAccount, payerCategory)
		positive := f.send("POST", original+"/adjustments", payer.token, "pending-extra", extra)
		f.check(positive, 201, "")
		extraID := decodeBudgetFixture[struct{ ID string }](t, positive).ID
		refund := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Devolución","expenseDate":"2026-11-30","deltaMinor":"-%d"}`, payerAccount, payerCategory, amount)
		result := f.send("POST", original+"/adjustments", payer.token, "refund", refund)
		if amount > 80 {
			f.check(result, 409, "SHARED_EXPENSE_STATE_CONFLICT")
		} else {
			f.check(result, 201, "")
			refundID := decodeBudgetFixture[struct{ ID string }](t, result).ID
			if amount > 1 {
				f.check(f.send("POST", expenses+"/"+refundID+"/commands", member.token, "accept-refund", accept), 200, "")
			}
			var count int
			if err := f.owner.QueryRow(t.Context(), `
				SELECT count(*) FROM amuniva.shared_expenses AS e
				JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
				WHERE e.public_id = $1 AND a.user_id = $2`, refundID, third.user).Scan(&count); err != nil || count != 0 {
				t.Fatalf("excluded participant has %d refund allocations: %v", count, err)
			}
		}
		assertHouseholdReconciliation(t, f, home.ID, payer, member, third)
		f.check(f.send("POST", expenses+"/"+extraID+"/commands", member.token, "reject-extra", `{"action":"REJECT"}`), 200, "")
		f.check(f.send("POST", expenses+"/"+extraID+"/commands", payer.token, "void-extra", `{"action":"VOID"}`), 200, "")
		assertHouseholdReconciliation(t, f, home.ID, payer, member, third)
	})
}
