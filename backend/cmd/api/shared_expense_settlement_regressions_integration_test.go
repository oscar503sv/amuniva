//go:build integration

package main

import (
	"fmt"
	"testing"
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
