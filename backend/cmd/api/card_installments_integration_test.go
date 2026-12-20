//go:build integration

package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/loan"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func (f budgetFixture) installmentCard(user budgetUser, key, dueDay string) ledger.Account {
	f.t.Helper()
	body := `{"type":"CREDIT_CARD","name":"Tarjeta","openingBalance":"0"`
	if dueDay != "" {
		body += fmt.Sprintf(`,"creditCard":{"paymentDueDay":%s}`, dueDay)
	}
	body += "}"
	w := f.send("POST", user.path()+"/accounts", user.token, key, body)
	f.check(w, 201, "")
	return decodeBudgetFixture[ledger.Account](f.t, w)
}

func (f budgetFixture) installmentPost(user budgetUser, cardID, key, body string) *httptest.ResponseRecorder {
	return f.send("POST", user.path()+"/accounts/"+cardID+"/installment-purchases", user.token, key, body)
}

func (f budgetFixture) installmentList(user budgetUser, cardID, query string) *httptest.ResponseRecorder {
	path := user.path() + "/accounts/" + cardID + "/installment-purchases"
	if query != "" {
		if !strings.HasPrefix(query, "?") {
			path += "?"
		}
		path += query
	}
	return f.send("GET", path, user.token, "", "")
}

func (f budgetFixture) installmentListPage(user budgetUser, cardID, query string) transactions.InstallmentPurchaseList {
	f.t.Helper()
	w := f.installmentList(user, cardID, query)
	f.check(w, 200, "")
	return decodeBudgetFixture[transactions.InstallmentPurchaseList](f.t, w)
}

func (f budgetFixture) cardAccount(user budgetUser, cardID string) ledger.Account {
	f.t.Helper()
	w := f.send("GET", user.path()+"/accounts/"+cardID, user.token, "", "")
	if w.Code != 200 {
		f.t.Fatalf("GET card account returned %d: %s", w.Code, w.Body)
	}
	f.check(w, 200, "")
	return decodeBudgetFixture[ledger.Account](f.t, w)
}

func (f budgetFixture) cardSummary(user budgetUser, cardID string) ledger.InstallmentSummary {
	f.t.Helper()
	account := f.cardAccount(user, cardID)
	if account.Installments == nil {
		f.t.Fatalf("card %s has no installment summary", cardID)
	}
	return *account.Installments
}

func requireValidationField(t *testing.T, w *httptest.ResponseRecorder, field string) {
	t.Helper()
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"VALIDATION_FAILED"`) ||
		!strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":["%s"]`, field)) {
		t.Fatalf("expected 400 validation of %s, got %d: %s", field, w.Code, w.Body)
	}
}

func requirePgError(t *testing.T, err error, codes ...string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("expected PostgreSQL error %v, got %v", codes, err)
	}
	for _, code := range codes {
		if pgErr.Code == code {
			return
		}
	}
	t.Fatalf("expected PostgreSQL error %v, got %s (%s: %s)", codes, pgErr.Code, pgErr.ConstraintName, pgErr.Message)
}

