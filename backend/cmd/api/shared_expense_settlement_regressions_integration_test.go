//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

type settlementRegressionFixture struct {
	budgetFixture
	payer, member, third        budgetUser
	home, original              string
	payerAccount, payerCategory string
}

func newSettlementRegressionFixture(t *testing.T) settlementRegressionFixture {
	t.Helper()
	f := newBudgetFixture(t)
	payer, member, third := f.register(), f.register(), f.register()
	household := createHouseholdFixture(t, f, payer, "settlement-regression", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, household.ID, member.user, "MEMBER")
	addHouseholdFixtureMember(f, household.ID, third.user, "MEMBER")
	payerAccount, category := f.account(payer, "BANK", "0"), f.category(payer, "EXPENSE", 0)
	expenses := "/api/v1/spaces/" + household.ID + "/shared-expenses"
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Original","expenseDate":"2026-11-30","totalMinor":"120","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q},{"userId":%q}]}`,
		payer.user, payerAccount, category, payer.user, member.user, third.user)
	response := f.send("POST", expenses, payer.token, "original", body)
	f.check(response, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, response).ID
	return settlementRegressionFixture{
		budgetFixture: f, payer: payer, member: member, third: third, home: household.ID,
		original: id, payerAccount: payerAccount, payerCategory: category,
	}
}

func (f settlementRegressionFixture) expensePath(id string) string {
	return "/api/v1/spaces/" + f.home + "/shared-expenses/" + id
}

func (f settlementRegressionFixture) accept(actor budgetUser, id, key string) {
	f.t.Helper()
	body := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.category(actor, "EXPENSE", 0))
	f.check(f.send("POST", f.expensePath(id)+"/commands", actor.token, key, body), 200, "")
	assertHouseholdRefundFloor(f.t, f.budgetFixture, f.home)
}

func (f settlementRegressionFixture) registerPayment() string {
	f.t.Helper()
	body := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"20","effectiveDate":"2026-11-30"}`,
		f.payer.user, f.account(f.member, "BANK", "0"))
	response := f.send("POST", "/api/v1/spaces/"+f.home+"/reimbursements", f.member.token, "pay", body)
	f.check(response, 201, "")
	return "/api/v1/spaces/" + f.home + "/reimbursements/" + decodeBudgetFixture[struct{ ID string }](f.t, response).ID + "/commands"
}

func TestDisputedExpenseIgnoresCancelledReimbursement(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%t", cancelled), func(t *testing.T) {
			f := newSettlementRegressionFixture(t)
			f.accept(f.member, f.original, "member-share")
			if cancelled {
				path := f.registerPayment()
				body := fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.payer.user)
				f.check(f.send("POST", path, f.member.token, "cancel", body), 200, "")
			}
			f.check(f.send("POST", f.expensePath(f.original)+"/commands", f.third.token, "reject", `{"action":"REJECT"}`), 200, "")
			balances := f.send("GET", "/api/v1/spaces/"+f.home+"/shared-expenses/balances", f.member.token, "", "")
			f.check(balances, 200, "")
			if rows := decodeBudgetFixture[[]struct{ NetMinor string }](t, balances); rows == nil || len(rows) != 0 {
				t.Fatalf("disputed expense with no live application: want [], got %+v", rows)
			}
			assertHouseholdReconciliation(t, f.budgetFixture, f.home, f.member, f.payer, f.third)
		})
	}
}

