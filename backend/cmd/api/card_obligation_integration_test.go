//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func (f budgetFixture) cardObligation(user budgetUser, key, body string) planning.Obligation {
	f.t.Helper()
	w := f.send("POST", user.path()+"/obligations", user.token, key, body)
	f.check(w, 201, "")
	return decodeBudgetFixture[planning.Obligation](f.t, w)
}

func (f budgetFixture) createCardInstallment(user budgetUser, cardID, key, body string) transactions.Movement {
	f.t.Helper()
	w := f.installmentPost(user, cardID, key, body)
	f.check(w, 201, "")
	return decodeBudgetFixture[transactions.Movement](f.t, w)
}

func (f budgetFixture) listOccurrencesFor(user budgetUser, from, to string) []planning.Occurrence {
	f.t.Helper()
	w := f.send("GET", user.path()+"/obligation-occurrences?from="+from+"&to="+to, user.token, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[planning.OccurrencePage](f.t, w).Occurrences
}

func occurrenceOnDate(t *testing.T, items []planning.Occurrence, due string) planning.Occurrence {
	t.Helper()
	for _, item := range items {
		if item.DueDate == due {
			return item
		}
	}
	t.Fatalf("occurrence %s not found in %+v", due, items)
	return planning.Occurrence{}
}

func requireCardDue(t *testing.T, item planning.Occurrence, want *string) {
	t.Helper()
	if want == nil {
		if item.CardInstallmentsDue != nil {
			t.Fatalf("occurrence %s cardInstallmentsDue = %q, want null", item.DueDate, *item.CardInstallmentsDue)
		}
		return
	}
	if item.CardInstallmentsDue == nil || *item.CardInstallmentsDue != *want {
		t.Fatalf("occurrence %s cardInstallmentsDue = %v, want %q", item.DueDate, item.CardInstallmentsDue, *want)
	}
}

func cardInstallmentDue(value string) *string { return &value }

func TestCardObligationInstallmentsDueByMonthAndValidation(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	a := base.register()
	f := obligationFixture{base, a}
	other := base.register()
	card := f.installmentCard(a, "due-card", "20")
	foreignCard := f.installmentCard(other, "foreign-card", "15")
	_ = foreignCard
	cash := f.account(a, "CASH", "100")

	// Plans due around several civil months. Plan E already finished before December,
	// plan D is reversed and must be excluded.
	f.createCardInstallment(a, card.ID, "plan-a", `{"amount":"90.00","installments":3,"firstInstallmentDate":"2026-12-20"}`)
	f.createCardInstallment(a, card.ID, "plan-b", `{"amount":"50.00","installments":2,"firstInstallmentDate":"2026-12-10"}`)
	f.createCardInstallment(a, card.ID, "plan-c", `{"amount":"60.00","installments":2,"firstInstallmentDate":"2027-04-15"}`)
	reversed := f.createCardInstallment(a, card.ID, "plan-d", `{"amount":"40.00","installments":2,"firstInstallmentDate":"2026-12-05"}`)
	f.createCardInstallment(a, card.ID, "plan-e", `{"amount":"20.00","installments":2,"firstInstallmentDate":"2026-10-10"}`)
	f.createCardInstallment(a, card.ID, "plan-f", `{"amount":"12.00","installments":2,"firstInstallmentDate":"2026-11-30"}`)

	body := fmt.Sprintf(`{"name":"Tarjeta principal","expectedAmount":"100","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":5},"startDate":"2026-11-05","endDate":"2027-03-05","reminderDays":30,"reminderEnabled":true}`, card.ID)
	obligation := f.cardObligation(a, "obligation-card", body)
	if obligation.CardAccountID == nil || *obligation.CardAccountID != card.ID || obligation.LoanAccountID != nil {
		t.Fatalf("unexpected obligation card link: %+v", obligation)
	}
	detail := f.send("GET", a.path()+"/obligations/"+obligation.ID, a.token, "", "")
	f.check(detail, 200, "")
	if got := decodeBudgetFixture[planning.Obligation](t, detail); got.CardAccountID == nil || *got.CardAccountID != card.ID {
		t.Fatalf("obligation detail lost card link: %+v", got)
	}
	if got := f.cardAccount(a, card.ID).PaymentObligationID; got == nil || *got != obligation.ID {
		t.Fatalf("card paymentObligationId = %v, want %s", got, obligation.ID)
	}
	if got := f.cardAccount(a, cash).PaymentObligationID; got != nil {
		t.Fatalf("non-card account exposed paymentObligationId = %s", *got)
	}

	occurrences := f.listOccurrencesFor(a, "2026-11-01", "2027-03-31")
	if len(occurrences) != 5 {
		t.Fatalf("expected 5 occurrences, got %d: %+v", len(occurrences), occurrences)
	}
	// November includes ended plan E (10) plus last installment of plan F (6).
	requireCardDue(t, occurrenceOnDate(t, occurrences, "2026-11-05"), cardInstallmentDue("16.00"))
	// A=30 + B=25 + D=20 + F=6; finished E is excluded.
	requireCardDue(t, occurrenceOnDate(t, occurrences, "2026-12-05"), cardInstallmentDue("81.00"))
	requireCardDue(t, occurrenceOnDate(t, occurrences, "2027-01-05"), cardInstallmentDue("75.00"))
	requireCardDue(t, occurrenceOnDate(t, occurrences, "2027-02-05"), cardInstallmentDue("30.00"))
	requireCardDue(t, occurrenceOnDate(t, occurrences, "2027-03-05"), nil)

	// Reversing a purchase removes its plan from every derived month.
	f.check(f.send("POST", a.path()+"/transactions/"+reversed.ID+"/reversal", a.token, "reverse-plan-d", ""), 201, "")
	occurrences = f.listOccurrencesFor(a, "2026-12-01", "2027-01-31")
	if got := occurrenceOnDate(t, occurrences, "2026-12-05"); got.CardInstallmentsDue == nil || *got.CardInstallmentsDue != "61.00" {
		t.Fatalf("reversed plan changed December sum: %+v", got)
	}
	if got := occurrenceOnDate(t, occurrences, "2027-01-05"); got.CardInstallmentsDue == nil || *got.CardInstallmentsDue != "55.00" {
		t.Fatalf("reversed plan changed January sum: %+v", got)
	}

	// Reminders expose the same derived amount for the occurrence month.
	reminders := f.send("GET", a.path()+"/reminders", a.token, "", "")
	f.check(reminders, 200, "")
	reminderPage := decodeBudgetFixture[planning.ReminderList](t, reminders)
	var found bool
	for _, item := range reminderPage.Reminders {
		if item.OccurrenceID == occurrenceOnDate(t, occurrences, "2026-12-05").ID {
			found = true
			if item.CardInstallmentsDue == nil || *item.CardInstallmentsDue != "61.00" {
				t.Fatalf("reminder cardInstallmentsDue = %v, want 61.00", item.CardInstallmentsDue)
			}
		}
	}
	if !found {
		t.Fatalf("expected reminder for December occurrence: %+v", reminderPage.Reminders)
	}

	// Validation: non-card account, archived card, foreign card and mutual exclusion.
	invalidCard := func(key, body string, wantStatus int, code string) *httptest.ResponseRecorder {
		t.Helper()
		w := f.send("POST", a.path()+"/obligations", a.token, key, body)
		f.check(w, wantStatus, code)
		return w
	}
	baseBody := func(extra string) string {
		return fmt.Sprintf(`{"name":"Validación","expectedAmount":"10",%s"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":1},"startDate":"2026-12-01"}`, extra)
	}
	assertField := func(w *httptest.ResponseRecorder, field string) {
		t.Helper()
		if !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":[%q]`, field)) {
			t.Fatalf("expected validation field %q, got: %s", field, w.Body)
		}
	}
	assertField(invalidCard("card-bank", baseBody(fmt.Sprintf(`"cardAccountId":%q,`, cash)), 400, "VALIDATION_FAILED"), "cardAccountId")
	archivedCard := f.installmentCard(a, "archived-card", "10")
	f.check(f.send("POST", a.path()+"/accounts/"+archivedCard.ID+"/archive", a.token, "", ""), 200, "")
	assertField(invalidCard("card-archived", baseBody(fmt.Sprintf(`"cardAccountId":%q,`, archivedCard.ID)), 400, "VALIDATION_FAILED"), "cardAccountId")
	invalidCard("card-foreign", baseBody(fmt.Sprintf(`"cardAccountId":%q,`, foreignCard.ID)), 404, "NOT_FOUND")

	otherObligation := f.cardObligation(other, "other-obligation", fmt.Sprintf(`{"name":"Ajena","expectedAmount":"10","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":1},"startDate":"2026-12-01"}`, foreignCard.ID))
	if got := f.send("GET", a.path()+"/obligations/"+otherObligation.ID, a.token, "", ""); got.Code != 404 {
		t.Fatalf("cross-space obligation read = %d", got.Code)
	}

	loan := f.createLoanAccount(a, "validation-loan", loanAccountBody(
		"LOAN", "0", "Banco", "100.00",
		`"annualRate":"0","termMonths":6,"paymentDay":1,"startDate":"2026-12-01"`,
	))
	assertField(invalidCard("card-and-loan", baseBody(fmt.Sprintf(`"cardAccountId":%q,"loanAccountId":%q,`, card.ID, loan.ID)), 400, "VALIDATION_FAILED"), "cardAccountId")
	// PATCH also enforces the mutually exclusive link.
	patch := f.send("PATCH", a.path()+"/obligations/"+obligation.ID, a.token, "", fmt.Sprintf(`{"loanAccountId":%q}`, loan.ID))
	f.check(patch, 400, "VALIDATION_FAILED")
	assertField(patch, "cardAccountId")
	// A second active obligation on the same card keeps the first by internal ID.
	second := f.cardObligation(a, "obligation-card-2", fmt.Sprintf(`{"name":"Tarjeta segunda","expectedAmount":"20","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":10},"startDate":"2026-12-10"}`, card.ID))
	if got := f.cardAccount(a, card.ID).PaymentObligationID; got == nil || *got != obligation.ID {
		t.Fatalf("multiple obligations paymentObligationId = %v, want first %s", got, obligation.ID)
	}
	patch = f.send("PATCH", a.path()+"/obligations/"+obligation.ID, a.token, "", `{"cardAccountId":null}`)
	f.check(patch, 204, "")
	detail = f.send("GET", a.path()+"/obligations/"+obligation.ID, a.token, "", "")
	f.check(detail, 200, "")
	if got := decodeBudgetFixture[planning.Obligation](t, detail); got.CardAccountID != nil {
		t.Fatalf("PATCH did not clear cardAccountId: %+v", got)
	}
	if got := f.cardAccount(a, card.ID).PaymentObligationID; got == nil || *got != second.ID {
		t.Fatalf("paymentObligationId after clearing first = %v, want %s", got, second.ID)
	}
	// Only ACTIVE obligations count; pausing the last one clears the field.
	f.check(f.send("PATCH", a.path()+"/obligations/"+second.ID, a.token, "", `{"status":"PAUSED"}`), 204, "")
	if got := f.cardAccount(a, card.ID).PaymentObligationID; got != nil {
		t.Fatalf("paused obligation still exposed as paymentObligationId = %s", *got)
	}
	// After clearing the card, occurrences no longer expose installments.
	occurrences = f.listOccurrencesFor(a, "2026-12-01", "2026-12-31")
	requireCardDue(t, occurrenceOnDate(t, occurrences, "2026-12-05"), nil)
}

