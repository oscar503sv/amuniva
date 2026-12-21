//go:build integration

package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type refundFixture struct {
	projectionHousehold
	original, refund, category, account, sent, received string
}

// Settle a 40/60 October purchase, then refund 8/12 in November.
// Use separate accounts to isolate each operation's effect on opening eligibility.
func newRefundFixture(t *testing.T) refundFixture {
	t.Helper()
	h := newProjectionHousehold(t, "refund-projection")
	f := h.f
	original := h.share(t, "october", "2026-10-31")
	sent, received := f.account(h.participant, "BANK", "0"), f.account(h.payer, "BANK", "0")
	path := "/api/v1/spaces/" + h.home.ID + "/reimbursements"
	payment := f.send("POST", path, h.participant.token, "settle", fmt.Sprintf(
		`{"counterpartyId":%q,"accountId":%q,"amountMinor":"6000","effectiveDate":"2026-10-31"}`, h.payer.user, sent))
	f.check(payment, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, payment).ID
	f.check(f.send("POST", path+"/"+id+"/commands", h.payer.token, "confirm", fmt.Sprintf(
		`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, h.participant.user, received)), 200, "")
	account, category := f.account(h.payer, "OTHER_ASSET", "0"), f.category(h.payer, "EXPENSE", 1)
	refund := f.send("POST", h.path+"/"+original+"/adjustments", h.payer.token, "refund", fmt.Sprintf(
		`{"accountId":%q,"categoryId":%q,"description":"Devolución","expenseDate":"2026-11-01","deltaMinor":"-2000"}`, account, category))
	f.check(refund, 201, "")
	refundID := decodeBudgetFixture[struct{ ID string }](t, refund).ID
	f.check(f.send("POST", h.path+"/"+refundID+"/commands", h.participant.token, "accept-refund",
		fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, h.partnerCat)), 200, "")
	return refundFixture{h, original, refundID, category, account, sent, received}
}

func (h refundFixture) voidRefund() {
	path := h.path + "/" + h.refund + "/commands"
	h.f.check(h.f.send("POST", path, h.payer.token, "void-refund", `{"action":"VOID"}`), 200, "")
	h.f.check(h.f.send("POST", path, h.participant.token, "confirm-void", `{"action":"CONFIRM_VOID"}`), 200, "")
}

func TestSharedRefundBudget(t *testing.T) {
	h := newRefundFixture(t)
	f := h.f
	october := f.create(h.payer, "oct", `{"period":"2026-10"}`)
	november := f.create(h.payer, "nov", `{"period":"2026-11","totalLimit":"50"}`)
	member := f.create(h.participant, "nov", `{"period":"2026-11","totalLimit":"10"}`)
	f.check(f.send("PUT", h.payer.path()+"/budgets/"+november.ID+"/allocations/"+h.category, h.payer.token, "", `{"amount":"5"}`), 204, "")
	if d := f.detail(h.payer, october.ID); d.Totals.Spent != "40.00" {
		t.Error("refund changed purchase month")
	}
	if d := f.detail(h.participant, member.ID); d.Totals.Spent != "-12.00" || d.Unbudgeted.Spent != "-12.00" || d.Totals.Available == nil || *d.Totals.Available != "22.00" {
		t.Error("unbudgeted refund missing")
	}
	f.movement(h.payer, "mixed", "EXPENSE", h.payerCard, "", h.payerCat, "3", "2026-11-02")
	d := f.detail(h.payer, november.ID)
	if d.Totals.Spent != "-5.00" || d.Totals.Available == nil || *d.Totals.Available != "55.00" || d.Unbudgeted.Spent != "3.00" ||
		len(d.Allocations) != 1 || d.Allocations[0].Spent != "-8.00" || d.Allocations[0].Available != "13.00" || d.Allocations[0].Overspent {
		t.Error("incorrect category or total after refund and unrelated purchase")
	}
	h.voidRefund()
	if f.detail(h.payer, november.ID).Totals.Spent != "3.00" || f.detail(h.participant, member.ID).Totals.Spent != "0.00" {
		t.Error("void did not restore both budgets")
	}
}

func (h refundFixture) activity(t *testing.T, user budgetUser, expense, kind string) sharedexpenses.PersonalActivity {
	t.Helper()
	response := h.f.send("GET", user.path()+"/shared-expense-activity", user.token, "", "")
	h.f.check(response, 200, "")
	for _, item := range decodeBudgetFixture[sharedexpenses.PersonalActivityPage](t, response).Items {
		if item.ExpenseID == expense && item.Kind == kind {
			return item
		}
	}
	t.Fatalf("missing activity for %s", kind)
	return sharedexpenses.PersonalActivity{}
}

func TestSharedRefundActivity(t *testing.T) {
	h := newRefundFixture(t)
	h.voidRefund()
	for _, tc := range []struct {
		user                  budgetUser
		kind, expense, funded string
	}{
		{h.payer, "ADJUSTMENT", "-800", "-2000"},
		{h.payer, "REVERSAL", "800", "2000"},
		{h.participant, "ADJUSTMENT", "-1200", "0"},
		{h.participant, "REVERSAL", "1200", "0"},
	} {
		item := h.activity(t, tc.user, h.refund, tc.kind)
		if item.ExpenseMinor != tc.expense || item.FundedMinor != tc.funded {
			t.Errorf("incorrect consumption or funding for %s", tc.kind)
		}
	}
}

func TestSharedRefundHistory(t *testing.T) {
	h := newRefundFixture(t)
	f := h.f
	var advances [2]string
	for i := range advances {
		body := fmt.Sprintf(`{"payerId":%q,"accountId":%q,"description":"Adelanto","expenseDate":"2026-11-03","totalMinor":"100","splitMethod":"EQUAL","members":[{"userId":%q}]}`, h.payer.user, h.payerCard, h.participant.user)
		response := f.send("POST", h.path, h.payer.token, fmt.Sprintf("advance-%d", i), body)
		f.check(response, 201, "")
		advances[i] = decodeBudgetFixture[struct{ ID string }](t, response).ID
	}
	refund := h.activity(t, h.payer, h.refund, "ADJUSTMENT").MovementID
	original := h.activity(t, h.payer, h.original, "EXPENSE").MovementID
	checkPages := func(want ...string) {
		t.Helper()
		for _, limit := range []int{1, 2, 20} {
			var ids []string
			base := fmt.Sprintf("?limit=%d", limit)
			suffix := base
			for {
				page := h.history(t, h.payer, suffix)
				for _, m := range page.Transactions {
					ids = append(ids, m.ID)
				}
				if page.NextCursor == nil {
					break
				}
				if len(page.Transactions) != limit || len(ids) >= len(want) {
					t.Fatalf("invalid cursor with limit %d", limit)
				}
				suffix = base + "&cursor=" + *page.NextCursor
			}
			if !slices.Equal(ids, want) {
				t.Errorf("limit %d returned %d movements, expected %d in order", limit, len(ids), len(want))
			}
		}
	}
	checkPages(refund, original)
	for _, tc := range []struct {
		user            budgetUser
		account, amount string
	}{
		{h.payer, h.account, "-8.00"}, {h.participant, "", "-12.00"},
	} {
		item := h.activity(t, tc.user, h.refund, "ADJUSTMENT")
		detail := f.send("GET", tc.user.path()+"/transactions/"+item.MovementID, tc.user.token, "", "")
		f.check(detail, 200, "")
		m := decodeBudgetFixture[transactions.Movement](t, detail)
		if m.ID != item.MovementID || m.Type != "ADJUSTMENT" || m.Amount != tc.amount || m.AccountID != tc.account ||
			m.SharedExpense == nil || m.SharedExpense.ExpenseID != h.refund || m.Adjustment != nil {
			t.Fatal("incorrect refund detail")
		}
	}
	f.check(f.send("GET", h.participant.path()+"/transactions/"+refund, h.participant.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", h.payer.path()+"/transactions/"+refund, h.participant.token, "", ""), 404, "NOT_FOUND")
	if len(h.history(t, h.participant, "?accountId="+h.account).Transactions) != 0 {
		t.Fatal("payer account leaked")
	}
	// These more recent reversals must not crowd the refund reversal out of the page either.
	for i, advance := range advances {
		f.check(f.send("POST", h.path+"/"+advance+"/commands", h.payer.token,
			fmt.Sprintf("void-advance-%d", i), `{"action":"VOID"}`), 200, "")
	}
	h.voidRefund()
	undo := h.activity(t, h.payer, h.refund, "REVERSAL").MovementID
	checkPages(undo, refund, original)
	rows := h.history(t, h.payer, "?accountId="+h.account).Transactions
	if len(rows) != 2 || rows[0].ID != undo || rows[1].ID != refund || rows[0].ReversalOf == nil || *rows[0].ReversalOf != refund ||
		rows[1].ReversedBy == nil || *rows[1].ReversedBy != undo || rows[0].Amount != "-8.00" {
		t.Fatal("refund account filter or reversal links incorrect")
	}
	rows = h.history(t, h.payer, "?type=ADJUSTMENT&categoryId="+h.category).Transactions
	if len(rows) != 1 || rows[0].ID != refund {
		t.Fatal("refund filter incorrect")
	}
}

func TestSharedRefundOpeningEligibility(t *testing.T) {
	h := newRefundFixture(t)
	h.voidRefund()
	f := h.f
	for _, tc := range []struct {
		user               budgetUser
		account, operation string
	}{
		{h.payer, h.payerCard, "purchase"}, {h.payer, h.received, "receipt"}, {h.participant, h.sent, "payment"}, {h.payer, h.account, "reversed-refund"},
	} {
		path := tc.user.path() + "/accounts"
		list := f.send("GET", path, tc.user.token, "", "")
		f.check(list, 200, "")
		accounts := decodeBudgetFixture[struct{ Accounts []ledger.Account }](t, list).Accounts
		if !slices.ContainsFunc(accounts, func(a ledger.Account) bool { return a.ID == tc.account && !a.OpeningBalanceEditable }) {
			t.Errorf("%s missing or editable in list", tc.operation)
		}
		path += "/" + tc.account
		detail := f.send("GET", path, tc.user.token, "", "")
		f.check(detail, 200, "")
		if decodeBudgetFixture[ledger.Account](t, detail).OpeningBalanceEditable {
			t.Errorf("%s editable in detail", tc.operation)
		}
		correction := f.send("POST", path+"/opening-balance-correction", tc.user.token, "correct-"+tc.operation, `{"openingBalance":"3"}`)
		f.check(correction, 409, "OPENING_BALANCE_NOT_EDITABLE")
		adjustment := f.send("POST", path+"/balance-adjustment", tc.user.token, "adjust-"+tc.operation, `{"actualBalance":"9"}`)
		f.check(adjustment, 201, "")
	}
}
