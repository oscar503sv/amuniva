//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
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
	f.exec("UPDATE amuniva.obligations SET materialized_through=NULL WHERE space_id=$1", f.user.space)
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

func TestObligationPaymentDescriptionAndMovementLink(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	other := f.register()
	bank, foreignBank := f.account(f.user, "BANK", "100"), f.account(other, "BANK", "100")
	o := f.createWeekly("Servicios")
	items := f.occurrences()
	if len(items) < 2 {
		t.Fatalf("need two occurrences, got %d", len(items))
	}
	first, second := occurrenceRoute(items[0].ID), occurrenceRoute(items[1].ID)
	payBody := func(description string) string {
		field := ""
		if description != "" {
			field = fmt.Sprintf(`,"description":%s`, description)
		}
		return fmt.Sprintf(`{"accountId":%q,"categoryId":null,"amount":"5","effectiveDate":"2026-11-30"%s}`, bank, field)
	}
	before := f.ledgerSnapshot()
	for _, body := range []string{
		payBody(`"   "`),
		payBody(`"line\nbreak"`),
		payBody(`"a\u200Db"`),
		payBody(fmt.Sprintf("%q", strings.Repeat("ñ", 501))),
	} {
		w := f.request("POST", first+"/pay", "invalid-description", body)
		f.check(w, 400, "VALIDATION_FAILED")
		if !strings.Contains(w.Body.String(), `"fields":["description"]`) {
			t.Fatalf("invalid description did not report the field: %s", w.Body)
		}
	}
	if f.ledgerSnapshot() != before || f.occurrences()[0].Status != "PENDING" {
		t.Fatal("invalid description changed planning or ledger state")
	}

	const paidDescription = `"  Cafe\u0301 privado  "`
	f.check(f.request("POST", first+"/pay", "pay-description", payBody(paidDescription)), 204, "")
	// The replay hashes the normalized description.
	f.check(f.request("POST", first+"/pay", "pay-description", payBody(`"Café privado"`)), 204, "")
	f.check(f.request("POST", first+"/pay", "pay-description", payBody(`"Otra descripción"`)), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.request("POST", first+"/pay", "pay-description", payBody("")), 409, "IDEMPOTENCY_KEY_REUSED")

	paid := f.occurrences()[0]
	if paid.Status != "PAID" || paid.TransactionID == nil {
		t.Fatalf("payment did not link the occurrence: %+v", paid)
	}
	detail := f.movementDetail(paid)
	if detail.Description == nil || *detail.Description != "Café privado" {
		t.Fatalf("payment description = %v", detail.Description)
	}
	assertObligationPayment(t, detail, paid.ID, o.ID, o.Name, paid.DueDate)
	listed := f.listedMovements()
	if !slices.ContainsFunc(listed, func(item transactions.Movement) bool {
		return item.ID == *paid.TransactionID && item.ObligationPayment != nil &&
			item.ObligationPayment.OccurrenceID == paid.ID && item.ObligationPayment.ObligationID == o.ID &&
			item.ObligationPayment.ObligationName == o.Name && item.ObligationPayment.DueDate == paid.DueDate
	}) {
		t.Fatalf("history did not expose the obligation payment: %+v", listed)
	}

	// Another user cannot read the payment through its own space, and its own
	// list never includes the foreign movement or link metadata.
	f.check(f.send("GET", other.path()+"/transactions/"+*paid.TransactionID, other.token, "", ""), 404, "NOT_FOUND")
	foreignMovement := f.movement(other, "foreign", "EXPENSE", foreignBank, "", "", "5", "2026-11-30")
	if foreignMovement.ObligationPayment != nil {
		t.Fatal("unrelated movement exposed obligation payment data")
	}
	for _, item := range f.listedMovementsFor(other) {
		if item.ID == *paid.TransactionID || item.ObligationPayment != nil {
			t.Fatalf("foreign listing leaked obligation payment data: %+v", item)
		}
	}

	f.check(f.request("DELETE", first+"/link", "", ""), 204, "")
	if after := f.movementDetail(paid); after.ObligationPayment != nil {
		t.Fatalf("unlink kept obligation payment: %+v", after.ObligationPayment)
	}
	f.check(f.request("POST", first+"/link", "link-again", fmt.Sprintf(`{"transactionId":%q}`, *paid.TransactionID)), 204, "")
	assertObligationPayment(t, f.movementDetail(paid), paid.ID, o.ID, o.Name, paid.DueDate)
	f.check(f.request("DELETE", first+"/link", "", ""), 204, "")
	if after := f.movementDetail(paid); after.ObligationPayment != nil {
		t.Fatalf("second unlink kept obligation payment: %+v", after.ObligationPayment)
	}

	// Omitting the description defaults to the obligation name, and reversal
	// removes the link from both the original and the reversal.
	f.check(f.request("POST", second+"/pay", "pay-default", payBody("")), 204, "")
	defaultPaid := f.occurrences()[1]
	if defaultPaid.Status != "PAID" || defaultPaid.TransactionID == nil {
		t.Fatalf("default payment did not link the occurrence: %+v", defaultPaid)
	}
	defaultDetail := f.movementDetail(defaultPaid)
	if defaultDetail.Description == nil || *defaultDetail.Description != o.Name {
		t.Fatalf("default description = %v, want %q", defaultDetail.Description, o.Name)
	}
	assertObligationPayment(t, defaultDetail, defaultPaid.ID, o.ID, o.Name, defaultPaid.DueDate)
	reversalResponse := f.request("POST", "/transactions/"+*defaultPaid.TransactionID+"/reversal", "reverse-default", "")
	f.check(reversalResponse, 201, "")
	reversal := decodeBudgetFixture[transactions.Movement](t, reversalResponse)
	if reversal.ObligationPayment != nil {
		t.Fatalf("reversal exposed obligation payment: %+v", reversal.ObligationPayment)
	}
	original := f.movementDetail(defaultPaid)
	if original.ObligationPayment != nil {
		t.Fatalf("reversal kept obligation payment on the original: %+v", original.ObligationPayment)
	}
	reopened := f.occurrences()[1]
	if reopened.Status != "PENDING" || reopened.TransactionID != nil {
		t.Fatalf("reversal did not reopen the occurrence: %+v", reopened)
	}
}

