//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func (h projectionHousehold) editBody() string {
	return fmt.Sprintf(`{"payerId":%q,"accountId":%q,"categoryId":%q,"description":"Cambio","expenseDate":"2026-11-29","totalMinor":"12000","splitMethod":"PERCENT","members":[{"userId":%q,"basisPoints":2500},{"userId":%q,"basisPoints":7500}]}`, h.payer.user, h.payerCard, h.payerCat, h.payer.user, h.participant.user)
}

func TestSharedExpenseEditAndRespond(t *testing.T) {
	h := newProjectionHousehold(t, "edit-home")
	f, a, b := h.f, h.payer, h.participant
	original := h.share(t, "original", "2026-11-30")
	old := h.path + "/" + original
	path := old + "/replacements"
	home := f.createHomeBudget(a, h.home.ID, "2026-11", false)
	pa := f.create(a, "personal", `{"period":"2026-11","totalLimit":"200"}`)
	pb := f.create(b, "personal", `{"period":"2026-11","totalLimit":"200"}`)
	check := func(total, payer, participant string) {
		t.Helper()
		if f.homeDetail(a, homeBudgetPath(h.home.ID)+"/"+home.ID).Totals.Spent != total || f.detail(a, pa.ID).Totals.Spent != payer || f.detail(b, pb.ID).Totals.Spent != participant {
			t.Fatal("wrong household or personal spending")
		}
		assertHouseholdReconciliation(t, f, h.home.ID, a, b)
		var valid bool
		err := f.owner.QueryRow(t.Context(), `SELECT NOT EXISTS (
   SELECT j.id FROM amuniva.journal_entries j LEFT JOIN amuniva.journal_postings p ON j.id=p.journal_entry_id
   WHERE j.space_id IN ($1,$2) GROUP BY j.id HAVING count(p.journal_entry_id)<2 OR sum(p.debit_minor)<>sum(p.credit_minor)
  ) AND NOT EXISTS (SELECT e.id FROM amuniva.shared_expenses e LEFT JOIN amuniva.shared_expense_allocations a ON a.expense_id=e.id
   WHERE e.space_id=$3 GROUP BY e.id HAVING sum(a.amount_minor) IS DISTINCT FROM e.total_minor)`, a.space, b.space, h.home.ID).Scan(&valid)
		if err != nil || !valid {
			t.Fatalf("unbalanced entries or allocations: %v", err)
		}
	}
	check("100.00", "40.00", "60.00")
	body := h.editBody()
	edited := f.send("POST", path, a.token, "edit", body)
	f.check(edited, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, edited).ID
	next := h.path + "/" + id
	check("120.00", "30.00", "60.00")
	if replay := f.send("POST", path, a.token, "edit", strings.Replace(body, "Cambio", " Cambio ", 1)); replay.Code != 201 || replay.Body.String() != edited.Body.String() {
		t.Fatal("edit replay differs")
	}
	f.check(f.send("POST", path, a.token, "edit", strings.Replace(body, "12000", "14000", 1)), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("POST", next+"/replacements", a.token, "chain", body), 409, "SHARED_EXPENSE_REPLACEMENT_PENDING")
	for _, tc := range []struct{ path, key, value, status, total string }{{old, "replacedBy", id, "VOIDING", "10000"}, {next, "replaces", original, "CONFIRMED", "12000"}} {
		w := f.send("GET", tc.path, b.token, "", "")
		f.check(w, 200, "")
		m := decodeBudgetFixture[map[string]any](t, w)
		if m[tc.key] != tc.value || m["status"] != tc.status || m["totalMinor"] != tc.total || strings.Contains(w.Body.String(), h.payerCard) {
			t.Fatal("incorrect snapshot or private funding leaked")
		}
	}
	if items := contractInbox(t, f, b, ""); len(items) != 1 || items[0].ExpenseID != id || items[0].Action != "EDIT_RESPONSE" {
		t.Fatal("expected one replacement task")
	}
	f.check(f.send("POST", old+"/commands", b.token, "alone", `{"action":"CONFIRM_VOID"}`), 409, "SHARED_EXPENSE_REPLACEMENT_PENDING")
	accept := fmt.Sprintf(`{"action":"ACCEPT_EDIT","categoryId":%q}`, h.partnerCat)
	f.check(f.send("POST", next+"/commands", b.token, "bad", strings.Replace(accept, h.partnerCat, h.payerCat, 1)), 400, "VALIDATION_FAILED")
	check("120.00", "30.00", "60.00")
	for range 2 {
		f.check(f.send("POST", next+"/commands", b.token, "accept-edit", accept), 200, "")
		check("120.00", "30.00", "90.00")
	}
	f.check(f.send("POST", next+"/commands", b.token, "accept-edit", `{"action":"REJECT_EDIT"}`), 409, "IDEMPOTENCY_KEY_REUSED")
	var events int
	if err := f.owner.QueryRow(t.Context(), `
 SELECT count(*) FROM amuniva.audit_events
 WHERE space_id=$1 AND resource_type='SHARED_EXPENSE'
 AND ((resource_id=$2 AND action IN ('SHARED_EXPENSE_VOID_REQUESTED','SHARED_EXPENSE_ALLOCATION_VOID_CONFIRMED'))
 OR (resource_id=$3 AND action IN ('SHARED_EXPENSE_REGISTERED','SHARED_EXPENSE_ALLOCATION_ACCEPTED')))`, h.home.ID, original, id).Scan(&events); err != nil || events != 4 {
		t.Fatalf("expected four audit events, got %d (%v)", events, err)
	}
	if len(contractInbox(t, f, b, "")) != 0 {
		t.Fatal("task survived response")
	}
}

