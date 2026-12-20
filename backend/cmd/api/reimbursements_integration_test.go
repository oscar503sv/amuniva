//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
)

func TestHouseholdReimbursementLifecycle(t *testing.T) {
	f := newBudgetFixture(t)
	creditor, debtor, third := f.register(), f.register(), f.register()
	home := createHouseholdFixture(t, f, creditor, "reimbursement-home", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, debtor.user, "MEMBER")
	addHouseholdFixtureMember(f, home.ID, third.user, "MEMBER")
	base := "/api/v1/spaces/" + home.ID
	path := base + "/reimbursements"
	accounts := map[string]string{
		creditor.user: f.account(creditor, "BANK", "0"),
		debtor.user:   f.account(debtor, "BANK", "0"),
		third.user:    f.account(third, "BANK", "0"),
	}
	categories := map[string]string{
		creditor.user: f.category(creditor, "EXPENSE", 0),
		debtor.user:   f.category(debtor, "EXPENSE", 0),
		third.user:    f.category(third, "EXPENSE", 0),
	}
	type balance struct {
		CounterpartyID string
		NetMinor       string
	}
	assertReconciled := func() { assertHouseholdReconciliation(t, f, home.ID, creditor, debtor, third) }

	createExpense := func(payer, participant budgetUser, amount, key string) string {
		t.Helper()
		body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Compra","expenseDate":"2026-11-30","totalMinor":%q,"splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
			payer.user, accounts[payer.user], categories[payer.user], amount, payer.user, participant.user)
		res := f.send("POST", base+"/shared-expenses", payer.token, key, body)
		f.check(res, 201, "")
		assertReconciled()
		return decodeBudgetFixture[struct{ ID string }](t, res).ID
	}
	accept := func(spender budgetUser, expense, key string) {
		t.Helper()
		body := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, categories[spender.user])
		f.check(f.send("POST", base+"/shared-expenses/"+expense+"/commands", spender.token, key, body), 200, "")
		assertReconciled()
	}
	check := func(actor budgetUser, target string) {
		t.Helper()
		rows := f.send("GET", base+"/shared-expenses/balances", actor.token, "", "")
		f.check(rows, 200, "")
		for _, row := range decodeBudgetFixture[[]balance](t, rows) {
			if row.CounterpartyID == creditor.user && actor.user == debtor.user {
				if row.NetMinor != target {
					t.Fatalf("debtor net = %s, want %s", row.NetMinor, target)
				}
				return
			}
		}
		t.Fatal("debtor net missing")
	}
	checkActions := func(actor budgetUser, expense string, expected ...string) {
		t.Helper()
		response := f.send("GET", base+"/shared-expenses/"+expense, actor.token, "", "")
		f.check(response, 200, "")
		detail := decodeBudgetFixture[struct{ AllowedSettlementActions []string }](t, response)
		if detail.AllowedSettlementActions == nil || !slices.Equal(detail.AllowedSettlementActions, expected) {
			t.Fatalf("settlement actions = %v, want %v", detail.AllowedSettlementActions, expected)
		}
	}
	first := createExpense(creditor, debtor, "100", "first")
	accept(debtor, first, "accept-first")
	checkActions(creditor, first, "VOID")
	checkActions(debtor, first)
	accept(creditor, createExpense(debtor, creditor, "20", "reverse"), "accept-reverse")
	accept(third, createExpense(creditor, third, "30", "third"), "accept-third")
	check(debtor, "-40")

	registerBody := func(amount string) string {
		return fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":%q,"effectiveDate":"2026-11-30"}`, creditor.user, accounts[debtor.user], amount)
	}
	command := func(actor budgetUser, id, key, action, counterparty string, account bool, code int, reason string) {
		t.Helper()
		body := fmt.Sprintf(`{"action":%q,"counterpartyId":%q}`, action, counterparty)
		if action == "DISPUTE" {
			body = fmt.Sprintf(`{"action":"DISPUTE","reason":"NOT_RECEIVED","counterpartyId":%q}`, counterparty)
		}
		if account {
			body = fmt.Sprintf(`{"action":%q,"counterpartyId":%q,"accountId":%q}`, action, counterparty, accounts[actor.user])
		}
		f.check(f.send("POST", path+"/"+id+"/commands", actor.token, key, body), code, reason)
		assertReconciled()
	}
	res := f.send("POST", path, debtor.token, "partial", registerBody("30"))
	f.check(res, 201, "")
	assertReconciled()
	firstPayment := decodeBudgetFixture[struct{ ID string }](t, res).ID
	checkActions(creditor, first)
	disputePath := path + "/" + firstPayment + "/commands"
	for _, reasonField := range []string{"", `,"reason":"private free text"`, `,"reason":null`} {
		body := fmt.Sprintf(`{"action":"DISPUTE","counterpartyId":%q%s}`, debtor.user, reasonField)
		f.check(f.send("POST", disputePath, creditor.token, "invalid-reason", body), 400, "VALIDATION_FAILED")
	}
	var disputedEvents int
	if err := f.owner.QueryRow(t.Context(), "SELECT count(*) FROM amuniva.household_reimbursement_events WHERE reimbursement_id = $1 AND status = 'DISPUTED'", firstPayment).Scan(&disputedEvents); err != nil || disputedEvents != 0 {
		t.Fatalf("invalid dispute created %d events: %v", disputedEvents, err)
	}
	f.check(f.send("POST", path, debtor.token, "over", registerBody("11")), 409, "SHARED_EXPENSE_STATE_CONFLICT")
	check(debtor, "-40")
	command(third, firstPayment, "foreign", "CONFIRM", debtor.user, true, 404, "NOT_FOUND")
	command(creditor, firstPayment, "dispute", "DISPUTE", debtor.user, false, 200, "")
	for _, actor := range []budgetUser{creditor, debtor} {
		list := f.send("GET", path, actor.token, "", "")
		f.check(list, 200, "")
		rows := decodeBudgetFixture[[]struct{ ID, DisputeReason string }](t, list)
		if len(rows) != 1 || rows[0].ID != firstPayment || rows[0].DisputeReason != "NOT_RECEIVED" {
			t.Fatalf("participant did not receive dispute reason for own reimbursement: %+v", rows)
		}
	}
	command(creditor, firstPayment, "disputed-confirm", "CONFIRM", debtor.user, true, 409, "SHARED_EXPENSE_STATE_CONFLICT")
	check(debtor, "-40")
	command(debtor, firstPayment, "cancel", "CANCEL", creditor.user, false, 200, "")
	check(debtor, "-40")
	res = f.send("POST", path, debtor.token, "corrected", registerBody("25"))
	f.check(res, 201, "")
	assertReconciled()
	payment := decodeBudgetFixture[struct{ ID string }](t, res).ID
	command(creditor, payment, "confirm", "CONFIRM", debtor.user, true, 200, "")
	checkActions(creditor, first, "ADJUST")
	checkActions(third, first)
	command(creditor, payment, "repeat", "CONFIRM", debtor.user, true, 409, "SHARED_EXPENSE_STATE_CONFLICT")
	command(debtor, payment, "cancel-confirmed", "CANCEL", creditor.user, false, 409, "SHARED_EXPENSE_STATE_CONFLICT")
	assertLifecycleAudit(t, f, home.ID, firstPayment, "HOUSEHOLD_REIMBURSEMENT_DISPUTED", creditor.user, debtor.user, "")
	assertLifecycleAudit(t, f, home.ID, firstPayment, "HOUSEHOLD_REIMBURSEMENT_CANCELLED", debtor.user, creditor.user, "")
	assertLifecycleAudit(t, f, home.ID, payment, "HOUSEHOLD_REIMBURSEMENT_CONFIRMED", creditor.user, debtor.user, "")
	assertOrdinaryHouseholdReversalBlocked(t, f, `
		SELECT outbound_entry_id FROM amuniva.household_reimbursements WHERE id = $1`, payment)
	assertOrdinaryHouseholdReversalBlocked(t, f, `
		SELECT journal_entry_id FROM amuniva.household_reimbursement_events WHERE reimbursement_id = $1 AND status = 'CONFIRMED'`, payment)

	check(debtor, "-15")
	race := func(send func(int) *httptest.ResponseRecorder) []*httptest.ResponseRecorder {
		t.Helper()
		start := make(chan struct{})
		ready := make(chan struct{}, 2)
		result := make(chan *httptest.ResponseRecorder, 2)
		for i := range 2 {
			go func() {
				ready <- struct{}{}
				<-start
				result <- send(i)
			}()
		}
		<-ready
		<-ready
		close(start)
		return []*httptest.ResponseRecorder{<-result, <-result}
	}
	checkStatuses := func(responses []*httptest.ResponseRecorder, want ...int) {
		t.Helper()
		got := []int{responses[0].Code, responses[1].Code}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("race responses = %v, want %v", got, want)
		}
	}
	registered := race(func(i int) *httptest.ResponseRecorder {
		return f.send("POST", path, debtor.token, fmt.Sprintf("race-pay-%d", i), registerBody("10"))
	})
	checkStatuses(registered, 201, 409)
	assertReconciled()
	for _, response := range registered {
		if response.Code == 201 {
			payment = decodeBudgetFixture[struct{ ID string }](t, response).ID
		}
	}
	confirmed := race(func(i int) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, debtor.user, accounts[creditor.user])
		return f.send("POST", path+"/"+payment+"/commands", creditor.token, fmt.Sprintf("race-confirm-%d", i), body)
	})
	checkStatuses(confirmed, 200, 409)
	assertReconciled()
	check(debtor, "-5")
	f.check(f.send("POST", base+"/shared-expenses/"+first+"/commands", creditor.token, "void-with-payment", `{"action":"VOID"}`), 409, "SHARED_EXPENSE_STATE_CONFLICT")
	response := f.send("GET", path, third.token, "", "")
	f.check(response, 200, "")
	if rows := decodeBudgetFixture[[]struct{ ID string }](t, response); len(rows) != 0 {
		t.Fatal("third member saw another pair's reimbursements")
	}
	rejected := createExpense(creditor, third, "10", "rejected")
	f.check(f.send("POST", base+"/shared-expenses/"+rejected+"/commands", third.token, "reject", `{"action":"REJECT"}`), 200, "")
	assertReconciled()
	voiding := createExpense(creditor, third, "10", "voiding")
	accept(third, voiding, "accept-voiding")
	f.check(f.send("POST", base+"/shared-expenses/"+voiding+"/commands", creditor.token, "void", `{"action":"VOID"}`), 200, "")
	assertReconciled()
	f.check(f.send("POST", base+"/shared-expenses/"+voiding+"/commands", third.token, "confirm-void", `{"action":"CONFIRM_VOID"}`), 200, "")
	assertReconciled()
}