func TestCardInstallmentPurchaseLifecycleBudgetsAndDerived(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newInstallmentDiagnosticFixture(t, func() time.Time { return clock })
	a := f.register()
	card := f.installmentCard(a, "card-due-20", "20")
	food := f.category(a, "EXPENSE", 0)
	budget := f.create(a, "dec-installment-budget", `{"period":"2026-12","totalLimit":"200"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+food, a.token, "", `{"amount":"150"}`), 204, "")

	w := f.installmentPost(a, card.ID, "buy-laptop",
		fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q,"description":"  Laptop  ","effectiveDate":"2026-12-17"}`, food))
	f.check(w, 201, "")
	movement := decodeBudgetFixture[transactions.Movement](t, w)
	if w.Header().Get("Location") != a.path()+"/transactions/"+movement.ID {
		t.Fatalf("unexpected Location: %s", w.Header().Get("Location"))
	}
	if movement.Type != "EXPENSE" || movement.AccountID != card.ID || movement.Amount != "100.00" ||
		movement.Currency != "USD" || movement.EffectiveDate != "2026-12-17" ||
		movement.CategoryID == nil || *movement.CategoryID != food || movement.Description == nil ||
		*movement.Description != "Laptop" || movement.ReversalOf != nil || movement.ReversedBy != nil {
		t.Fatalf("unexpected movement: %+v", movement)
	}
	plan := movement.InstallmentPlan
	if plan == nil || plan.Installments != 3 || plan.Installment != "33.33" ||
		plan.FirstInstallmentDate != "2026-12-20" || plan.PaidInstallments != 0 || plan.AnnualRate != nil {
		t.Fatalf("unexpected installment plan: %+v", plan)
	}

	var storedCount int16
	var storedInstallment, storedAmount int64
	var storedDate time.Time
	var storedRate *int32
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT p.installment_count, p.installment_minor, p.first_installment_date, p.annual_rate_e4, t.amount_minor
		FROM amuniva.card_installment_plans AS p
		JOIN amuniva.financial_transactions AS t ON t.id = p.transaction_id AND t.space_id = p.space_id
		WHERE t.public_id = $1 AND p.space_id = $2`, movement.ID, a.space).
		Scan(&storedCount, &storedInstallment, &storedDate, &storedRate, &storedAmount); err != nil {
		t.Fatal(err)
	}
	if storedCount != 3 || storedInstallment != 3333 || storedDate.Format(time.DateOnly) != "2026-12-20" ||
		storedRate != nil || storedAmount != 10000 {
		t.Fatalf("unexpected stored plan: count=%d installment=%d date=%v rate=%v amount=%d",
			storedCount, storedInstallment, storedDate, storedRate, storedAmount)
	}

	var debit, credit, expenseDebit int64
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT coalesce(sum(p.debit_minor),0)::bigint, coalesce(sum(p.credit_minor),0)::bigint,
		       coalesce(sum(p.debit_minor) FILTER (WHERE la.system_key = 'EXPENSE'),0)::bigint
		FROM amuniva.financial_transactions AS t
		JOIN amuniva.journal_postings AS p ON p.journal_entry_id = t.journal_entry_id
		JOIN amuniva.ledger_accounts AS la ON la.id = p.ledger_account_id AND la.space_id = t.space_id
		WHERE t.public_id = $1`, movement.ID).Scan(&debit, &credit, &expenseDebit); err != nil {
		t.Fatal(err)
	}
	if debit != 10000 || credit != 10000 || expenseDebit != 10000 {
		t.Fatalf("unexpected postings: debit=%d credit=%d expense=%d", debit, credit, expenseDebit)
	}
	if account := f.cardAccount(a, card.ID); account.Balance != "100.00" {
		t.Fatalf("card balance after purchase = %s", account.Balance)
	}
	summary := f.cardSummary(a, card.ID)
	if summary.MonthlyDue != "33.33" || summary.ActivePlans != 1 || summary.PendingAmount != "100.00" ||
		summary.PendingInstallments != 3 {
		t.Fatalf("unexpected initial summary: %+v", summary)
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "100.00" || detail.Allocations[0].Spent != "100.00" {
		t.Fatalf("purchase not counted in budget: %+v", detail)
	}

	list := f.installmentListPage(a, card.ID, "")
	if len(list.InstallmentPurchases) != 1 || list.NextCursor != nil {
		t.Fatalf("unexpected initial list: %+v", list)
	}
	item := list.InstallmentPurchases[0]
	if item.TransactionID != movement.ID || item.AccountID != card.ID || item.Amount != "100.00" ||
		item.Currency != "USD" || item.EffectiveDate != "2026-12-17" || item.CategoryID == nil ||
		*item.CategoryID != food || item.Description == nil || *item.Description != "Laptop" ||
		item.Installments != 3 || item.Installment != "33.33" || item.FirstInstallmentDate != "2026-12-20" ||
		item.AnnualRate != nil || item.PaidInstallments != 0 || item.PendingInstallments != 3 ||
		item.PendingAmount != "100.00" || item.NextInstallmentDate == nil || *item.NextInstallmentDate != "2026-12-20" ||
		item.NextInstallmentAmount == nil || *item.NextInstallmentAmount != "33.33" || item.CreatedAt.IsZero() {
		t.Fatalf("unexpected purchase item: %+v", item)
	}

	// The profile civil day drives paid installments, pending amount and monthly due.
	clock = time.Date(2027, 1, 19, 12, 0, 0, 0, time.UTC)
	list = f.installmentListPage(a, card.ID, "")
	item = list.InstallmentPurchases[0]
	if item.PaidInstallments != 1 || item.PendingInstallments != 2 || item.PendingAmount != "66.67" ||
		item.NextInstallmentDate == nil || *item.NextInstallmentDate != "2027-01-20" ||
		item.NextInstallmentAmount == nil || *item.NextInstallmentAmount != "33.33" {
		t.Fatalf("unexpected January progress: %+v", item)
	}
	summary = f.cardSummary(a, card.ID)
	if summary.MonthlyDue != "33.33" || summary.ActivePlans != 1 || summary.PendingAmount != "66.67" ||
		summary.PendingInstallments != 2 {
		t.Fatalf("unexpected January summary: %+v", summary)
	}
	single := f.send("GET", a.path()+"/transactions/"+movement.ID, a.token, "", "")
	f.check(single, 200, "")
	projected := decodeBudgetFixture[transactions.Movement](t, single)
	if projected.InstallmentPlan == nil || projected.InstallmentPlan.PaidInstallments != 1 {
		t.Fatalf("movement plan did not follow profile day: %+v", projected.InstallmentPlan)
	}

	clock = time.Date(2027, 2, 20, 12, 0, 0, 0, time.UTC)
	list = f.installmentListPage(a, card.ID, "")
	item = list.InstallmentPurchases[0]
	if item.PaidInstallments != 3 || item.PendingInstallments != 0 || item.PendingAmount != "0.00" ||
		item.NextInstallmentDate != nil || item.NextInstallmentAmount != nil {
		t.Fatalf("unexpected completed progress: %+v", item)
	}
	summary = f.cardSummary(a, card.ID)
	if summary.MonthlyDue != "33.34" || summary.ActivePlans != 0 || summary.PendingAmount != "0.00" ||
		summary.PendingInstallments != 0 {
		t.Fatalf("unexpected completed summary: %+v", summary)
	}

	reverse := f.send("POST", a.path()+"/transactions/"+movement.ID+"/reversal", a.token, "reverse-laptop", "")
	f.check(reverse, 201, "")
	reversal := decodeBudgetFixture[transactions.Movement](t, reverse)
	if reversal.Type != "REVERSAL" || reversal.AccountID != card.ID || reversal.Amount != "100.00" ||
		reversal.ReversalOf == nil || *reversal.ReversalOf != movement.ID || reversal.InstallmentPlan != nil {
		t.Fatalf("unexpected reversal: %+v", reversal)
	}
	if account := f.cardAccount(a, card.ID); account.Balance != "0.00" {
		t.Fatalf("card balance after reversal = %s", account.Balance)
	}
	summary = f.cardSummary(a, card.ID)
	if summary.MonthlyDue != "0.00" || summary.ActivePlans != 0 || summary.PendingAmount != "0.00" ||
		summary.PendingInstallments != 0 {
		t.Fatalf("reversed plan still in summary: %+v", summary)
	}
	list = f.installmentListPage(a, card.ID, "")
	if len(list.InstallmentPurchases) != 0 || list.NextCursor != nil {
		t.Fatalf("reversed plan remained in list: %+v", list)
	}
	detail := f.detail(a, budget.ID)
	if detail.Totals.Spent != "0.00" || detail.Allocations[0].Spent != "0.00" {
		t.Fatalf("reversal did not restore budget: %+v", detail)
	}
	single = f.send("GET", a.path()+"/transactions/"+movement.ID, a.token, "", "")
	f.check(single, 200, "")
	original := decodeBudgetFixture[transactions.Movement](t, single)
	if original.ReversedBy == nil || *original.ReversedBy != reversal.ID || original.InstallmentPlan == nil {
		t.Fatalf("original lost reversal link or plan: %+v", original)
	}
	var plans int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.card_installment_plans WHERE space_id = $1`, a.space).Scan(&plans); err != nil || plans != 1 {
		t.Fatalf("plan rows after reversal = %d, %v", plans, err)
	}
}

func TestInstallmentDefaultsRatesValidationAndIsolation(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	a, b := f.register(), f.register()
	cardNoDue := f.installmentCard(a, "card-no-due", "")
	cardDue := f.installmentCard(a, "card-due-20", "20")
	foreignCard := f.installmentCard(b, "foreign-card", "20")
	bank := f.account(a, "BANK", "100")
	food := f.category(a, "EXPENSE", 0)
	archivedCategory := f.category(a, "EXPENSE", 1)
	incomeCategory := f.category(a, "INCOME", 0)
	foreignCategory := f.category(b, "EXPENSE", 0)
	f.exec("UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1", archivedCategory)

	// Default first date without a card due day is the same day next month.
	w := f.installmentPost(a, cardNoDue.ID, "no-due-default",
		fmt.Sprintf(`{"amount":"99.99","installments":7,"categoryId":%q}`, food))
	f.check(w, 201, "")
	noDue := decodeBudgetFixture[transactions.Movement](t, w)
	if noDue.EffectiveDate != "2026-12-17" || noDue.InstallmentPlan == nil ||
		noDue.InstallmentPlan.FirstInstallmentDate != "2027-01-17" ||
		noDue.InstallmentPlan.Installment != "14.28" || noDue.InstallmentPlan.AnnualRate != nil {
		t.Fatalf("unexpected no-due defaults: %+v %+v", noDue, noDue.InstallmentPlan)
	}
	item := f.installmentListPage(a, cardNoDue.ID, "").InstallmentPurchases[0]
	if item.FirstInstallmentDate != "2027-01-17" || item.Installment != "14.28" || item.PendingAmount != "99.99" ||
		item.NextInstallmentDate == nil || *item.NextInstallmentDate != "2027-01-17" ||
		item.NextInstallmentAmount == nil || *item.NextInstallmentAmount != "14.28" {
		t.Fatalf("unexpected no-due item: %+v", item)
	}

	// Due day defaults to the next monthly due date on or after the profile day.
	w = f.installmentPost(a, cardDue.ID, "due-current-month",
		fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q}`, food))
	f.check(w, 201, "")
	if got := decodeBudgetFixture[transactions.Movement](t, w).InstallmentPlan.FirstInstallmentDate; got != "2026-12-20" {
		t.Fatalf("due day current month = %s", got)
	}
	clock = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	w = f.installmentPost(a, cardDue.ID, "due-next-month",
		fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q}`, food))
	f.check(w, 201, "")
	if got := decodeBudgetFixture[transactions.Movement](t, w).InstallmentPlan.FirstInstallmentDate; got != "2027-01-20" {
		t.Fatalf("due day next month = %s", got)
	}
	clock = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// Positive rate uses the informational French installment and keeps the rate.
	rate := int32(120000)
	expected := money.Format(loan.FrenchInstallment(120000, &rate, 12), 2)
	w = f.installmentPost(a, cardNoDue.ID, "rate-default",
		fmt.Sprintf(`{"amount":"1200.00","installments":12,"annualRate":"12.00","categoryId":%q}`, food))
	f.check(w, 201, "")
	rated := decodeBudgetFixture[transactions.Movement](t, w)
	if rated.InstallmentPlan == nil || rated.InstallmentPlan.Installment != expected ||
		rated.InstallmentPlan.AnnualRate == nil || *rated.InstallmentPlan.AnnualRate != "12" {
		t.Fatalf("unexpected rated plan: %+v expected %s", rated.InstallmentPlan, expected)
	}
	// The user can override the installment.
	w = f.installmentPost(a, cardNoDue.ID, "rate-override",
		`{"amount":"1200.00","installments":12,"annualRate":"12","installment":"110.00"}`)
	f.check(w, 201, "")
	if got := decodeBudgetFixture[transactions.Movement](t, w).InstallmentPlan; got.Installment != "110.00" {
		t.Fatalf("override installment = %+v", got)
	}
	w = f.installmentPost(a, cardNoDue.ID, "zero-override",
		`{"amount":"100.00","installments":3,"installment":"30.00"}`)
	f.check(w, 201, "")
	zeroOverride := f.installmentListPage(a, cardNoDue.ID, "?pageSize=100")
	var zeroItem *transactions.InstallmentPurchase
	for i := range zeroOverride.InstallmentPurchases {
		if zeroOverride.InstallmentPurchases[i].Installment == "30.00" {
			zeroItem = &zeroOverride.InstallmentPurchases[i]
		}
	}
	if zeroItem == nil || zeroItem.NextInstallmentAmount == nil || *zeroItem.NextInstallmentAmount != "30.00" {
		t.Fatalf("zero override item not found: %+v", zeroOverride)
	}
	if zeroItem.PaidInstallments != 0 || zeroItem.PendingInstallments != 3 || zeroItem.PendingAmount != "100.00" {
		t.Fatalf("unexpected zero override progress: %+v", zeroItem)
	}

	// Native timezone: at 00:30 UTC in El Salvador the profile day is still Dec 16.
	clock = time.Date(2026, 12, 17, 0, 30, 0, 0, time.UTC)
	cardDue16 := f.installmentCard(a, "card-due-16", "16")
	w = f.installmentPost(a, cardDue16.ID, "profile-day",
		`{"amount":"60.00","installments":3}`)
	f.check(w, 201, "")
	profileDay := decodeBudgetFixture[transactions.Movement](t, w)
	if profileDay.EffectiveDate != "2026-12-16" || profileDay.InstallmentPlan == nil ||
		profileDay.InstallmentPlan.FirstInstallmentDate != "2026-12-16" ||
		profileDay.InstallmentPlan.PaidInstallments != 1 {
		t.Fatalf("profile day not used: %+v %+v", profileDay, profileDay.InstallmentPlan)
	}
	summary := f.cardSummary(a, cardDue16.ID)
	if summary.MonthlyDue != "20.00" || summary.ActivePlans != 1 || summary.PendingAmount != "40.00" ||
		summary.PendingInstallments != 2 {
		t.Fatalf("unexpected profile-day summary: %+v", summary)
	}
	clock = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// Validation of every input field.
	base := func(extra string) string {
		return fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q%s}`, food, extra)
	}
	for _, tc := range []struct{ body, field string }{
		{`{"installments":3}`, "amount"},
		{`{"amount":"0","installments":3}`, "amount"},
		{`{"amount":"-1","installments":3}`, "amount"},
		{`{"amount":"100.001","installments":3}`, "amount"},
		{`{"amount":"100.00"}`, "installments"},
		{`{"amount":"100.00","installments":1}`, "installments"},
		{`{"amount":"100.00","installments":61}`, "installments"},
	} {
		requireValidationField(t, f.installmentPost(a, cardDue.ID, "bad-"+tc.field, tc.body), tc.field)
	}
	for _, tc := range []struct{ extra, field string }{
		{`,"firstInstallmentDate":"2026-1-1"`, "firstInstallmentDate"},
		{`,"firstInstallmentDate":"1899-12-31"`, "firstInstallmentDate"},
		{`,"firstInstallmentDate":"2026-02-29"`, "firstInstallmentDate"},
		{`,"effectiveDate":"2026-12-18"`, "effectiveDate"},
		{`,"effectiveDate":"1969-12-31"`, "effectiveDate"},
		{`,"effectiveDate":"2026-2-1"`, "effectiveDate"},
		{`,"annualRate":"-1"`, "annualRate"},
		{`,"annualRate":"1.00001"`, "annualRate"},
		{`,"annualRate":"1000"`, "annualRate"},
		{`,"installment":"0"`, "installment"},
		{`,"installment":"-1"`, "installment"},
		{`,"installment":"1.001"`, "installment"},
		{`,"description":"   "`, "description"},
		{`,"description":"a\nb"`, "description"},
		{`,"description":"` + strings.Repeat("x", 501) + `"`, "description"},
	} {
		requireValidationField(t, f.installmentPost(a, cardDue.ID, "bad-"+tc.field, base(tc.extra)), tc.field)
	}
	requireValidationField(t, f.installmentPost(a, cardDue.ID, "bad-installment",
		`{"amount":"100.00","installments":3,"installment":"50.00"}`), "installment")
	for _, tc := range []struct{ body, field string }{
		{`{"amount":"100.00","installments":3,"categoryId":"not-a-uuid"}`, "categoryId"},
		{fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q}`, incomeCategory), "categoryId"},
		{fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q}`, archivedCategory), "categoryId"},
		{fmt.Sprintf(`{"amount":"100.00","installments":3,"categoryId":%q}`, foreignCategory), "categoryId"},
	} {
		requireValidationField(t, f.installmentPost(a, cardDue.ID, "bad-"+tc.field, tc.body), tc.field)
	}
	for _, tc := range []struct{ body, field string }{
		{`{"amount":"100.00","installments":3,"extra":1}`, "body"},
		{`{"amount":"100.00","amount":"100.00","installments":3}`, "body"},
		{`{"amount":"100.00","installments":3,"description":null}`, "body"},
		{`[]`, "body"},
	} {
		requireValidationField(t, f.installmentPost(a, cardDue.ID, "bad-"+tc.field, tc.body), tc.field)
	}

	// Missing, foreign and non-card accounts are indistinguishable 404s and write nothing.
	var beforeMovements int64
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1`, a.space).Scan(&beforeMovements); err != nil {
		t.Fatal(err)
	}
	missing := f.installmentPost(a, "00000000-0000-0000-0000-000000000000", "missing-card", base(""))
	f.check(missing, 404, "NOT_FOUND")
	for _, id := range []string{foreignCard.ID, bank} {
		w := f.installmentPost(a, id, "bad-card-"+id, base(""))
		f.check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatalf("card denial differs from missing: %s vs %s", w.Body, missing.Body)
		}
	}
	for _, method := range []string{"POST", "GET"} {
		var w *httptest.ResponseRecorder
		if method == "POST" {
			w = f.installmentPost(b, cardDue.ID, "foreign-card-post", base(""))
		} else {
			w = f.installmentList(b, cardDue.ID, "")
		}
		f.check(w, 404, "NOT_FOUND")
	}
	for _, id := range []string{foreignCard.ID, "00000000-0000-0000-0000-000000000000"} {
		w := f.send("GET", a.path()+"/accounts/"+id+"/installment-purchases", a.token, "", "")
		f.check(w, 404, "NOT_FOUND")
	}
	var afterMovements int64
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1`, a.space).Scan(&afterMovements); err != nil {
		t.Fatal(err)
	}
	if afterMovements != beforeMovements {
		t.Fatalf("invalid purchases wrote movements: %d -> %d", beforeMovements, afterMovements)
	}

	// Archived cards reject new purchases but keep their history readable.
	archivedCard := f.installmentCard(a, "card-archive", "20")
	w = f.installmentPost(a, archivedCard.ID, "archive-buy", base(""))
	f.check(w, 201, "")
	f.check(f.send("POST", a.path()+"/accounts/"+archivedCard.ID+"/archive", a.token, "", "{}"), 200, "")
	requireValidationField(t, f.installmentPost(a, archivedCard.ID, "archive-fail", base("")), "accountId")
	if list := f.installmentListPage(a, archivedCard.ID, ""); len(list.InstallmentPurchases) != 1 {
		t.Fatalf("archived card history disappeared: %+v", list)
	}
}