func TestSharedExpenseEditAuthorityAndRejection(t *testing.T) {
	h := newProjectionHousehold(t, "authority")
	f, a, b := h.f, h.payer, h.participant
	outsider := f.register()
	other := createHouseholdFixture(t, f, outsider, "other", `{"name":"Other"}`)
	id := h.share(t, "accepted", "2026-11-30")
	path := h.path + "/" + id + "/replacements"
	body := h.editBody()
	for _, actor := range []budgetUser{b, outsider} {
		f.check(f.send("POST", path, actor.token, "denied", body), 404, "NOT_FOUND")
	}
	f.check(f.send("POST", strings.Replace(path, h.home.ID, other.ID, 1), outsider.token, "wrong-home", body), 404, "NOT_FOUND")
	funding := "/shared-expense-activity/" + id + "/funding"
	f.check(f.send("GET", a.path()+funding, b.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", b.path()+funding, b.token, "", ""), 404, "NOT_FOUND")
	w := f.send("GET", a.path()+funding, a.token, "", "")
	f.check(w, 200, "")
	if !strings.Contains(w.Body.String(), h.payerCard) || !strings.Contains(w.Body.String(), h.payerCat) {
		t.Fatal("missing personal funding")
	}
	f.check(f.send("POST", path, a.token, "wrong-account", strings.Replace(body, h.payerCard, f.account(b, "BANK", "0"), 1)), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", path, a.token, "wrong-payer", strings.Replace(body, a.user, b.user, 1)), 400, "VALIDATION_FAILED")
	edited := f.send("POST", path, a.token, "edit", body)
	f.check(edited, 201, "")
	next := h.path + "/" + decodeBudgetFixture[struct{ ID string }](t, edited).ID
	f.check(f.send("POST", next+"/commands", b.token, "bare", `{"action":"REJECT"}`), 409, "SHARED_EXPENSE_REPLACEMENT_PENDING")
	f.check(f.send("POST", next+"/commands", b.token, "reject", `{"action":"REJECT_EDIT"}`), 200, "")
	for path, status := range map[string]string{h.path + "/" + id: "VOIDED", next: "DISPUTED"} {
		if got := decodeBudgetFixture[struct{ Status string }](t, f.send("GET", path, a.token, "", "")).Status; got != status {
			t.Fatalf("got %s, want %s", got, status)
		}
	}
	if entries := h.history(t, b, "").Transactions; len(entries) != 2 {
		t.Fatal("reject should reverse without creating a new share")
	}
	assertHouseholdReconciliation(t, f, h.home.ID, a, b)
	f.check(f.send("POST", next+"/replacements", a.token, "chain", body), 201, "")

	pending := fmt.Sprintf(`{"payerId":%q,"description":"Antes","expenseDate":"2026-11-28","totalMinor":"300","splitMethod":"EQUAL","members":[{"userId":%q}]}`, a.user, b.user)
	registration := f.send("POST", h.path, b.token, "pending", pending)
	f.check(registration, 201, "")
	pendingPath := h.path + "/" + decodeBudgetFixture[struct{ ID string }](t, registration).ID + "/replacements"
	edit := f.send("POST", pendingPath, b.token, "registrar", pending)
	f.check(edit, 201, "")
	current := h.path + "/" + decodeBudgetFixture[struct{ ID string }](t, edit).ID
	f.check(f.send("POST", current+"/commands", a.token, "confirm", fmt.Sprintf(`{"action":"CONFIRM_PAYER","accountId":%q}`, h.payerCard)), 200, "")
	f.check(f.send("POST", current+"/replacements", b.token, "late", pending), 404, "NOT_FOUND")
	f.check(f.send("POST", pendingPath, b.token, "registrar", pending), 201, "")
	f.check(f.send("DELETE", privacySpacePrefix+h.home.ID+"/membership", b.token, "", ""), 204, "")
	f.check(f.send("POST", pendingPath, b.token, "registrar", pending), 404, "NOT_FOUND")
	f.check(f.send("POST", current+"/commands", b.token, "former", `{"action":"REJECT_EDIT"}`), 404, "NOT_FOUND")
}

func TestSharedExpenseEditRaces(t *testing.T) {
	for _, scenario := range []string{"same-key", "different-key", "payment", "response", "departure"} {
		t.Run(scenario, func(t *testing.T) {
			h := newProjectionHousehold(t, "race-home")
			f, a, b := h.f, h.payer, h.participant
			root := privacySpacePrefix + h.home.ID
			body := h.editBody()
			var id string
			if scenario == "response" {
				w := f.send("POST", h.path, a.token, "original", body)
				f.check(w, 201, "")
				id = decodeBudgetFixture[struct{ ID string }](t, w).ID
			} else {
				id = h.share(t, "original", "2026-11-30")
			}
			path := h.path + "/" + id + "/replacements"
			edit := func() *httptest.ResponseRecorder { return f.send("POST", path, a.token, "edit", body) }
			other := edit
			switch scenario {
			case "different-key":
				other = func() *httptest.ResponseRecorder { return f.send("POST", path, a.token, "second", body) }
			case "payment":
				payment := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"40","effectiveDate":"2026-11-30"}`, a.user, f.account(b, "BANK", "0"))
				other = func() *httptest.ResponseRecorder {
					return f.send("POST", root+"/reimbursements", b.token, "payment", payment)
				}
			case "response":
				accept := fmt.Sprintf(`{"action":"ACCEPT","categoryId":%q}`, h.partnerCat)
				other = func() *httptest.ResponseRecorder {
					return f.send("POST", h.path+"/"+id+"/commands", b.token, "accept", accept)
				}
			case "departure":
				other = func() *httptest.ResponseRecorder { return f.send("DELETE", root+"/membership", b.token, "", "") }
			}
			results := obligationRace(edit, other)
			first, second := results[0], results[1]
			switch scenario {
			case "same-key":
				f.check(first, 201, "")
				f.check(second, 201, "")
				if first.Body.String() != second.Body.String() {
					t.Fatal("different replay")
				}
			case "different-key":
				if first.Code != 201 {
					first, second = second, first
				}
				f.check(first, 201, "")
				f.check(second, 409, "SHARED_EXPENSE_STATE_CONFLICT")
			case "payment":
				if first.Code == 201 {
					f.check(second, 404, "NOT_FOUND")
				} else {
					f.check(first, 409, "SHARED_EXPENSE_REIMBURSEMENT_APPLIED")
					f.check(second, 201, "")
				}
			case "response":
				f.check(first, 201, "")
				if second.Code != 200 {
					f.check(second, 409, "SHARED_EXPENSE_STATE_CONFLICT")
				}
				if items := contractInbox(t, f, b, ""); len(items) != 1 || items[0].Action != "EDIT_RESPONSE" {
					t.Fatal("missing combined response")
				}
			case "departure":
				f.check(second, 204, "")
				if first.Code != 201 {
					f.check(first, 400, "VALIDATION_FAILED")
				} else {
					f.check(f.send("POST", h.path+"/"+id+"/commands", a.token, "close", `{"action":"ADMIN_CLOSE"}`), 200, "")
					if items := contractInbox(t, f, b, ""); len(items) != 1 || items[0].Action != "ADMIN_VOID_CONFIRMATION" || items[0].TotalMinor != "" {
						t.Fatal("expected private reversal after departure")
					}
				}
			}
			var n int
			if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.shared_expense_replacements WHERE space_id=$1`, h.home.ID).Scan(&n); err != nil || (first.Code == 201 && n != 1) || (first.Code != 201 && n != 0) {
				t.Fatalf("replacement count %d, error %v", n, err)
			}
			assertHouseholdReconciliation(t, f, h.home.ID, a, b)
		})
	}
}

func TestSharedExpenseEditBlocksSettlementAndGift(t *testing.T) {
	h := newProjectionHousehold(t, "blocked")
	f, a, b := h.f, h.payer, h.participant
	id := h.share(t, "paid", "2026-11-30")
	path := h.path + "/" + id + "/replacements"
	payments := privacySpacePrefix + h.home.ID + "/reimbursements"
	payment := fmt.Sprintf(`{"counterpartyId":%q,"accountId":%q,"amountMinor":"40","effectiveDate":"2026-11-30"}`, a.user, f.account(b, "BANK", "0"))
	w := f.send("POST", payments, b.token, "payment", payment)
	f.check(w, 201, "")
	f.check(f.send("POST", path, a.token, "edit", h.editBody()), 409, "SHARED_EXPENSE_REIMBURSEMENT_APPLIED")
	confirm := fmt.Sprintf(`{"action":"CONFIRM","counterpartyId":%q,"accountId":%q}`, b.user, f.account(a, "BANK", "0"))
	f.check(f.send("POST", payments+"/"+decodeBudgetFixture[struct{ ID string }](t, w).ID+"/commands", a.token, "confirm", confirm), 200, "")
	f.check(f.send("POST", path, a.token, "edit", h.editBody()), 409, "SHARED_EXPENSE_REIMBURSEMENT_APPLIED")
	gift := h.share(t, "gift", "2026-11-30")
	f.check(f.send("POST", h.path+"/"+gift+"/gift", a.token, "forgive", fmt.Sprintf(`{"participantId":%q,"categoryId":%q}`, b.user, h.payerCat)), 204, "")
	f.check(f.send("POST", h.path+"/"+gift+"/replacements", a.token, "edit", h.editBody()), 409, "SHARED_EXPENSE_STATE_CONFLICT")
}

func TestSharedExpenseEditChangesMonthFundingAndMembers(t *testing.T) {
	h := newProjectionHousehold(t, "changed-members")
	f, a, b := h.f, h.payer, h.participant
	c := f.register()
	addHouseholdFixtureMember(f, h.home.ID, c.user, "MEMBER")
	old := h.share(t, "original", "2026-11-30")
	nov := f.createHomeBudget(a, h.home.ID, "2026-11", false)
	oct := f.createHomeBudget(a, h.home.ID, "2026-10", false)
	base := homeBudgetPath(h.home.ID) + "/"
	f.check(f.editHomeBudget(a, "PUT", base+nov.ID+"/expenses/"+old, nov.Version, fmt.Sprintf(`{"categoryId":%q}`, nov.Categories[0].ID)), 204, "")
	bank := f.account(a, "BANK", "0")
	cat := f.category(a, "EXPENSE", 1)
	body := strings.NewReplacer(h.payerCard, bank, h.payerCat, cat, h.participant.user, c.user, "2026-11-29", "2026-10-29").Replace(h.editBody())
	w := f.send("POST", h.path+"/"+old+"/replacements", a.token, "move", body)
	f.check(w, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, w).ID
	if f.homeDetail(a, base+nov.ID).Totals.Spent != "0.00" || f.homeDetail(a, base+oct.ID).Categories[0].Spent != "120.00" {
		t.Fatal("classification or spending in wrong month")
	}
	if tasks := contractInbox(t, f, b, ""); len(tasks) != 1 || tasks[0].Action != "ALLOCATION_VOID_CONFIRMATION" || tasks[0].ExpenseID != old {
		t.Fatal("removed participant must only reverse")
	}
	if tasks := contractInbox(t, f, c, ""); len(tasks) != 1 || tasks[0].Action != "EDIT_RESPONSE" || tasks[0].ExpenseID != id {
		t.Fatal("added participant must respond")
	}
	f.check(f.send("POST", h.path+"/"+id+"/commands", b.token, "not-in-split", `{"action":"REJECT_EDIT"}`), 404, "NOT_FOUND")
	f.check(f.send("POST", h.path+"/"+old+"/commands", b.token, "reverse", `{"action":"CONFIRM_VOID"}`), 200, "")
	accept := fmt.Sprintf(`{"action":"ACCEPT_EDIT","categoryId":%q}`, f.category(c, "EXPENSE", 0))
	f.check(f.send("POST", h.path+"/"+id+"/commands", c.token, "added", accept), 200, "")
	funding := f.send("GET", a.path()+"/shared-expense-activity/"+id+"/funding", a.token, "", "")
	f.check(funding, 200, "")
	if !strings.Contains(funding.Body.String(), bank) || !strings.Contains(funding.Body.String(), cat) {
		t.Fatal("funding change missing")
	}
	assertHouseholdReconciliation(t, f, h.home.ID, a, b, c)
}