func assertHouseholdReconciliation(t *testing.T, f budgetFixture, householdID string, actors ...budgetUser) {
	t.Helper()
	assertHouseholdRefundFloor(t, f, householdID)
	for _, actor := range actors {
		var reconciled int64
		err := f.owner.QueryRow(t.Context(), `
				WITH ledger AS (
				    SELECT coalesce(sum(b.debit_total_minor - b.credit_total_minor), 0) AS net
				    FROM amuniva.ledger_accounts AS a
				    JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = a.id
				    WHERE a.space_id = $1 AND a.counterparty_space_id = $2
				      AND a.system_key IN ('HOUSEHOLD_RECEIVABLE', 'HOUSEHOLD_PAYABLE')
				), personal_expense_postings AS (
				    SELECT coalesce(sum(p.debit_minor - p.credit_minor), 0) AS net
				    FROM (
				         SELECT household_id, personal_space_id, journal_entry_id FROM amuniva.shared_expense_postings
				         UNION ALL
				         SELECT e.space_id, j.space_id, j.id FROM amuniva.shared_expense_gifts AS gift
				         JOIN amuniva.shared_expenses AS e ON e.id = gift.expense_id
				         JOIN amuniva.journal_entries AS j ON j.id = gift.payer_entry_id
				         WHERE j.space_id = $1
				    ) AS own
				    JOIN amuniva.journal_postings AS p ON p.journal_entry_id = own.journal_entry_id
				    JOIN amuniva.ledger_accounts AS a ON a.id = p.ledger_account_id
				    WHERE own.personal_space_id = $1 AND own.household_id = $2
				      AND a.system_key IN ('HOUSEHOLD_RECEIVABLE', 'HOUSEHOLD_PAYABLE')
				      AND NOT EXISTS (
				          SELECT 1 FROM amuniva.journal_entries AS reversal
				          WHERE reversal.space_id = $1 AND reversal.reversal_of_id = own.journal_entry_id
				      )
				), eligible AS (
				    SELECT coalesce(sum(CASE WHEN c.creditor_id = $3 THEN c.amount_minor ELSE -c.amount_minor END), 0) AS net
				    FROM amuniva.shared_expense_reimbursement_claims AS c
				    WHERE c.space_id = $2 AND $3 IN (c.creditor_id, c.debtor_id)
				), in_transit AS (
				    SELECT coalesce(sum(amount_minor), 0) AS net
				    FROM amuniva.household_reimbursements
				    WHERE household_id = $2 AND debtor_id = $3 AND status IN ('PENDING_CONFIRMATION', 'DISPUTED')
				)
				SELECT (ledger.net - (personal_expense_postings.net - eligible.net) - in_transit.net)::bigint
				FROM ledger, personal_expense_postings, eligible, in_transit`, actor.space, householdID, actor.user).Scan(&reconciled)
		if err != nil {
			t.Fatal(err)
		}
		response := f.send("GET", "/api/v1/me/household-balances", actor.token, "", "")
		f.check(response, 200, "")
		var expected int64
		payload := decodeBudgetFixture[struct {
			Balances []struct{ HouseholdID, NetMinor string }
		}](t, response)
		for _, row := range payload.Balances {
			if row.HouseholdID != householdID {
				continue
			}
			minor, err := strconv.ParseInt(row.NetMinor, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			expected += minor
		}
		if reconciled != expected {
			t.Fatalf("reconciled ledger = %d, sum of pair balances = %d", reconciled, expected)
		}
	}
}