func TestCardObligationPaymentIdempotencyReversalAndIDOR(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	a := base.register()
	f := obligationFixture{base, a}
	b := base.register()
	card := f.installmentCard(a, "pay-card", "20")
	otherCard := f.installmentCard(a, "other-card", "10")
	bank := f.account(a, "BANK", "200")
	f.createCardInstallment(a, card.ID, "pay-plan", `{"amount":"100.00","installments":2,"firstInstallmentDate":"2026-12-20"}`)
	cash := f.account(a, "CASH", "50")
	bCard := f.installmentCard(b, "b-card", "20")
	f.cardObligation(b, "b-card-obligation", fmt.Sprintf(`{"name":"Ajena","expectedAmount":"10","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":20},"startDate":"2026-12-20","endDate":"2026-12-20"}`, bCard.ID))

	body := fmt.Sprintf(`{"name":"Pago tarjeta","expectedAmount":"50","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":20},"startDate":"2026-12-20","endDate":"2026-12-20"}`, card.ID)
	obligation := f.cardObligation(a, "pay-obligation", body)
	noCardObligation := f.cardObligation(a, "no-card-obligation", `{"name":"Sin tarjeta","expectedAmount":"10","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":21},"startDate":"2026-12-21","endDate":"2026-12-21"}`)
	occurrences := f.listOccurrencesFor(a, "2026-12-01", "2026-12-31")
	pending := occurrenceOnDate(t, occurrences, "2026-12-20")
	noCardOccurrence := occurrenceOnDate(t, occurrences, "2026-12-21")
	if pending.Status != "PENDING" || noCardOccurrence.ObligationID != noCardObligation.ID {
		t.Fatalf("unexpected occurrences: %+v / %+v", pending, noCardOccurrence)
	}

	payBody := func(account, amount, date, description string) string {
		body := fmt.Sprintf(`{"accountId":%q,"amount":%q`, account, amount)
		if date != "" {
			body += fmt.Sprintf(`,"effectiveDate":%q`, date)
		}
		if description != "" {
			body += fmt.Sprintf(`,"description":%q`, description)
		}
		return body + "}"
	}
	endpoint := a.path() + "/obligation-occurrences/" + pending.ID + "/card-payment"
	paymentBody := payBody(bank, "50.00", "2026-12-17", `  Pago tarjeta  `)

	// Validation failures do not consume state or write ledger.
	before := f.ledgerSnapshot()
	for _, tc := range []struct {
		key, body string
		status    int
		code      string
		field     string
	}{
		{"bad-amount", payBody(bank, "0", "2026-12-17", ""), 400, "VALIDATION_FAILED", "amount"},
		{"bad-date", payBody(bank, "50", "2026-12-18", ""), 400, "VALIDATION_FAILED", "effectiveDate"},
		{"bad-desc", payBody(bank, "50", "2026-12-17", "line\nbreak"), 400, "VALIDATION_FAILED", "description"},
		{"bad-account", payBody(otherCard.ID, "50", "2026-12-17", ""), 400, "VALIDATION_FAILED", "accountId"},
	} {
		w := f.send("POST", endpoint, a.token, tc.key, tc.body)
		f.check(w, tc.status, tc.code)
		if tc.field != "" && !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":[%q]`, tc.field)) {
			t.Fatalf("%s did not report %s: %s", tc.key, tc.field, w.Body)
		}
	}
	if after := f.ledgerSnapshot(); after != before {
		t.Fatalf("validation changed ledger: %v -> %v", before, after)
	}

	first := f.send("POST", endpoint, a.token, "pay-card-1", paymentBody)
	f.check(first, 204, "")
	replay := f.send("POST", endpoint, a.token, "pay-card-1", payBody(bank, "50", "2026-12-17", "Pago tarjeta"))
	f.check(replay, 204, "")
	f.check(f.send("POST", endpoint, a.token, "pay-card-1", payBody(bank, "51", "2026-12-17", "Pago tarjeta")), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("POST", endpoint, a.token, "pay-card-2", paymentBody), 409, "OBLIGATION_STATE_CONFLICT")

	var paymentCount int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.financial_transactions
		WHERE space_id = $1 AND kind = 'CARD_PAYMENT' AND primary_account_id = $2`, a.space, bank).Scan(&paymentCount); err != nil || paymentCount != 1 {
		t.Fatalf("card payment count = %d, %v", paymentCount, err)
	}
	paid := occurrenceOnDate(t, f.listOccurrencesFor(a, "2026-12-01", "2026-12-31"), "2026-12-20")
	if paid.Status != "PAID" || paid.TransactionID == nil || paid.PaidAmount == nil || *paid.PaidAmount != "50.00" {
		t.Fatalf("occurrence not marked paid: %+v", paid)
	}
	movementResponse := f.send("GET", a.path()+"/transactions/"+*paid.TransactionID, a.token, "", "")
	f.check(movementResponse, 200, "")
	movement := decodeBudgetFixture[transactions.Movement](t, movementResponse)
	if movement.Type != "CARD_PAYMENT" || movement.AccountID != bank || movement.CounterAccountID == nil ||
		*movement.CounterAccountID != card.ID || movement.Amount != "50.00" || movement.CategoryID != nil ||
		movement.Description == nil || *movement.Description != "Pago tarjeta" || movement.ObligationPayment == nil ||
		movement.ObligationPayment.OccurrenceID != pending.ID || movement.ObligationPayment.ObligationID != obligation.ID {
		t.Fatalf("unexpected card payment movement: %+v", movement)
	}
	if got := f.cardAccount(a, card.ID).Balance; got != "50.00" {
		t.Fatalf("card balance after payment = %s, want 50.00", got)
	}
	if got := f.cardAccount(a, bank).Balance; got != "150.00" {
		t.Fatalf("bank balance after payment = %s, want 150.00", got)
	}
	var paidAudits, recordedAudits int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1 AND action = 'OCCURRENCE_PAID' AND resource_id = $2),
		       (SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1 AND action = 'FINANCIAL_TRANSACTION_RECORDED' AND resource_id = $3)`,
		a.space, pending.ID, movement.ID).Scan(&paidAudits, &recordedAudits); err != nil {
		t.Fatal(err)
	}
	if paidAudits != 1 || recordedAudits != 1 {
		t.Fatalf("unexpected audits: paid=%d recorded=%d", paidAudits, recordedAudits)
	}

	// Reversal reopens the occurrence and restores both account balances.
	reversal := f.send("POST", a.path()+"/transactions/"+movement.ID+"/reversal", a.token, "reverse-card-payment", "")
	f.check(reversal, 201, "")
	reopened := occurrenceOnDate(t, f.listOccurrencesFor(a, "2026-12-01", "2026-12-31"), "2026-12-20")
	if reopened.Status != "PENDING" || reopened.TransactionID != nil || reopened.PaidAmount != nil {
		t.Fatalf("reversal did not reopen occurrence: %+v", reopened)
	}
	if got := f.cardAccount(a, card.ID).Balance; got != "100.00" {
		t.Fatalf("card balance after reversal = %s, want 100.00", got)
	}
	if got := f.cardAccount(a, bank).Balance; got != "200.00" {
		t.Fatalf("bank balance after reversal = %s, want 200.00", got)
	}

	// Existing CARD_PAYMENT can still be linked and reversed.
	standalone := f.movement(a, "standalone-card-payment", "CARD_PAYMENT", bank, card.ID, "", "30", "2026-12-17")
	linkPath := a.path() + "/obligation-occurrences/" + pending.ID + "/link"
	f.check(f.send("POST", linkPath, a.token, "link-card-payment", fmt.Sprintf(`{"transactionId":%q}`, standalone.ID)), 204, "")
	linked := occurrenceOnDate(t, f.listOccurrencesFor(a, "2026-12-01", "2026-12-31"), "2026-12-20")
	if linked.Status != "PAID" || linked.TransactionID == nil || *linked.TransactionID != standalone.ID {
		t.Fatalf("existing card payment was not linked: %+v", linked)
	}
	f.check(f.send("DELETE", linkPath, a.token, "", ""), 204, "")
	unlinked := occurrenceOnDate(t, f.listOccurrencesFor(a, "2026-12-01", "2026-12-31"), "2026-12-20")
	if unlinked.Status != "PENDING" || unlinked.TransactionID != nil {
		t.Fatalf("card payment was not unlinked: %+v", unlinked)
	}
	f.check(f.send("POST", linkPath, a.token, "link-card-payment-2", fmt.Sprintf(`{"transactionId":%q}`, standalone.ID)), 204, "")
	f.check(f.send("POST", a.path()+"/transactions/"+standalone.ID+"/reversal", a.token, "reverse-linked-card", ""), 201, "")
	reopened = occurrenceOnDate(t, f.listOccurrencesFor(a, "2026-12-01", "2026-12-31"), "2026-12-20")
	if reopened.Status != "PENDING" || reopened.TransactionID != nil {
		t.Fatalf("reversal did not reopen linked card occurrence: %+v", reopened)
	}

	// IDOR and obligation without a card link.
	foreign := f.send("POST", b.path()+"/obligation-occurrences/"+pending.ID+"/card-payment", b.token, "foreign-pay", paymentBody)
	f.check(foreign, 404, "NOT_FOUND")
	bOccurrence := f.listOccurrencesFor(b, "2026-12-01", "2026-12-31")[0]
	cross := f.send("POST", a.path()+"/obligation-occurrences/"+bOccurrence.ID+"/card-payment", a.token, "cross-pay", paymentBody)
	f.check(cross, 404, "NOT_FOUND")
	noCard := f.send("POST", a.path()+"/obligation-occurrences/"+noCardOccurrence.ID+"/card-payment", a.token, "no-card-pay", payBody(cash, "10", "2026-12-17", ""))
	f.check(noCard, 400, "VALIDATION_FAILED")
	if !strings.Contains(noCard.Body.String(), `"fields":["cardAccountId"]`) {
		t.Fatalf("missing cardAccountId validation: %s", noCard.Body)
	}
	// Foreign source account does not leak existence.
	foreignBank := f.account(b, "BANK", "100")
	crossAccount := f.send("POST", endpoint, a.token, "cross-account-pay", payBody(foreignBank, "10", "2026-12-17", ""))
	f.check(crossAccount, 404, "NOT_FOUND")
	// Archived card configured on the obligation rejects payment.
	f.check(f.send("POST", a.path()+"/accounts/"+card.ID+"/archive", a.token, "", ""), 200, "")
	archivedPay := f.send("POST", endpoint, a.token, "archived-card-pay", payBody(bank, "10", "2026-12-17", ""))
	f.check(archivedPay, 400, "VALIDATION_FAILED")
}