func TestDefaultRefundUsesRemainingCapacity(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	f.accept(f.member, f.original, "member-share")
	f.accept(f.third, f.original, "third-share")
	payment := f.registerPayment()
	confirmation := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, f.member.user, f.payerAccount)
	f.check(f.send("POST", payment, f.payer.token, "confirm-payment", confirmation), 200, "")

	registerRefund := func(key, delta, split string) string {
		t.Helper()
		body := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Devolución","expenseDate":"2026-11-30","deltaMinor":%q%s}`,
			f.payerAccount, f.payerCategory, delta, split)
		response := f.send("POST", f.expensePath(f.original)+"/adjustments", f.payer.token, key, body)
		f.check(response, 201, "")
		assertHouseholdRefundFloor(t, f.budgetFixture, f.home)
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}

	cent := registerRefund("cent-refund", "-1", "")
	detail := f.send("GET", f.expensePath(cent), f.payer.token, "", "")
	f.check(detail, 200, "")
	type allocation struct{ UserID, AmountMinor string }
	first := decodeBudgetFixture[struct{ Allocations []allocation }](t, detail).Allocations
	if len(first) != 1 || first[0].UserID != f.payer.user || first[0].AmountMinor != "1" {
		t.Fatalf("the payer should receive the remaining cent: %+v", first)
	}
	f.check(f.send("POST", f.expensePath(cent)+"/commands", f.payer.token, "void-cent", `{"action":"VOID"}`), 200, "")
	assertHouseholdRefundFloor(t, f.budgetFixture, f.home)

	partial := registerRefund("manual-refund", "-80", fmt.Sprintf(`,"splitMethod":"AMOUNTS","members":[{"userId":%q,"amountMinor":"40"},{"userId":%q,"amountMinor":"40"}]`,
		f.payer.user, f.member.user))
	f.accept(f.member, partial, "accept-manual")
	// The payer and first participant have no capacity left.
	body := fmt.Sprintf(`{"accountId":%q,"description":"Devolución","expenseDate":"2026-11-30","deltaMinor":"-3"}`, f.payerAccount)
	response := f.send("POST", f.expensePath(f.original)+"/adjustments", f.payer.token, "remaining-refund", body)
	f.check(response, 201, "")
	assertHouseholdRefundFloor(t, f.budgetFixture, f.home)
	remaining := decodeBudgetFixture[struct{ ID string }](t, response).ID
	detail = f.send("GET", f.expensePath(remaining), f.payer.token, "", "")
	f.check(detail, 200, "")
	allocations := decodeBudgetFixture[struct {
		Allocations []allocation
	}](t, detail).Allocations
	if len(allocations) != 1 || allocations[0].UserID != f.third.user || allocations[0].AmountMinor != "3" {
		t.Fatalf("remaining refund allocations = %+v", allocations)
	}
	f.accept(f.third, remaining, "accept-default")
	assertHouseholdReconciliation(t, f.budgetFixture, f.home, f.payer, f.member, f.third)
}

// Verify both floors from immutable amounts and state transitions, independently
// of the production refund capacity view and its stricter funding rules.
func assertHouseholdRefundFloor(t *testing.T, f budgetFixture, household string) {
	t.Helper()
	var count int
	err := f.owner.QueryRow(t.Context(), `
		WITH parts AS (
		    SELECT coalesce(adjustment.original_id, e.id) AS original_id, a.user_id,
		           CASE
		               WHEN gift.expense_id IS NOT NULL THEN 0::numeric
		               WHEN e.status IN ('CONFIRMED', 'DISPUTED') AND a.status IN ('ACCEPTED', 'PAYER')
		                   THEN CASE WHEN adjustment.negative THEN -a.amount_minor ELSE a.amount_minor END
		               WHEN adjustment.expense_id IS NOT NULL
		                    AND ((e.status = 'VOIDING' AND a.status = 'VOID_PENDING')
		                      OR (pending.expense_id IS NOT NULL AND pending.confirmed_at IS NULL))
		                   THEN CASE WHEN adjustment.negative THEN -a.amount_minor ELSE a.amount_minor END
		               ELSE 0
		           END AS accepted,
		           CASE WHEN adjustment.negative AND e.status IN ('CONFIRMED', 'DISPUTED') AND a.status = 'PENDING'
		                THEN -a.amount_minor ELSE 0 END AS reserved
		    FROM amuniva.shared_expenses AS e
		    JOIN amuniva.shared_expense_allocations AS a ON a.expense_id = e.id
		    LEFT JOIN amuniva.shared_expense_adjustments AS adjustment ON adjustment.expense_id = e.id
		    LEFT JOIN amuniva.shared_expense_gifts AS gift ON gift.expense_id = e.id AND gift.participant_id = a.user_id
		    LEFT JOIN amuniva.shared_expense_admin_reversals AS pending
		        ON pending.expense_id = e.id AND pending.participant_id = a.user_id
		    WHERE e.space_id = $1
		)
		SELECT count(*) FROM (
		    SELECT original_id, user_id FROM parts GROUP BY original_id, user_id
		    HAVING sum(accepted) < 0 OR sum(accepted + reserved) < 0
		) AS violations`, household).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("independent accepted/reserved adjustment floor found %d violations: %v", count, err)
	}
}