func (f obligationFixture) movementDetail(item planning.Occurrence) transactions.Movement {
	f.t.Helper()
	w := f.request("GET", "/transactions/"+*item.TransactionID, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[transactions.Movement](f.t, w)
}

func (f obligationFixture) listedMovementsFor(user budgetUser) []transactions.Movement {
	f.t.Helper()
	w := f.send("GET", user.path()+"/transactions?limit=100", user.token, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[struct {
		Transactions []transactions.Movement `json:"transactions"`
	}](f.t, w).Transactions
}

func (f obligationFixture) listedMovements() []transactions.Movement {
	f.t.Helper()
	return f.listedMovementsFor(f.user)
}

func assertObligationPayment(t *testing.T, item transactions.Movement, occurrenceID, obligationID, name, dueDate string) {
	t.Helper()
	link := item.ObligationPayment
	if link == nil || link.OccurrenceID != occurrenceID || link.ObligationID != obligationID ||
		link.ObligationName != name || link.DueDate != dueDate {
		t.Fatalf("unexpected obligation payment link: %+v", link)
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
	f.check(link(first, "income", income.ID), 422, "OBLIGATION_PAYMENT_TYPE_MISMATCH")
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
	f.check(link(winner, "wrong-card-payment", cardPayment.ID), 422, "OBLIGATION_PAYMENT_TYPE_MISMATCH")
	f.cardObligation(f.user, "bill", fmt.Sprintf(`{"name":"Tarjeta","expectedAmount":"20","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":1},"startDate":"2026-12-01","endDate":"2026-12-01"}`, card))
	bill := occurrenceRoute(occurrenceOnDate(t, f.occurrences(), "2026-12-01").ID)
	f.check(link(bill, "card-payment", cardPayment.ID), 204, "")
	f.check(f.request("POST", "/transactions/"+cardPayment.ID+"/reversal", "reverse-card", ""), 201, "")
	if !slices.ContainsFunc(f.occurrences(), func(item planning.Occurrence) bool {
		return occurrenceRoute(item.ID) == bill && item.Status == "PENDING" && item.TransactionID == nil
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
		{"GET", summaryRange, ""},
		{"GET", occurrenceRange, ""}, {"PATCH", first, `{"expectedAmount":"2"}`},
		{"POST", first + "/link", linkBody(valid.ID)}, {"DELETE", first + "/link", ""},
		{"POST", first + "/pay", fmt.Sprintf(`{"accountId":%q,"amount":"1","effectiveDate":%q}`, bank, day)},
		{"POST", first + "/skip", ""}, {"DELETE", first + "/skip", ""},
	} {
		f.check(f.send(tc.method, f.user.path()+tc.path, other.token, "cross", tc.body), 404, "NOT_FOUND")
		f.check(f.send(tc.method, "/api/v1/spaces/"+household+tc.path, f.user.token, "house", tc.body), 404, "NOT_FOUND")
		if tc.path != root && tc.path != occurrenceRange && tc.path != summaryRange {
			f.check(f.send(tc.method, other.path()+tc.path, other.token, "foreign-id", tc.body), 404, "NOT_FOUND")
		}
	}
}

func TestObligationBackfillAndCoveredList(t *testing.T) {
	clock := time.Date(2025, 11, 30, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	create := func(key, start, end, status string) planning.Obligation {
		w := f.request("POST", "/obligations", key, fmt.Sprintf(
			`{"name":"Plan","expectedAmount":"5","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":1},"startDate":%q,"endDate":%s,"status":%q}`,
			start, end, status))
		f.check(w, 201, "")
		return decodeBudgetFixture[planning.Obligation](t, w)
	}
	list := func(from, to string) *httptest.ResponseRecorder {
		return f.request("GET", "/obligation-occurrences?from="+from+"&to="+to, "", "")
	}
	rows := func(from, to string) []planning.Occurrence {
		w := list(from, to)
		f.check(w, 200, "")
		return decodeBudgetFixture[planning.OccurrencePage](t, w).Occurrences
	}
	active := create("active", "2025-12-01", `"2026-08-01"`, "ACTIVE")
	paused := create("paused", "2025-12-01", "null", "PAUSED")
	archived := create("archive", "2025-12-01", "null", "ACTIVE")
	f.check(f.request("DELETE", "/obligations/"+archived.ID, "", ""), 204, "")
	initial := rows("2025-12-01", "2026-02-28")
	if len(initial) != 3 {
		t.Fatalf("unexpected initial projection: %+v", initial)
	}
	bank := f.account(f.user, "BANK", "100")
	payment := fmt.Sprintf(`{"accountId":%q,"amount":"5","effectiveDate":"2025-11-30"}`, bank)
	f.check(f.request("POST", occurrenceRoute(initial[0].ID)+"/pay", "paid", payment), 204, "")
	f.check(f.request("POST", occurrenceRoute(initial[1].ID)+"/skip", "", ""), 204, "")

	// More than 90 days have elapsed and the requested range is entirely past.
	clock = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	backfill := func() *httptest.ResponseRecorder { return list("2026-03-01", "2026-10-31") }
	replies := obligationRace(backfill, backfill)
	for _, w := range replies {
		f.check(w, 200, "")
		page := decodeBudgetFixture[planning.OccurrencePage](t, w)
		if len(page.Occurrences) != 6 || page.Occurrences[0].DueDate != "2026-03-01" || page.Occurrences[5].DueDate != "2026-08-01" {
			t.Fatalf("unexpected catch-up: %+v", page)
		}
		for _, occurrence := range page.Occurrences {
			if occurrence.ObligationID != active.ID || occurrence.Status != "PENDING" {
				t.Fatalf("unexpected catch-up state: %+v", occurrence)
			}
		}
	}
	if replies[0].Body.String() != replies[1].Body.String() || backfill().Body.String() != replies[0].Body.String() {
		t.Fatal("backfill was not idempotent under sequential and concurrent requests")
	}
	after := rows("2025-12-01", "2026-02-28")
	if len(after) != len(initial) || after[0].ID != initial[0].ID || after[0].Status != "PAID" ||
		after[1].ID != initial[1].ID || after[1].Status != "SKIPPED" {
		t.Fatalf("backfill replaced paid or skipped occurrences: %+v", after)
	}

	// A covered listing must complete even with an exclusive row lock held
	// by an independent database connection.
	lock, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(t.Context()) }()
	if _, err := lock.Exec(t.Context(), "SELECT id FROM amuniva.obligations WHERE public_id=$1 FOR UPDATE", active.ID); err != nil {
		t.Fatal(err)
	}
	f.check(backfill(), 200, "")
	f.check(f.request("GET", summaryRange, "", ""), 200, "")
	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}

	old := create("old", "2022-01-01", "null", "ACTIVE")
	recent := create("recent", "2026-10-01", "null", "ACTIVE")
	for _, tc := range []struct{ id, first string }{
		{old.ID, "2025-12-01"}, {recent.ID, "2026-10-01"},
	} {
		var first string
		if err := f.runtime.QueryRow(t.Context(), `
SELECT min(v.due_date)::text FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id=v.obligation_id WHERE v.space_id=$1 AND o.public_id=$2`,
			f.user.space, tc.id).Scan(&first); err != nil || first != tc.first {
			t.Fatalf("first occurrence = %q, want %q, error %v", first, tc.first, err)
		}
	}
	if slices.ContainsFunc(rows("2026-01-01", "2026-11-30"), func(o planning.Occurrence) bool {
		return o.ObligationID == paused.ID || o.ObligationID == archived.ID
	}) {
		t.Fatal("inactive obligation generated occurrences")
	}
	f.check(f.request("PATCH", "/obligations/"+paused.ID, "", `{"status":"ACTIVE"}`), 204, "")
	if slices.ContainsFunc(rows("2025-12-01", "2026-11-30"), func(o planning.Occurrence) bool {
		return o.ObligationID == paused.ID
	}) {
		t.Fatal("resuming a paused obligation backfilled suspended dates")
	}

	// An existing schedule also respects the cap after an extended absence.
	// Today is 2028-11-30, so 366 days back is exactly 2027-11-30.
	clock = time.Date(2028, 11, 30, 12, 0, 0, 0, time.UTC)
	w := f.request("POST", "/obligations", "capped", `{"name":"Tope","expectedAmount":"5","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":30},"startDate":"2020-01-30","status":"ACTIVE"}`)
	f.check(w, 201, "")
	capped := decodeBudgetFixture[planning.Obligation](t, w)
	got := rows("2027-06-01", "2028-05-31")
	if !slices.ContainsFunc(got, func(o planning.Occurrence) bool { return o.ObligationID == capped.ID && o.DueDate == "2027-11-30" }) {
		t.Fatalf("past-start obligation missed the cap boundary: %+v", got)
	}
	if slices.ContainsFunc(got, func(o planning.Occurrence) bool { return o.DueDate < "2027-11-30" }) {
		t.Fatalf("backfill exceeded the 366-day cap: %+v", got)
	}
	for _, id := range []string{old.ID, recent.ID} {
		if !slices.ContainsFunc(got, func(o planning.Occurrence) bool { return o.ObligationID == id && o.DueDate == "2027-12-01" }) {
			t.Fatalf("existing schedule %s did not catch up within cap: %+v", id, got)
		}
	}
	var first string
	if err := f.runtime.QueryRow(t.Context(), `
SELECT min(v.due_date)::text FROM amuniva.obligation_occurrences v
JOIN amuniva.obligations o ON o.id=v.obligation_id WHERE v.space_id=$1 AND o.public_id=$2`,
		f.user.space, capped.ID).Scan(&first); err != nil || first != "2027-11-30" {
		t.Fatalf("first capped occurrence = %q, error %v", first, err)
	}
}

func TestArchivedObligationAndArchivedPaymentAccount(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	category := f.category(f.user, "EXPENSE", 0)
	body := fmt.Sprintf(`{"name":"Renta","expectedAmount":"15","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":30},"startDate":"2026-11-30","categoryId":%q,"suggestedAccountId":%q,"endDate":null,"reminderDays":null,"reminderEnabled":false}`, category, bank)
	w := f.request("POST", "/obligations", "archive-fields", body)
	f.check(w, 201, "")
	row := decodeBudgetFixture[planning.Obligation](t, w)
	path := "/obligations/" + row.ID
	expense := f.movement(f.user, "archive-expense", "EXPENSE", bank, "", "", "10", "2026-11-30")
	f.check(f.request("POST", "/accounts/"+bank+"/archive", "", ""), 200, "")
	f.check(f.request("DELETE", path, "", ""), 204, "")
	before := f.request("GET", path, "", "")
	f.check(before, 200, "")
	for _, patch := range []string{"{}", body, `{"status":"ARCHIVED","expectedAmount":"15.00"}`} {
		f.check(f.request("PATCH", path, "", patch), 204, "")
	}
	after := f.request("GET", path, "", "")
	f.check(after, 200, "")
	if after.Body.String() != before.Body.String() {
		t.Fatal("archived no-op changed representation")
	}
	for _, patch := range []string{`{"status":"ACTIVE"}`, `{"name":"Otro"}`, `{"categoryId":null}`, `{"suggestedAccountId":null}`, `{"endDate":"2026-12-31"}`, `{"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":31}}`, `{"reminderDays":2}`} {
		f.check(f.request("PATCH", path, "", patch), 409, "OBLIGATION_STATE_CONFLICT")
	}

	items := f.occurrences()
	if len(items) != 1 {
		t.Fatalf("unexpected archived projection: %+v", items)
	}
	ledger := f.ledgerSnapshot()
	paymentPath := occurrenceRoute(items[0].ID) + "/link"
	f.check(f.request("POST", paymentPath, "archived-account", fmt.Sprintf(`{"transactionId":%q}`, expense.ID)), 204, "")
	if f.ledgerSnapshot() != ledger {
		t.Fatal("linking an archived account wrote to ledger")
	}
	reversal := "/transactions/" + expense.ID + "/reversal"
	f.check(f.request("POST", reversal, "reverse-archived", ""), 400, "VALIDATION_FAILED")
	if linked := f.occurrences()[0]; linked.Status != "PAID" || linked.TransactionID == nil || *linked.TransactionID != expense.ID {
		t.Fatalf("failed reversal removed the link: %+v", linked)
	}
	f.check(f.request("POST", "/accounts/"+bank+"/reactivate", "", ""), 200, "")
	f.check(f.request("POST", reversal, "reverse-archived", ""), 201, "")
	if f.occurrences()[0].Status != "PENDING" {
		t.Fatal("reversal did not reopen the occurrence")
	}
}

func TestObligationPayCompetingWithSkipAndScheduleEdit(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	o := f.createWeekly("compete")
	items := f.occurrences()
	pay := func(item planning.Occurrence, key string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			return f.request("POST", occurrenceRoute(item.ID)+"/pay", key, fmt.Sprintf(`{"accountId":%q,"amount":"5","effectiveDate":"2026-11-30"}`, bank))
		}
	}
	before := f.ledgerSnapshot()
	race := obligationRace(pay(items[0], "pay-skip"), func() *httptest.ResponseRecorder {
		return f.request("POST", occurrenceRoute(items[0].ID)+"/skip", "", "")
	})
	checkObligationRace(t, race)
	want := "SKIPPED"
	delta := int64(0)
	if race[0].Code == 204 {
		want, delta = "PAID", 1
	}
	if f.occurrences()[0].Status != want || f.ledgerSnapshot()[0] != before[0]+delta {
		t.Fatal("pay vs skip did not produce one consistent result")
	}
	before = f.ledgerSnapshot()
	race = obligationRace(pay(items[1], "pay-edit"), func() *httptest.ResponseRecorder {
		return f.request("PATCH", "/obligations/"+o.ID, "", `{"recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":2}}`)
	})
	f.check(race[1], 204, "")
	found := slices.ContainsFunc(f.occurrences(), func(row planning.Occurrence) bool { return row.ID == items[1].ID && row.Status == "PAID" })
	if race[0].Code == 204 {
		if !found || f.ledgerSnapshot()[0] != before[0]+1 {
			t.Fatal("edit removed the paid occurrence")
		}
	} else {
		f.check(race[0], 404, "NOT_FOUND")
		if found || f.ledgerSnapshot() != before {
			t.Fatal("payment posted after the schedule removed the occurrence")
		}
	}
}

func TestOccurrenceExpenseRequiresOrdinaryObligation(t *testing.T) {
	for _, field := range []string{"cardAccountId", "loanAccountId"} {
		t.Run(field, func(t *testing.T) {
			base := newBudgetFixture(t)
			f := obligationFixture{base, base.register()}
			other := base.register()
			bank := f.account(f.user, "BANK", "200")
			var accountID string
			if field == "cardAccountId" {
				accountID = f.installmentCard(f.user, "card", "20").ID
			} else {
				accountID = f.createLoanAccount(f.user, "loan", loanAccountBody(
					"LOAN", "0", "Banco", "100.00",
					`"annualRate":"0","termMonths":6,"paymentDay":1,"startDate":"2026-12-01"`,
				)).ID
			}
			f.cardObligation(f.user, "debt", fmt.Sprintf(`{"name":"Cuota","expectedAmount":"10",%q:%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":1},"startDate":"2026-12-01","endDate":"2026-12-01"}`, field, accountID))
			item := occurrenceOnDate(t, f.occurrences(), "2026-12-01")
			path := occurrenceRoute(item.ID) + "/pay"
			before := f.ledgerSnapshot()
			for i, extra := range []string{"", `,"description":"Pago"`} {
				body := fmt.Sprintf(`{"accountId":%q,"amount":"10","effectiveDate":"2026-11-30"%s}`, bank, extra)
				key := fmt.Sprintf("expense-%d", i)
				f.check(f.send("POST", other.path()+path, other.token, key, body), 404, "NOT_FOUND")
				f.check(f.request("POST", path, key, body), 422, "OBLIGATION_PAYMENT_TYPE_MISMATCH")
			}
			if f.ledgerSnapshot() != before || occurrenceOnDate(t, f.occurrences(), item.DueDate).Status != "PENDING" {
				t.Fatal("rejected expense changed the ledger or occurrence")
			}
		})
	}
}

func TestLinkRequiresMatchingPaymentAndDestination(t *testing.T) {
	base := newBudgetFixture(t)
	f := obligationFixture{base, base.register()}
	other := f.register()
	bank := f.account(f.user, "BANK", "500")
	card := f.installmentCard(f.user, "card", "20").ID
	otherCard := f.installmentCard(f.user, "other-card", "21").ID
	loan := f.createLoanAccount(f.user, "loan", loanAccountBody("LOAN", "100", "Banco", "100", `"annualRate":"0","termMonths":6,"paymentDay":1,"startDate":"2026-11-01"`)).ID
	debt := f.createLoanAccount(f.user, "debt", loanAccountBody("INFORMAL_DEBT", "100", "Luis", "100", "")).ID
	const day = "2026-11-30"
	payLoan := func(id, key string) string {
		w := f.loanPayment(f.user, id, key, loanPaymentBody(bank, "5", "0", "0", "", day, ""))
		f.check(w, 201, "")
		return decodeBudgetFixture[transactions.Movement](t, w).ID
	}
	foreign := f.movement(other, "expense", "EXPENSE", f.account(other, "BANK", "30"), "", "", "5", day)
	movements := []struct{ name, id string }{
		{"expense", f.movement(f.user, "expense", "EXPENSE", bank, "", "", "5", day).ID},
		{"purchase", f.movement(f.user, "purchase", "EXPENSE", card, "", "", "5", day).ID},
		{"card", f.movement(f.user, "card-payment", "CARD_PAYMENT", bank, card, "", "5", day).ID},
		{"other-card", f.movement(f.user, "other-payment", "CARD_PAYMENT", bank, otherCard, "", "5", day).ID},
		{"loan", payLoan(loan, "loan-payment")},
		{"debt", payLoan(debt, "debt-payment")},
	}
	for i, tc := range []struct{ name, field, target string }{
		{"ordinary", "", ""}, {"card", "cardAccountId", card}, {"loan", "loanAccountId", loan}, {"debt", "loanAccountId", debt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := f
			f.t = t
			extra := ""
			if tc.target != "" {
				extra = fmt.Sprintf(`,%q:%q`, tc.field, tc.target)
			}
			date := fmt.Sprintf("2026-12-%02d", i+1)
			f.cardObligation(f.user, tc.name, fmt.Sprintf(`{"name":"Cuota","expectedAmount":"10"%s,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":%d},"startDate":%q,"endDate":%q}`, extra, i+1, date, date))
			item := occurrenceOnDate(t, f.occurrences(), date)
			path := occurrenceRoute(item.ID) + "/link"
			before := f.ledgerSnapshot()
			link := func(id, key string) *httptest.ResponseRecorder {
				return f.request("POST", path, key, fmt.Sprintf(`{"transactionId":%q}`, id))
			}
			f.check(link(foreign.ID, "foreign"), 404, "NOT_FOUND")
			f.check(f.send("POST", other.path()+path, other.token, "cross", fmt.Sprintf(`{"transactionId":%q}`, foreign.ID)), 404, "NOT_FOUND")
			for _, m := range movements {
				t.Run(m.name, func(t *testing.T) {
					f := f
					f.t = t
					w := link(m.id, tc.name+"-"+m.name)
					if m.name == tc.name || tc.name == "ordinary" && (m.name == "expense" || m.name == "purchase") {
						f.check(w, 204, "")
						paid := occurrenceOnDate(t, f.occurrences(), date)
						if paid.TransactionID == nil || *paid.TransactionID != m.id || paid.Status != "PAID" {
							t.Fatal("payment missing")
						}
						f.check(f.request("DELETE", path, "", ""), 204, "")
					} else {
						f.check(w, 422, "OBLIGATION_PAYMENT_TYPE_MISMATCH")
					}
					if pending := occurrenceOnDate(t, f.occurrences(), date); pending.Status != "PENDING" || pending.TransactionID != nil || f.ledgerSnapshot() != before {
						t.Fatal("unexpected ledger or occurrence changes")
					}
				})
			}
		})
	}
}

func TestOccurrenceDestinationIsolation(t *testing.T) {
	f := newBudgetFixture(t)
	owner, other := f.register(), f.register()
	card := f.installmentCard(owner, "card", "20").ID
	loan := f.createLoanAccount(owner, "debt", loanAccountBody("INFORMAL_DEBT", "100", "Luis", "100", "")).ID
	foreign := f.installmentCard(other, "foreign", "10").ID
	for i, tc := range []struct {
		user budgetUser
		link string
	}{
		{owner, fmt.Sprintf(`,"cardAccountId":%q`, card)},
		{owner, fmt.Sprintf(`,"loanAccountId":%q`, loan)},
		{owner, ""},
		{other, fmt.Sprintf(`,"cardAccountId":%q`, foreign)},
	} {
		day := i + 1
		f.cardObligation(tc.user, fmt.Sprintf("dest-%d", day), fmt.Sprintf(
			`{"name":"Cuota","expectedAmount":"10"%s,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":%d},"startDate":"2026-12-%02d","endDate":"2026-12-%02d"}`, tc.link, day, day, day))
	}
	w := f.send("GET", owner.path()+occurrenceRange, other.token, "", "")
	f.check(w, 404, "NOT_FOUND")
	w = f.send("GET", owner.path()+occurrenceRange, owner.token, "", "")
	f.check(w, 200, "")
	page := decodeBudgetFixture[struct {
		Occurrences []map[string]any `json:"occurrences"`
	}](t, w)
	if len(page.Occurrences) != 3 || strings.Contains(w.Body.String(), foreign) {
		t.Fatal("unexpected occurrence visible to owner")
	}
	for i, row := range page.Occurrences {
		gotCard, hasCard := row["cardAccountId"]
		gotLoan, hasLoan := row["loanAccountId"]
		if !hasCard || !hasLoan || gotCard != []any{card, nil, nil}[i] || gotLoan != []any{nil, loan, nil}[i] || row["expectedAmount"] != "10.00" {
			t.Fatalf("invalid destination or amount on occurrence %d", i)
		}
	}
}