func TestInstallmentIdempotencyConcurrencyAndReversal(t *testing.T) {
	f := newBudgetFixtureWithClock(t, func() time.Time {
		return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	})
	a := f.register()
	card := f.installmentCard(a, "card-concurrent", "20")
	food := f.category(a, "EXPENSE", 0)
	budget := f.create(a, "dec-budget", `{"period":"2026-12","totalLimit":"200"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+food, a.token, "", `{"amount":"150"}`), 204, "")
	payload := fmt.Sprintf(`{"amount":"120.00","installments":3,"annualRate":"12","categoryId":%q,"effectiveDate":"2026-12-17","description":"TV"}`, food)

	first := f.installmentPost(a, card.ID, "installment-replay", payload)
	f.check(first, 201, "")
	replayed := f.installmentPost(a, card.ID, "installment-replay",
		strings.Replace(payload, `"120.00"`, `"0120.0"`, 1))
	f.check(replayed, 201, "")
	if replayed.Body.String() != first.Body.String() {
		t.Fatalf("idempotent replay differs:\n%s\n%s", first.Body, replayed.Body)
	}
	conflict := f.installmentPost(a, card.ID, "installment-replay",
		strings.Replace(payload, `"120.00"`, `"120.01"`, 1))
	f.check(conflict, 409, "IDEMPOTENCY_KEY_REUSED")
	var plans, movements int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM amuniva.card_installment_plans WHERE space_id = $1),
		       (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1)`, a.space).Scan(&plans, &movements); err != nil {
		t.Fatal(err)
	}
	if plans != 1 || movements != 1 {
		t.Fatalf("replay or conflict duplicated rows: plans=%d movements=%d", plans, movements)
	}

	// Concurrent creations with the same key record one purchase.
	const workers = 8
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, workers)
	for range workers {
		go func() {
			<-start
			results <- f.installmentPost(a, card.ID, "installment-concurrent-same", payload)
		}()
	}
	close(start)
	base := <-results
	f.check(base, 201, "")
	for range workers - 1 {
		w := <-results
		f.check(w, 201, "")
		if w.Body.String() != base.Body.String() {
			t.Fatalf("concurrent replay differs: %s", w.Body)
		}
	}
	var concurrentPlans int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.card_installment_plans WHERE space_id = $1`, a.space).Scan(&concurrentPlans); err != nil {
		t.Fatal(err)
	}
	if concurrentPlans != 2 {
		t.Fatalf("concurrent same-key plans = %d, want 2", concurrentPlans)
	}

	// Concurrent different keys each record their own purchase.
	start = make(chan struct{})
	results = make(chan *httptest.ResponseRecorder, 4)
	for i := range 4 {
		go func(index int) {
			<-start
			results <- f.installmentPost(a, card.ID,
				fmt.Sprintf("installment-concurrent-different-%d", index),
				fmt.Sprintf(`{"amount":"%d0.00","installments":2,"categoryId":%q,"effectiveDate":"2026-12-17"}`, index+1, food))
		}(i)
	}
	close(start)
	for range 4 {
		f.check(<-results, 201, "")
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.card_installment_plans WHERE space_id = $1`, a.space).Scan(&concurrentPlans); err != nil {
		t.Fatal(err)
	}
	if concurrentPlans != 6 {
		t.Fatalf("concurrent different-key plans = %d, want 6", concurrentPlans)
	}

	// A reversal and a new purchase can run concurrently without 500s.
	existing := decodeBudgetFixture[transactions.Movement](t, first)
	start = make(chan struct{})
	statuses := make(chan int, 2)
	go func() {
		<-start
		statuses <- f.send("POST", a.path()+"/transactions/"+existing.ID+"/reversal", a.token,
			"installment-concurrent-reverse", "").Code
	}()
	go func() {
		<-start
		statuses <- f.installmentPost(a, card.ID, "installment-concurrent-new",
			fmt.Sprintf(`{"amount":"25.00","installments":2,"categoryId":%q,"effectiveDate":"2026-12-17"}`, food)).Code
	}()
	close(start)
	for range 2 {
		if status := <-statuses; status != 201 {
			t.Fatalf("concurrent reversal/creation status = %d, want 201", status)
		}
	}
	listed := f.installmentListPage(a, card.ID, "?pageSize=100")
	if len(listed.InstallmentPurchases) != 6 {
		t.Fatalf("active purchases after concurrent reversal = %d, want 6", len(listed.InstallmentPurchases))
	}
	for _, item := range listed.InstallmentPurchases {
		if item.TransactionID == existing.ID {
			t.Fatal("reversed purchase remained listed")
		}
	}
	// Reversal wins over the original expense in the December budget.
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "245.00" {
		t.Fatalf("budget spent = %s, want active purchases 245.00", detail.Totals.Spent)
	}
}