func TestDefaultRefundIncludesAcceptedIncreaseCapacity(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	f.accept(f.member, f.original, "member-share")
	payment := f.registerPayment()
	confirmation := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, f.member.user, f.payerAccount)
	f.check(f.send("POST", payment, f.payer.token, "confirm-payment", confirmation), 200, "")

	path := f.expensePath(f.original) + "/adjustments"
	body := fmt.Sprintf(`{"accountId":%q,"description":"Incremento","expenseDate":"2026-11-30","deltaMinor":"20",
		"splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
		f.payerAccount, f.member.user, f.third.user)
	increase := f.send("POST", path, f.payer.token, "increase", body)
	f.check(increase, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, increase).ID
	f.accept(f.member, id, "accept-increase")
	f.accept(f.third, id, "accept-increase")

	body = fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Devolución","expenseDate":"2026-11-30","deltaMinor":"-100"}`, f.payerAccount, f.payerCategory)
	refund := f.send("POST", path, f.payer.token, "refund-increase", body)
	f.check(refund, 201, "")
	detail := f.send("GET", f.expensePath(decodeBudgetFixture[struct{ ID string }](t, refund).ID), f.payer.token, "", "")
	f.check(detail, 200, "")
	allocations := decodeBudgetFixture[struct {
		Allocations []struct{ UserID, AmountMinor string }
	}](t, detail).Allocations
	want := map[string]string{f.payer.user: "40", f.member.user: "50", f.third.user: "10"}
	for _, allocation := range allocations {
		if want[allocation.UserID] != allocation.AmountMinor {
			t.Fatalf("unexpected refund allocation: %+v", allocation)
		}
		delete(want, allocation.UserID)
	}
	if len(want) != 0 {
		t.Fatalf("missing refund allocations: %+v", want)
	}
	assertHouseholdRefundFloor(t, f.budgetFixture, f.home)
}