func TestCardObligationConcurrentPaymentAndReversal(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	user := f.register()
	card := f.installmentCard(user, "race-card", "20")
	bank := f.account(user, "BANK", "500")
	f.createCardInstallment(user, card.ID, "race-plan", `{"amount":"100.00","installments":2,"firstInstallmentDate":"2026-12-20"}`)

	checkRace := func(w *httptest.ResponseRecorder, success int) {
		t.Helper()
		if w.Code == success {
			return
		}
		if w.Code == 503 && strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`) && w.Header().Get("Retry-After") == "1" {
			return
		}
		t.Fatalf("unexpected race response %d: %s", w.Code, w.Body)
	}

	// Two concurrent payments on the same occurrence: one succeeds and one conflicts.
	body := fmt.Sprintf(`{"name":"Carrera","expectedAmount":"50","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":17},"startDate":"2026-12-17","endDate":"2026-12-17"}`, card.ID)
	obligation := f.cardObligation(user, "race-obligation", body)
	occurrence := f.listOccurrencesFor(user, "2026-12-01", "2026-12-31")[0]
	if occurrence.ObligationID != obligation.ID {
		t.Fatalf("unexpected race occurrence: %+v", occurrence)
	}
	payEndpoint := user.path() + "/obligation-occurrences/" + occurrence.ID + "/card-payment"
	payBody := fmt.Sprintf(`{"accountId":%q,"amount":"50","effectiveDate":"2026-12-17"}`, bank)
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for i := range 2 {
		go func(i int) {
			<-start
			results <- f.send("POST", payEndpoint, user.token, fmt.Sprintf("race-same-pay-%d", i), payBody)
		}(i)
	}
	close(start)
	first, second := <-results, <-results
	codes := []int{first.Code, second.Code}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{204, 409}) {
		t.Fatalf("expected 204/409 for concurrent occurrence payments, got %d %s / %d %s", first.Code, first.Body, second.Code, second.Body)
	}

	for i := range 10 {
		body := fmt.Sprintf(`{"name":"Carrera %d","expectedAmount":"2","cardAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":17},"startDate":"2026-12-17","endDate":"2026-12-17"}`, i, card.ID)
		created := f.cardObligation(user, fmt.Sprintf("race-obligation-%d", i), body)
		items := f.listOccurrencesFor(user, "2026-12-01", "2026-12-31")
		var target *planning.Occurrence
		for j := range items {
			if items[j].ObligationID == created.ID {
				target = &items[j]
				break
			}
		}
		if target == nil {
			t.Fatalf("iteration %d: no occurrence found: %+v", i, items)
		}
		prior := f.movement(user, fmt.Sprintf("race-prior-%d", i), "CARD_PAYMENT", bank, card.ID, "", "1", "2026-12-17")
		start := make(chan struct{})
		payResults := make(chan *httptest.ResponseRecorder, 1)
		revResults := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			<-start
			payResults <- f.send("POST", user.path()+"/obligation-occurrences/"+target.ID+"/card-payment", user.token,
				fmt.Sprintf("race-pay-%d", i), fmt.Sprintf(`{"accountId":%q,"amount":"2","effectiveDate":"2026-12-17"}`, bank))
		}()
		go func() {
			<-start
			revResults <- f.send("POST", user.path()+"/transactions/"+prior.ID+"/reversal", user.token,
				fmt.Sprintf("race-rev-%d", i), "")
		}()
		close(start)
		payResult, revResult := <-payResults, <-revResults
		checkRace(payResult, 204)
		checkRace(revResult, 201)
	}
}