func TestInstallmentKeysetPaginationAndQueryValidation(t *testing.T) {
	f := newBudgetFixtureWithClock(t, func() time.Time {
		return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	})
	a, b := f.register(), f.register()
	card := f.installmentCard(a, "card-pages", "20")
	secondCard := f.installmentCard(a, "card-pages-2", "20")
	foreignCard := f.installmentCard(b, "card-pages-foreign", "20")

	var ids []string
	dates := []string{"2026-12-17", "2026-12-16", "2026-12-15", "2026-12-14", "2026-12-13"}
	for i, date := range dates {
		w := f.installmentPost(a, card.ID, fmt.Sprintf("page-%d", i),
			fmt.Sprintf(`{"amount":"%d0.00","installments":2,"effectiveDate":%q}`, i+10, date))
		f.check(w, 201, "")
		ids = append(ids, decodeBudgetFixture[transactions.Movement](t, w).ID)
	}
	getDates := func(page transactions.InstallmentPurchaseList) []string {
		out := make([]string, len(page.InstallmentPurchases))
		for i, item := range page.InstallmentPurchases {
			out[i] = item.EffectiveDate
		}
		return out
	}
	page1 := f.installmentListPage(a, card.ID, "?pageSize=2")
	if page1.NextCursor == nil || strings.Join(getDates(page1), ",") != "2026-12-17,2026-12-16" {
		t.Fatalf("unexpected page 1: %+v", page1)
	}
	page2 := f.installmentListPage(a, card.ID, "?pageSize=2&cursor="+*page1.NextCursor)
	if page2.NextCursor == nil || strings.Join(getDates(page2), ",") != "2026-12-15,2026-12-14" {
		t.Fatalf("unexpected page 2: %+v", page2)
	}
	page3 := f.installmentListPage(a, card.ID, "?pageSize=2&cursor="+*page2.NextCursor)
	if page3.NextCursor != nil || strings.Join(getDates(page3), ",") != "2026-12-13" {
		t.Fatalf("unexpected page 3: %+v", page3)
	}
	all := f.installmentListPage(a, card.ID, "")
	if len(all.InstallmentPurchases) != 5 || all.NextCursor != nil {
		t.Fatalf("default page size did not list all: %+v", all)
	}

	// Cursors are bound to the space and card.
	f.check(f.installmentList(a, secondCard.ID, "?cursor="+*page1.NextCursor), 400, "VALIDATION_FAILED")
	f.check(f.installmentList(a, card.ID, "?cursor=tampered"), 400, "VALIDATION_FAILED")
	for _, tc := range []struct{ query, field string }{
		{"?pageSize=0", "pageSize"},
		{"?pageSize=101", "pageSize"},
		{"?pageSize=abc", "pageSize"},
		{"?pageSize=1&pageSize=2", "pageSize"},
		{"?pageSize=", "pageSize"},
		{"?cursor=", "cursor"},
		{"?cursor=a&cursor=b", "cursor"},
		{"?unknown=1", "query"},
	} {
		w := f.installmentList(a, card.ID, tc.query)
		if w.Code != 400 || !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":["%s"]`, tc.field)) {
			t.Fatalf("query %s returned %d: %s", tc.query, w.Code, w.Body)
		}
	}

	// Reversing a middle item removes it while keeping keyset pages stable.
	f.check(f.send("POST", a.path()+"/transactions/"+ids[1]+"/reversal", a.token, "reverse-page", ""), 201, "")
	afterReverse := f.installmentListPage(a, card.ID, "?pageSize=10")
	if got := strings.Join(getDates(afterReverse), ","); got != "2026-12-17,2026-12-15,2026-12-14,2026-12-13" {
		t.Fatalf("reversed item not removed: %s", got)
	}
	// A foreign user or foreign card never sees this list.
	f.check(f.installmentList(b, foreignCard.ID, ""), 200, "")
	if page := f.installmentListPage(b, foreignCard.ID, ""); len(page.InstallmentPurchases) != 0 {
		t.Fatalf("foreign card leaked purchases: %+v", page)
	}
	f.check(f.installmentList(b, card.ID, ""), 404, "NOT_FOUND")
}

