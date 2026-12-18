//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

type obligationFixture struct {
	budgetFixture
	user budgetUser
}

func (f obligationFixture) request(method, route, key, body string) *httptest.ResponseRecorder {
	return f.send(method, f.user.path()+route, f.user.token, key, body)
}

func (f obligationFixture) createWeekly(key string) planning.Obligation {
	f.t.Helper()
	const body = `{"name":"Servicios","expectedAmount":"15","recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":1},"startDate":"2026-11-30","reminderDays":3,"reminderEnabled":true}`
	w := f.request("POST", "/obligations", key, body)
	f.check(w, 201, "")
	row := decodeBudgetFixture[planning.Obligation](f.t, w)
	if row.ExpectedAmount != "15.00" || row.Status != "ACTIVE" || row.ID[14] != '7' || row.ReminderDays == nil || *row.ReminderDays != 3 || !row.ReminderEnabled ||
		w.Header().Get("Location") != f.user.path()+"/obligations/"+row.ID {
		f.t.Fatalf("unexpected obligation: %+v", row)
	}
	return row
}

const occurrenceRange = "/obligation-occurrences?from=2026-11-30&to=2026-12-31"

func occurrenceRoute(id string) string { return "/obligation-occurrences/" + id }

func (f obligationFixture) occurrences() []planning.Occurrence {
	f.t.Helper()
	w := f.request("GET", occurrenceRange, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[planning.OccurrencePage](f.t, w).Occurrences
}

func obligationRace(a, b func() *httptest.ResponseRecorder) [2]*httptest.ResponseRecorder {
	var wg sync.WaitGroup
	start := make(chan struct{})
	var result [2]*httptest.ResponseRecorder
	for i, send := range []func() *httptest.ResponseRecorder{a, b} {
		wg.Go(func() { <-start; result[i] = send() })
	}
	close(start)
	wg.Wait()
	return result
}

func (f obligationFixture) ledgerSnapshot() [5]int64 {
	f.t.Helper()
	var result [5]int64
	err := f.runtime.QueryRow(f.t.Context(), `
SELECT (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id=$1),
       (SELECT count(*) FROM amuniva.journal_entries WHERE space_id=$1),
       (SELECT count(*) FROM amuniva.journal_postings p JOIN amuniva.journal_entries j ON j.id=p.journal_entry_id WHERE j.space_id=$1),
       (SELECT count(*) FROM amuniva.ledger_account_balances b JOIN amuniva.ledger_accounts a ON a.id=b.ledger_account_id WHERE a.space_id=$1),
       (SELECT COALESCE(sum(abs(b.debit_total_minor-b.credit_total_minor)),0)::bigint FROM amuniva.ledger_account_balances b
           JOIN amuniva.ledger_accounts a ON a.id=b.ledger_account_id WHERE a.space_id=$1)`, f.user.space).
		Scan(&result[0], &result[1], &result[2], &result[3], &result[4])
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func TestObligationsGenerationAndPayment(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	category := f.category(f.user, "EXPENSE", 0)
	initialLedger := f.ledgerSnapshot()
	o := f.createWeekly("utilities")
	if again := f.createWeekly("utilities"); again.ID != o.ID {
		t.Fatal("create replay changed obligation")
	}
	if after := f.ledgerSnapshot(); after != initialLedger {
		t.Fatalf("creating an obligation touched ledger: %v -> %v", initialLedger, after)
	}
	// Remove the initial projection to exercise actual concurrent insertion on lazy listing.
	f.exec("DELETE FROM amuniva.obligation_occurrences WHERE space_id=$1", f.user.space)
	list := func() *httptest.ResponseRecorder { return f.request("GET", occurrenceRange, "", "") }
	pages := obligationRace(list, list)
	for _, w := range pages {
		f.check(w, 200, "")
	}
	if pages[0].Body.String() != pages[1].Body.String() {
		t.Fatal("concurrent lists returned different occurrence IDs")
	}
	items := f.occurrences()
	if len(items) != 5 || items[0].DueDate != "2026-11-30" || items[4].DueDate != "2026-12-28" {
		t.Fatalf("unexpected projection: %+v", items)
	}
	if after := f.ledgerSnapshot(); after != initialLedger {
		t.Fatalf("generating occurrences touched ledger: %v -> %v", initialLedger, after)
	}
	first, second, third := occurrenceRoute(items[0].ID), occurrenceRoute(items[1].ID), occurrenceRoute(items[2].ID)
	f.check(f.request("PATCH", first, "", `{"expectedAmount":"16.22"}`), 204, "")
	body := fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"amount":"17.20","effectiveDate":"2026-11-30"}`, bank, category)
	f.check(f.request("POST", first+"/pay", "pay-one", body), 204, "")
	f.check(f.request("POST", first+"/pay", "pay-one", body), 204, "")
	f.check(f.request("POST", first+"/pay", "pay-one", fmt.Sprintf(`{"accountId":%q,"amount":"18","effectiveDate":"2026-11-30"}`, bank)), 409, "IDEMPOTENCY_KEY_REUSED")
	paid := f.occurrences()[0]
	if paid.Status != "PAID" || paid.ExpectedAmount != "16.22" || paid.PaidAmount == nil || *paid.PaidAmount != "17.20" || paid.PaidAt == nil || paid.TransactionID == nil {
		t.Fatalf("unexpected payment: %+v", paid)
	}
	if after := f.ledgerSnapshot(); after[0] != initialLedger[0]+1 || after[1] != initialLedger[1]+1 || after[2] != initialLedger[2]+2 {
		t.Fatalf("unexpected ledger after payment/replay: %v -> %v", initialLedger, after)
	}

	f.check(f.request("POST", second+"/skip", "", ""), 204, "")
	pay := func(key string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return f.request("POST", third+"/pay", key, body) }
	}
	parallel := obligationRace(pay("race-pay-1"), pay("race-pay-2"))
	checkObligationRace(t, parallel)
	if after := f.ledgerSnapshot(); after[0] != initialLedger[0]+2 || after[1] != initialLedger[1]+2 || after[2] != initialLedger[2]+4 {
		t.Fatalf("unexpected ledger after concurrent payment: %v -> %v", initialLedger, after)
	}

	f.check(f.request("PATCH", "/obligations/"+o.ID, "", `{"recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":2}}`), 204, "")
	projected := f.occurrences()
	for _, i := range []int{0, 1, 2} {
		want := "PAID"
		if i == 1 {
			want = "SKIPPED"
		}
		if !slices.ContainsFunc(projected, func(row planning.Occurrence) bool { return row.ID == items[i].ID && row.Status == want }) {
			t.Fatalf("rule edit removed a %s occurrence", want)
		}
	}
	if slices.ContainsFunc(projected, func(row planning.Occurrence) bool { return row.ID == items[3].ID }) ||
		!slices.ContainsFunc(projected, func(row planning.Occurrence) bool { return row.DueDate == "2026-12-01" && row.Status == "PENDING" }) {
		t.Fatal("rule edit did not replace future pending dates")
	}

	f.check(f.request("POST", "/transactions/"+*paid.TransactionID+"/reversal", "reverse-payment", ""), 201, "")
	reopened := f.occurrences()[0]
	if reopened.ID != paid.ID || reopened.Status != "PENDING" || reopened.PaidAmount != nil || reopened.PaidAt != nil || reopened.TransactionID != nil {
		t.Fatalf("reversal failed to reopen paid occurrence: %+v", reopened)
	}
	// The original payment key continues to replay after a reversal.
	f.check(f.request("POST", first+"/pay", "pay-one", body), 204, "")
	after := f.ledgerSnapshot()
	if after[0] != initialLedger[0]+3 || after[1] != initialLedger[1]+3 || after[2] != initialLedger[2]+6 || after[4] != initialLedger[4] {
		t.Fatalf("payment and reversal did not preserve expected ledger totals: %v -> %v", initialLedger, after)
	}
	var invalidEntries int
	if err := f.runtime.QueryRow(t.Context(), `
SELECT count(*) FROM (
    SELECT j.id FROM amuniva.journal_entries j
    JOIN amuniva.journal_postings p ON p.journal_entry_id=j.id
    WHERE j.space_id=$1 GROUP BY j.id
    HAVING sum(p.debit_minor-p.credit_minor) <> 0
) bad`, f.user.space).Scan(&invalidEntries); err != nil || invalidEntries != 0 {
		t.Fatalf("unbalanced journal entries: %d, %v", invalidEntries, err)
	}
	var auditedMovement string
	if err := f.runtime.QueryRow(t.Context(), `
SELECT related_transaction_public_id::text FROM amuniva.audit_events
WHERE space_id=$1 AND resource_id=$2 AND action='OCCURRENCE_UNLINKED_BY_REVERSAL'`,
		f.user.space, paid.ID).Scan(&auditedMovement); err != nil || auditedMovement != *paid.TransactionID {
		t.Fatalf("reversal audit did not identify the original movement: %s, %v", auditedMovement, err)
	}

	f.check(f.request("DELETE", second+"/skip", "", ""), 204, "")
	f.check(f.request("DELETE", "/obligations/"+o.ID, "", ""), 204, "")
	f.check(f.request("DELETE", "/obligations/"+o.ID, "", ""), 204, "")
	for _, action := range []string{"OBLIGATION_CREATED", "OBLIGATION_UPDATED", "OBLIGATION_ARCHIVED",
		"OCCURRENCE_PAID", "OCCURRENCE_SKIPPED", "OCCURRENCE_UNSKIPPED", "OCCURRENCE_AMOUNT_UPDATED", "OCCURRENCE_UNLINKED_BY_REVERSAL"} {
		var count int
		if err := f.runtime.QueryRow(t.Context(), "SELECT count(*) FROM amuniva.audit_events WHERE space_id=$1 AND action=$2", f.user.space, action).Scan(&count); err != nil {
			t.Fatal(err)
		}
		want := 1
		if action == "OCCURRENCE_PAID" {
			want = 2
		}
		if count != want {
			t.Fatalf("audit %s returned %d, want %d", action, count, want)
		}
	}
}

func checkObligationRace(t *testing.T, results [2]*httptest.ResponseRecorder) {
	t.Helper()
	codes := []int{results[0].Code, results[1].Code}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{204, 409}) {
		t.Fatalf("expected 204 and 409; got %d %s / %d %s", results[0].Code, results[0].Body, results[1].Code, results[1].Body)
	}
}

func TestObligationsLinkAndAuthorization(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	other := f.register()
	bank, foreignBank := f.account(f.user, "BANK", "100"), f.account(other, "BANK", "100")
	const day = "2026-11-30"
	o := f.createWeekly("new")
	rows := f.occurrences()
	if len(rows) < 2 {
		t.Fatalf("need two occurrences, got %d", len(rows))
	}
	first, second := occurrenceRoute(rows[0].ID), occurrenceRoute(rows[1].ID)
	valid := f.movement(f.user, "expense", "EXPENSE", bank, "", "", "10", day)
	foreign := f.movement(other, "expense", "EXPENSE", foreignBank, "", "", "10", day)
	income := f.movement(f.user, "income", "INCOME", bank, "", "", "10", day)
	reversed := f.movement(f.user, "expense-reversed", "EXPENSE", bank, "", "", "10", day)
	f.check(f.request("POST", "/transactions/"+reversed.ID+"/reversal", "reverse", ""), 201, "")
	linkBody := func(id string) string { return fmt.Sprintf(`{"transactionId":%q}`, id) }
	link := func(path, key, id string) *httptest.ResponseRecorder {
		return f.request("POST", path+"/link", key, linkBody(id))
	}
	f.check(link(first, "foreign", foreign.ID), 404, "NOT_FOUND")
	f.check(link(first, "income", income.ID), 400, "VALIDATION_FAILED")
	f.check(link(first, "reversed", reversed.ID), 409, "ALREADY_REVERSED")

	before := f.ledgerSnapshot()
	race := obligationRace(func() *httptest.ResponseRecorder { return link(first, "first", valid.ID) },
		func() *httptest.ResponseRecorder { return link(second, "second", valid.ID) })
	checkObligationRace(t, race)
	winner, loser, key := first, second, "first"
	if race[1].Code == 204 {
		winner, loser, key = second, first, "second"
	}
	f.check(link(winner, key, valid.ID), 204, "")
	f.check(link(loser, key, valid.ID), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(link(loser, "already-linked", valid.ID), 409, "OBLIGATION_STATE_CONFLICT")
	f.check(f.request("DELETE", winner+"/link", "", ""), 204, "")
	f.check(link(winner, key, valid.ID), 204, "")
	f.check(link(loser, "link-again", valid.ID), 204, "")
	if after := f.ledgerSnapshot(); after != before {
		t.Fatalf("link and unlink touched ledger: %v -> %v", before, after)
	}

	card := f.account(f.user, "CREDIT_CARD", "0")
	purchase := f.movement(f.user, "purchase", "EXPENSE", card, "", "", "20", day)
	cardPayment := f.movement(f.user, "card-pay", "CARD_PAYMENT", bank, card, "", "20", day)
	f.check(link(winner, "credit-card-purchase", purchase.ID), 204, "")
	f.check(f.request("DELETE", winner+"/link", "", ""), 204, "")
	f.check(link(winner, "card-payment", cardPayment.ID), 204, "")
	f.check(f.request("POST", "/transactions/"+cardPayment.ID+"/reversal", "reverse-card", ""), 201, "")
	if !slices.ContainsFunc(f.occurrences(), func(item planning.Occurrence) bool {
		return occurrenceRoute(item.ID) == winner && item.Status == "PENDING" && item.TransactionID == nil
	}) {
		t.Fatal("card payment reversal did not reopen occurrence")
	}

	contested := f.movement(f.user, "contested", "EXPENSE", bank, "", "", "3", day)
	parallel := obligationRace(func() *httptest.ResponseRecorder { return link(winner, "contested-link", contested.ID) },
		func() *httptest.ResponseRecorder {
			return f.request("POST", "/transactions/"+contested.ID+"/reversal", "contested-reverse", "")
		})
	f.check(parallel[1], 201, "")
	if parallel[0].Code != 204 {
		f.check(parallel[0], 409, "ALREADY_REVERSED")
	}
	for _, occurrence := range f.occurrences() {
		if occurrence.TransactionID != nil && *occurrence.TransactionID == contested.ID {
			t.Fatal("concurrent link persisted a reversed movement")
		}
	}

	cash := f.account(f.user, "CASH", "0")
	before = f.ledgerSnapshot()
	cashPayment := fmt.Sprintf(`{"accountId":%q,"amount":"1","effectiveDate":%q}`, cash, day)
	f.check(f.request("POST", winner+"/pay", "cash-failure", cashPayment), 422, "INSUFFICIENT_CASH")
	if after := f.ledgerSnapshot(); after != before {
		t.Fatalf("failed payment changed ledger: %v -> %v", before, after)
	}
	for _, row := range f.occurrences() {
		if occurrenceRoute(row.ID) == winner && row.Status != "PENDING" {
			t.Fatal("failed payment changed occurrence status")
		}
	}

	var household string
	if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.spaces (kind,currency_code,name)
		VALUES ('HOUSEHOLD','USD','Hogar') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	f.exec("INSERT INTO amuniva.space_memberships (space_id,space_kind,user_id,role) VALUES ($1,'HOUSEHOLD',$2,'ADMIN')", household, f.user.user)
	root := "/obligations"
	item := root + "/" + o.ID
	for _, tc := range []struct{ method, path, body string }{
		{"GET", root, ""}, {"POST", root, "{}"}, {"GET", item, ""}, {"PATCH", item, "{}"}, {"DELETE", item, ""},
		{"GET", occurrenceRange, ""}, {"PATCH", first, `{"expectedAmount":"2"}`},
		{"POST", first + "/link", linkBody(valid.ID)}, {"DELETE", first + "/link", ""},
		{"POST", first + "/pay", fmt.Sprintf(`{"accountId":%q,"amount":"1","effectiveDate":%q}`, bank, day)},
		{"POST", first + "/skip", ""}, {"DELETE", first + "/skip", ""},
	} {
		f.check(f.send(tc.method, f.user.path()+tc.path, other.token, "cross", tc.body), 404, "NOT_FOUND")
		f.check(f.send(tc.method, "/api/v1/spaces/"+household+tc.path, f.user.token, "house", tc.body), 404, "NOT_FOUND")
		if tc.path != root && tc.path != occurrenceRange {
			f.check(f.send(tc.method, other.path()+tc.path, other.token, "foreign-id", tc.body), 404, "NOT_FOUND")
		}
	}
}