func TestPersonalReimbursementRejectsOutsiderBeforeHouseholdLock(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	outsider := f.register()
	account := f.account(outsider, "BANK", "0")
	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT amuniva.lock_household($1)", f.home); err != nil {
		t.Fatal(err)
	}
	register := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"1","effectiveDate":"2026-11-30"}`, f.payer.user, account)
	transition := fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.payer.user)
	start := time.Now()
	for _, tc := range []struct{ suffix, body string }{
		{"/reimbursements", register},
		{"/reimbursements/" + privacyMissingID + "/commands", transition},
	} {
		root := "/api/v1/me/household-balances/"
		checkPrivacy404(t, f.budgetFixture, f.send("POST", root+f.home+tc.suffix, outsider.token, "foreign", tc.body),
			f.send("POST", root+privacyMissingID+tc.suffix, outsider.token, "missing", tc.body))
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("unauthorized requests took %s while the household lock was held", elapsed)
	}
}

func TestReimbursementCapacityMatchesRegistration(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	f.accept(f.member, f.original, "member-share")
	root := "/api/v1/spaces/" + f.home
	personal := "/api/v1/me/household-balances"
	account := f.account(f.member, "BANK", "0")
	payments := root + "/reimbursements"
	register := func(path, key, amount string, status int, reason string) string {
		t.Helper()
		body := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"effectiveDate":"2026-11-30","amountMinor":%q}`, f.payer.user, account, amount)
		response := f.send("POST", path, f.member.token, key, body)
		f.check(response, status, reason)
		if status != 201 {
			return ""
		}
		return decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	cancel := func(path, id, key string) {
		t.Helper()
		body := fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.payer.user)
		f.check(f.send("POST", path+"/"+id+"/commands", f.member.token, key, body), 200, "")
	}
	type balance struct {
		HouseholdID, CounterpartyID, NetMinor, MaxPayableMinor string
		OpenReimbursementCount                                 int64
		CanRegisterReimbursement                               *bool
	}
	assertRows := func(rows []balance, net, max string, open int64) {
		t.Helper()
		for _, row := range rows {
			if row.CounterpartyID == f.payer.user && (row.HouseholdID == "" || row.HouseholdID == f.home) {
				if row.NetMinor != net || row.MaxPayableMinor != max || row.OpenReimbursementCount != open ||
					row.CanRegisterReimbursement == nil || *row.CanRegisterReimbursement != (max != "0" && open < 10) {
					t.Fatalf("unexpected capacity: %+v, want net=%s max=%s open=%d", row, net, max, open)
				}
				return
			}
		}
		t.Fatalf("missing balance with payer: %+v", rows)
	}
	check := func(net string, max, open int64, departed bool) {
		t.Helper()
		maxString := strconv.FormatInt(max, 10)
		response := f.send("GET", personal, f.member.token, "", "")
		f.check(response, 200, "")
		assertRows(decodeBudgetFixture[struct{ Balances []balance }](t, response).Balances, net, maxString, open)
		response = f.send("GET", root+"/shared-expenses/balances", f.member.token, "", "")
		if departed {
			f.check(response, 404, "NOT_FOUND")
		} else {
			f.check(response, 200, "")
			assertRows(decodeBudgetFixture[[]balance](t, response), net, maxString, open)
		}
	}
	probe := func(path, key, net string, max, open int64, departed bool) {
		t.Helper()
		check(net, max, open, departed)
		register(path, key+"-over", strconv.FormatInt(max+1, 10), 409, "SHARED_EXPENSE_STATE_CONFLICT")
		id := register(path, key+"-exact", strconv.FormatInt(max, 10), 201, "")
		check(net, 0, open+1, departed)
		cancel(path, id, key+"-cancel")
	}

	payment := register(payments, "partial-payment", "20", 201, "")
	probe(payments, "pending", "-40", 20, 1, false)
	dispute := fmt.Sprintf(`{"action":"DISPUTE","counterpartyId":%q,"reason":"NOT_RECEIVED"}`, f.member.user)
	f.check(f.send("POST", payments+"/"+payment+"/commands", f.payer.token, "dispute", dispute), 200, "")
	probe(payments, "disputed", "-40", 20, 1, false)
	cancel(payments, payment, "cancel-disputed")

	for i := range 10 {
		register(payments, fmt.Sprintf("open-limit-%d", i), "1", 201, "")
	}
	check("-40", 30, 10, false)
	register(payments, "above-count-limit", "1", 409, "OPEN_REIMBURSEMENT_LIMIT")

	// Use a different pair in the same household for the remaining scenarios.
	f.member = f.third
	f.accept(f.member, f.original, "third-share")
	account = f.account(f.member, "BANK", "0")
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Regalo","expenseDate":"2026-11-30","totalMinor":"24",
		"splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`, f.payer.user, f.payerAccount, f.payerCategory, f.payer.user, f.member.user)
	response := f.send("POST", root+"/shared-expenses", f.payer.token, "gift-expense", body)
	f.check(response, 201, "")
	gift := decodeBudgetFixture[struct{ ID string }](t, response).ID
	f.accept(f.member, gift, "accept-then-forgive")
	check("-52", 52, 0, false)
	body = fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, f.member.user, f.payerCategory)
	f.check(f.send("POST", f.expensePath(gift)+"/gift", f.payer.token, "forgive", body), 204, "")
	probe(payments, "gift", "-40", 40, 0, false)

	payment = register(payments, "settle-part", "20", 201, "")
	confirmation := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, f.member.user, f.payerAccount)
	f.check(f.send("POST", payments+"/"+payment+"/commands", f.payer.token, "confirm-part", confirmation), 200, "")
	body = fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Incremento","expenseDate":"2026-11-30","deltaMinor":"24"}`, f.payerAccount, f.payerCategory)
	response = f.send("POST", f.expensePath(f.original)+"/adjustments", f.payer.token, "increase-to-void", body)
	f.check(response, 201, "")
	adjustment := decodeBudgetFixture[struct{ ID string }](t, response).ID
	f.accept(f.member, adjustment, "accept-increase")
	f.check(f.send("POST", f.expensePath(adjustment)+"/commands", f.payer.token, "void-increase", `{"action":"VOID"}`), 200, "")
	probe(payments, "voiding", "-28", 20, 0, false)

	f.check(f.send("DELETE", root+"/membership", f.member.token, "", ""), 204, "")
	probe(personal+"/"+f.home+"/reimbursements", "departed", "-28", 20, 0, true)
}