func TestCardInstallmentPlanDatabaseInvariants(t *testing.T) {
	f := newBudgetFixtureWithClock(t, func() time.Time {
		return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	})
	a := f.register()
	card := f.installmentCard(a, "card-invariants", "20")
	bank := f.account(a, "BANK", "100")
	food := f.category(a, "EXPENSE", 0)
	purchase := f.installmentPost(a, card.ID, "invariant-buy",
		fmt.Sprintf(`{"amount":"100.00","installments":2,"categoryId":%q,"effectiveDate":"2026-12-17"}`, food))
	f.check(purchase, 201, "")
	movement := decodeBudgetFixture[transactions.Movement](t, purchase)

	var planRow string
	if err := f.runtime.QueryRow(t.Context(), `SELECT to_jsonb(p)::text FROM amuniva.card_installment_plans p
		JOIN amuniva.financial_transactions t ON t.id = p.transaction_id WHERE t.public_id = $1`, movement.ID).Scan(&planRow); err != nil {
		t.Fatal(err)
	}
	// The trigger keeps plans tied to EXPENSE movements on credit cards, and the
	// facade rejects other kinds/accounts.
	bankExpense := f.movement(a, "bank-expense", "EXPENSE", bank, "", food, "10", "2026-12-17")
	cardPayment := f.movement(a, "card-payment", "CARD_PAYMENT", bank, card.ID, "", "5", "2026-12-17")
	for _, publicID := range []string{bankExpense.ID, cardPayment.ID} {
		_, err := f.runtime.Exec(t.Context(), `
			SELECT amuniva.create_card_installment_plan($1::uuid, $2::uuid, $3::uuid, 2::smallint, 500::bigint, '2026-12-20'::date, NULL::integer)`,
			a.space, a.user, publicID)
		requirePgError(t, err, "AM121")
	}
	var bankTxID int64
	if err := f.runtime.QueryRow(t.Context(), `SELECT id FROM amuniva.financial_transactions WHERE space_id = $1 AND public_id = $2`, a.space, bankExpense.ID).Scan(&bankTxID); err != nil {
		t.Fatal(err)
	}
	_, err := f.owner.Exec(t.Context(), `
		INSERT INTO amuniva.card_installment_plans
			(transaction_id, space_id, installment_count, installment_minor, first_installment_date)
		VALUES ($1, $2, 2, 500, '2026-12-20')`, bankTxID, a.space)
	requirePgError(t, err, "AM121")

	// Runtime only has SELECT on plans; direct writes are denied.
	_, err = f.runtime.Exec(t.Context(), `
		INSERT INTO amuniva.card_installment_plans
			(transaction_id, space_id, installment_count, installment_minor, first_installment_date)
		VALUES ($1, $2, 2, 500, '2026-12-20')`, bankTxID, a.space)
	requirePgError(t, err, "42501")
	_, err = f.runtime.Exec(t.Context(), `UPDATE amuniva.card_installment_plans SET installment_minor = 1`)
	requirePgError(t, err, "42501")
	_, err = f.runtime.Exec(t.Context(), `DELETE FROM amuniva.card_installment_plans`)
	requirePgError(t, err, "42501")

	// Even the owner cannot mutate, delete or truncate plans.
	_, err = f.owner.Exec(t.Context(), `UPDATE amuniva.card_installment_plans SET installment_minor = 1`)
	requirePgError(t, err, "AM002")
	_, err = f.owner.Exec(t.Context(), `DELETE FROM amuniva.card_installment_plans`)
	requirePgError(t, err, "AM002")
	_, err = f.owner.Exec(t.Context(), `TRUNCATE amuniva.card_installment_plans`)
	requirePgError(t, err, "AM002")
	var after string
	if err := f.runtime.QueryRow(t.Context(), `SELECT to_jsonb(p)::text FROM amuniva.card_installment_plans p
		JOIN amuniva.financial_transactions t ON t.id = p.transaction_id WHERE t.public_id = $1`, movement.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != planRow {
		t.Fatalf("immutable plan changed: %s -> %s", planRow, after)
	}

	// Check constraints reject malformed plans even for the owner.
	for _, statement := range []struct {
		sql  string
		code string
	}{
		{`INSERT INTO amuniva.card_installment_plans (transaction_id, space_id, installment_count, installment_minor, first_installment_date)
			SELECT t.id, $2, 1, 500, '2026-12-20' FROM amuniva.financial_transactions t WHERE t.public_id = $1`, "23514"},
		{`INSERT INTO amuniva.card_installment_plans (transaction_id, space_id, installment_count, installment_minor, first_installment_date)
			SELECT t.id, $2, 61, 500, '2026-12-20' FROM amuniva.financial_transactions t WHERE t.public_id = $1`, "23514"},
		{`INSERT INTO amuniva.card_installment_plans (transaction_id, space_id, installment_count, installment_minor, first_installment_date)
			SELECT t.id, $2, 2, 0, '2026-12-20' FROM amuniva.financial_transactions t WHERE t.public_id = $1`, "23514"},
		{`INSERT INTO amuniva.card_installment_plans (transaction_id, space_id, installment_count, installment_minor, first_installment_date, annual_rate_e4)
			SELECT t.id, $2, 2, 500, '2026-12-20', 10000000 FROM amuniva.financial_transactions t WHERE t.public_id = $1`, "23514"},
		{`INSERT INTO amuniva.card_installment_plans (transaction_id, space_id, installment_count, installment_minor, first_installment_date)
			SELECT t.id, $2, 2, 500, '2026-12-20' FROM amuniva.financial_transactions t WHERE t.public_id = $1`, "23505"},
	} {
		_, err := f.owner.Exec(t.Context(), statement.sql, movement.ID, a.space)
		requirePgError(t, err, statement.code)
	}
}