func TestReimbursementPairWithZeroNetAndOpenPayment(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	f.accept(f.member, f.original, "member-share")
	payment := f.registerPayment()

	path := "/api/v1/spaces/" + f.home + "/shared-expenses"
	body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Contrapartida",
		"expenseDate":"2026-11-30","totalMinor":"80","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]}`,
		f.member.user, f.account(f.member, "BANK", "0"), f.category(f.member, "EXPENSE", 0), f.member.user, f.payer.user)
	response := f.send("POST", path, f.member.token, "opposite-claim", body)
	f.check(response, 201, "")
	f.accept(f.payer, decodeBudgetFixture[struct{ ID string }](t, response).ID, "accept-opposite")
	type balance struct {
		NetMinor, MaxPayableMinor string
		OpenReimbursementCount    int
		CanRegisterReimbursement  bool
	}
	check := func(want int) {
		t.Helper()
		response := f.send("GET", path+"/balances", f.member.token, "", "")
		f.check(response, 200, "")
		household := decodeBudgetFixture[[]balance](t, response)
		response = f.send("GET", "/api/v1/me/household-balances", f.member.token, "", "")
		f.check(response, 200, "")
		personal := decodeBudgetFixture[struct{ Balances []balance }](t, response).Balances
		for _, rows := range [][]balance{household, personal} {
			if len(rows) != want || (want > 0 && (rows[0].NetMinor != "0" || rows[0].OpenReimbursementCount != 1)) {
				t.Fatalf("unexpected zero-net pairs: %+v", rows)
			}
		}
	}
	check(1)
	body = fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.payer.user)
	f.check(f.send("POST", payment, f.member.token, "cancel-open", body), 200, "")
	check(0)
}

func TestConcurrentReimbursementRegistrationAndExpenseVoid(t *testing.T) {
	for _, paymentFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("payment_first=%t", paymentFirst), func(t *testing.T) {
			f := newSettlementRegressionFixture(t)
			f.accept(f.member, f.original, "member-share")
			account := f.account(f.member, "BANK", "0")
			tx, err := f.owner.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(t.Context()) }()
			if paymentFirst {
				_, err = tx.Exec(t.Context(), `
					SELECT amuniva.command_household_reimbursement($1, $2, NULL, $3, 'REGISTER', $4, DATE '2026-11-30', 40, NULL)`,
					f.home, f.member.user, f.payer.user, account)
			} else {
				_, err = tx.Exec(t.Context(), `
					SELECT amuniva.command_shared_expense($1, $2, $3, 'VOID', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL)`,
					f.home, f.payer.user, f.original)
			}
			if err != nil {
				t.Fatal(err)
			}
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				if paymentFirst {
					result <- f.send("POST", f.expensePath(f.original)+"/commands", f.payer.token, "void-race", `{"action":"VOID"}`)
				} else {
					body := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"40","effectiveDate":"2026-11-30"}`, f.payer.user, account)
					result <- f.send("POST", "/api/v1/spaces/"+f.home+"/reimbursements", f.member.token, "payment-race", body)
				}
			}()
			waitForEarmarkBlockers(t, tx, 1)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if paymentFirst {
				f.check(<-result, 409, "SHARED_EXPENSE_STATE_CONFLICT")
			} else {
				f.check(<-result, 404, "NOT_FOUND")
			}
			assertHouseholdReconciliation(t, f.budgetFixture, f.home, f.member, f.payer)
		})
	}
}

func TestUnauthorizedSettlementCommandsDoNotWaitForHousehold(t *testing.T) {
	f := newSettlementRegressionFixture(t)
	nonparticipant := f.register()
	addHouseholdFixtureMember(f.budgetFixture, f.home, nonparticipant.user, "MEMBER")
	f.accept(f.member, f.original, "accept-for-payment")
	payment := f.registerPayment()
	root := "/api/v1/spaces/" + f.home + "/reimbursements"
	personal := "/api/v1/me/household-balances/" + f.home + "/reimbursements"
	expense := f.expensePath(f.original) + "/commands"
	unrelatedAccount := f.account(nonparticipant, "BANK", "0")
	memberAccount := f.account(f.member, "BANK", "0")
	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT amuniva.lock_household($1)", f.home); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path, body string
		actor            budgetUser
	}{
		{"accept", expense, fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, f.payerCategory), nonparticipant},
		{"reject", expense, `{"action":"REJECT"}`, nonparticipant},
		{"confirm-payer", expense, fmt.Sprintf(`{"action":"CONFIRM_PAYER","accountId":%q}`, unrelatedAccount), nonparticipant},
		{"reject-payer", expense, `{"action":"REJECT_PAYER"}`, nonparticipant},
		{"void", expense, `{"action":"VOID"}`, nonparticipant},
		{"confirm-void", expense, `{"action":"CONFIRM_VOID"}`, nonparticipant},
		{"confirm-admin-void", expense, `{"action":"CONFIRM_ADMIN_VOID"}`, nonparticipant},
		{"confirm", payment, fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, f.payer.user, memberAccount), f.member},
		{"dispute", payment, fmt.Sprintf(`{"action":"DISPUTE","counterpartyId":%q,"reason":"NOT_RECEIVED"}`, f.payer.user), f.member},
		{"cancel", payment, fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.member.user), f.payer},
		{"register", root, fmt.Sprintf(`{"counterpartyId":%q,"amountMinor":"1","effectiveDate":"2026-11-30","accountId":%q}`, f.payer.user, unrelatedAccount), nonparticipant},
		{"personal-register", personal, fmt.Sprintf(`{"counterpartyId":%q,"amountMinor":"1","effectiveDate":"2026-11-30","accountId":%q}`, f.payer.user, unrelatedAccount), nonparticipant},
		{"personal-confirm", personal + payment[len(root):], fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, f.member.user, unrelatedAccount), nonparticipant},
		{"personal-dispute", personal + payment[len(root):], fmt.Sprintf(`{"action":"DISPUTE","counterpartyId":%q,"reason":"NOT_RECEIVED"}`, f.member.user), nonparticipant},
		{"personal-cancel", personal + payment[len(root):], fmt.Sprintf(`{"action":"CANCEL","counterpartyId":%q}`, f.payer.user), nonparticipant},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			f.check(f.send("POST", tc.path, tc.actor.token, "precheck-"+tc.name, tc.body), 404, "NOT_FOUND")
			if elapsed := time.Since(start); elapsed >= time.Second {
				t.Fatalf("unauthorized request waited %s", elapsed)
			}
		})
	}
}
