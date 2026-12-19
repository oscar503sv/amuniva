//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func loanAccountBody(kind, opening, creditor, original, extraLoan string) string {
	loan := fmt.Sprintf(`"creditor":%q,"originalAmount":%q`, creditor, original)
	if extraLoan != "" {
		loan += "," + extraLoan
	}
	return fmt.Sprintf(`{"name":"Cuenta %s","type":%q,"openingBalance":%q,"loan":{%s}}`, kind, kind, opening, loan)
}

func (f budgetFixture) createLoanAccount(user budgetUser, key, body string) ledger.Account {
	f.t.Helper()
	w := f.send("POST", user.path()+"/accounts", user.token, key, body)
	f.check(w, 201, "")
	account := decodeBudgetFixture[ledger.Account](f.t, w)
	if !ledgerAccountUUID(account.ID) || w.Header().Get("Location") != user.path()+"/accounts/"+account.ID {
		f.t.Fatalf("unexpected loan account: %+v", account)
	}
	return account
}

func ledgerAccountUUID(id string) bool { return len(id) == 36 && id[14] == '7' }

func (f budgetFixture) loanPayment(user budgetUser, loanID, key, body string) *httptest.ResponseRecorder {
	return f.send("POST", user.path()+"/accounts/"+loanID+"/loan/payments", user.token, key, body)
}

func (f budgetFixture) loanDisbursement(user budgetUser, loanID, key, body string) *httptest.ResponseRecorder {
	return f.send("POST", user.path()+"/accounts/"+loanID+"/loan/disbursements", user.token, key, body)
}

func (f budgetFixture) loanInfo(user budgetUser, loanID string) ledger.Loan {
	f.t.Helper()
	w := f.send("GET", user.path()+"/accounts/"+loanID+"/loan", user.token, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[ledger.Loan](f.t, w)
}

func loanPaymentBody(account, principal, interest, fees, category, date, description string) string {
	body := fmt.Sprintf(`{"accountId":%q,"principal":%q,"interest":%q,"fees":%q`, account, principal, interest, fees)
	if category != "" {
		body += fmt.Sprintf(`,"categoryId":%q`, category)
	}
	if date != "" {
		body += fmt.Sprintf(`,"effectiveDate":%q`, date)
	}
	if description != "" {
		body += fmt.Sprintf(`,"description":%q`, description)
	}
	return body + "}"
}

func loanTestFixture(t *testing.T, now time.Time) budgetFixture {
	return newBudgetFixtureWithClock(t, func() time.Time { return now })
}

func TestLoansLifecycleInvariantsAndBudgets(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := loanTestFixture(t, now)
	a, b := f.register(), f.register()
	bank := f.account(a, "BANK", "0")
	food := f.category(a, "EXPENSE", 0)
	const date = "2026-12-17"

	loanAccount := f.createLoanAccount(a, "loan-main", loanAccountBody(
		"LOAN", "0", "  Banco  ", "1200.00",
		`"annualRate":"12.7500","termMonths":12,"installment":"100.00","paymentDay":15,"startDate":"2026-12-01"`+
			fmt.Sprintf(`,"disbursementAccountId":%q`, bank),
	))
	if loanAccount.Type != "LOAN" || loanAccount.Class != ledger.ClassLiability || loanAccount.Balance != "1200.00" {
		t.Fatalf("unexpected loan account: %+v", loanAccount)
	}
	loanID := loanAccount.ID

	var disbursementID string
	var movements, postings, systemPostings int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT t.public_id::text,
		       (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1 AND kind = 'LOAN_DISBURSEMENT'),
		       (SELECT count(*) FROM amuniva.journal_postings p JOIN amuniva.financial_transactions t2 ON t2.journal_entry_id = p.journal_entry_id WHERE t2.space_id = $1 AND t2.kind = 'LOAN_DISBURSEMENT'),
		       (SELECT count(*) FROM amuniva.journal_postings p
		        JOIN amuniva.journal_entries j ON j.id = p.journal_entry_id
		        JOIN amuniva.ledger_accounts la ON la.id = p.ledger_account_id
		        JOIN amuniva.financial_transactions t2 ON t2.journal_entry_id = p.journal_entry_id
		        WHERE t2.space_id = $1 AND t2.kind = 'LOAN_DISBURSEMENT' AND la.system_key IN ('INCOME', 'EXPENSE'))
		FROM amuniva.financial_transactions AS t
		WHERE t.space_id = $1 AND t.kind = 'LOAN_DISBURSEMENT'`, a.space).Scan(&disbursementID, &movements, &postings, &systemPostings); err != nil {
		t.Fatal(err)
	}
	if movements != 1 || postings != 2 || systemPostings != 0 {
		t.Fatalf("unexpected disbursement ledger: movements=%d postings=%d system=%d", movements, postings, systemPostings)
	}
	var debitAccount, creditAccount string
	var debitMinor, creditMinor int64
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT da.id::text, ca.id::text, p.debit_minor, p2.credit_minor
		FROM amuniva.financial_transactions t
		JOIN amuniva.journal_postings p ON p.journal_entry_id = t.journal_entry_id AND p.debit_minor > 0
		JOIN amuniva.journal_postings p2 ON p2.journal_entry_id = t.journal_entry_id AND p2.credit_minor > 0
		JOIN amuniva.financial_accounts da ON da.ledger_account_id = p.ledger_account_id AND da.space_id = t.space_id
		JOIN amuniva.financial_accounts ca ON ca.ledger_account_id = p2.ledger_account_id AND ca.space_id = t.space_id
		WHERE t.public_id = $1`, disbursementID).Scan(&debitAccount, &creditAccount, &debitMinor, &creditMinor); err != nil {
		t.Fatal(err)
	}
	if debitAccount != bank || creditAccount != loanID || debitMinor != 120000 || creditMinor != 120000 {
		t.Fatalf("unexpected disbursement accounts/amounts: %s %s %d %d", debitAccount, creditAccount, debitMinor, creditMinor)
	}

	info := f.loanInfo(a, loanID)
	if info.Creditor != "Banco" || info.OriginalAmount != "1200.00" || info.AnnualRate == nil || *info.AnnualRate != "12.75" ||
		info.TermMonths == nil || *info.TermMonths != 12 || info.Installment == nil || *info.Installment != "100.00" ||
		info.PaymentDay == nil || *info.PaymentDay != 15 || info.StartDate == nil || *info.StartDate != "2026-12-01" ||
		info.PendingBalance != "1200.00" || info.PaidPercentage != "0.00" || info.PrincipalPaid != "0.00" ||
		info.InterestPaid != "0.00" || info.FeesPaid != "0.00" || info.RemainingInstallments != 11 ||
		info.NextPaymentDate == nil || *info.NextPaymentDate != "2027-01-15" || info.SuggestedInstallment != "100.00" {
		t.Fatalf("unexpected loan details: %+v", info)
	}

	suggestionResp := f.send("GET", a.path()+"/accounts/"+loanID+"/loan/suggestion?date=2026-12-10", a.token, "", "")
	f.check(suggestionResp, 200, "")
	suggestion := decodeBudgetFixture[ledger.LoanSuggestion](t, suggestionResp)
	if suggestion.Principal != "87.25" || suggestion.Interest != "12.75" || suggestion.Fees != "0.00" || suggestion.Total != "100.00" {
		t.Fatalf("unexpected suggestion: %+v", suggestion)
	}
	scheduleResp := f.send("GET", a.path()+"/accounts/"+loanID+"/loan/schedule", a.token, "", "")
	f.check(scheduleResp, 200, "")
	schedule := decodeBudgetFixture[ledger.LoanSchedule](t, scheduleResp)
	if len(schedule.Rows) != 11 || schedule.Rows[0].Date == nil || *schedule.Rows[0].Date != "2027-01-15" ||
		schedule.Rows[0].Payment != "100.00" || schedule.Rows[0].Principal != "87.25" || schedule.Rows[0].Interest != "12.75" ||
		schedule.Rows[0].Fees != "0.00" {
		t.Fatalf("unexpected schedule: %+v", schedule.Rows)
	}

	budget := f.create(a, "dec-loan-budget", `{"period":"2026-12","totalLimit":"100"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+food, a.token, "", `{"amount":"50"}`), 204, "")
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "0.00" {
		t.Fatalf("disbursement counted as spending: %+v", detail.Totals)
	}

	payments := []struct {
		key, principal, interest, fees string
		postings                       int
		debitLoan, debitExpense        int64
		amount                         string
	}{
		{"loan-p1", "87.25", "12.75", "0", 3, 8725, 1275, "100.00"},
		{"loan-p2", "10.00", "0", "0", 2, 1000, 0, "10.00"},
		{"loan-p3", "0", "5.00", "1.50", 2, 0, 650, "6.50"},
	}
	var movementIDs []string
	for i, payment := range payments {
		w := f.loanPayment(a, loanID, payment.key, loanPaymentBody(bank, payment.principal, payment.interest, payment.fees, food, date, fmt.Sprintf("Cuota %d", i+1)))
		f.check(w, 201, "")
		item := decodeBudgetFixture[transactions.Movement](t, w)
		if item.Type != "LOAN_PAYMENT" || item.AccountID != bank || item.CounterAccountID == nil || *item.CounterAccountID != loanID ||
			item.CategoryID != nil || item.Amount != payment.amount || item.LoanPayment == nil ||
			item.LoanPayment.CategoryID == nil || *item.LoanPayment.CategoryID != food ||
			w.Header().Get("Location") != a.path()+"/transactions/"+item.ID {
			t.Fatalf("unexpected loan payment response: %+v", item)
		}
		movementIDs = append(movementIDs, item.ID)
		var count int
		var debitLoan, debitExpense, creditBank, totalDebit, totalCredit int64
		if err := f.runtime.QueryRow(t.Context(), `
			SELECT count(*),
			       coalesce(sum(p.debit_minor) FILTER (WHERE fa.id = $2), 0)::bigint,
			       coalesce(sum(p.debit_minor) FILTER (WHERE la.system_key = 'EXPENSE'), 0)::bigint,
			       coalesce(sum(p.credit_minor) FILTER (WHERE fa2.id = $3), 0)::bigint,
			       coalesce(sum(p.debit_minor), 0)::bigint,
			       coalesce(sum(p.credit_minor), 0)::bigint
			FROM amuniva.financial_transactions AS t
			JOIN amuniva.journal_postings AS p ON p.journal_entry_id = t.journal_entry_id
			LEFT JOIN amuniva.financial_accounts AS fa ON fa.ledger_account_id = p.ledger_account_id AND fa.space_id = t.space_id
			LEFT JOIN amuniva.ledger_accounts AS la ON la.id = p.ledger_account_id AND la.space_id = t.space_id
			LEFT JOIN amuniva.financial_accounts AS fa2 ON fa2.ledger_account_id = p.ledger_account_id AND fa2.space_id = t.space_id
			WHERE t.public_id = $1`, item.ID, loanID, bank).Scan(&count, &debitLoan, &debitExpense, &creditBank, &totalDebit, &totalCredit); err != nil {
			t.Fatal(err)
		}
		if count != payment.postings || debitLoan != payment.debitLoan || debitExpense != payment.debitExpense ||
			creditBank != totalCredit || totalDebit != totalCredit {
			t.Fatalf("payment %d ledger mismatch: count=%d loan=%d expense=%d bank=%d total=%d/%d",
				i+1, count, debitLoan, debitExpense, creditBank, totalDebit, totalCredit)
		}
	}

	info = f.loanInfo(a, loanID)
	if info.PendingBalance != "1102.75" || info.PaidPercentage != "8.10" || info.PrincipalPaid != "97.25" ||
		info.InterestPaid != "17.75" || info.FeesPaid != "1.50" || info.SuggestedInstallment != "100.00" {
		t.Fatalf("unexpected loan summary after payments: %+v", info)
	}
	detail := f.detail(a, budget.ID)
	if detail.Totals.Spent != "19.25" || detail.Unbudgeted.Spent != "0.00" || len(detail.Allocations) != 1 ||
		detail.Allocations[0].Spent != "19.25" || detail.Allocations[0].Available != "30.75" {
		t.Fatalf("loan interest/fees budget mismatch: %+v", detail)
	}

	categoryHistory := f.send("GET", a.path()+"/transactions?categoryId="+food, a.token, "", "")
	f.check(categoryHistory, 200, "")
	listed := decodeBudgetFixture[struct{ Transactions []transactions.Movement }](t, categoryHistory)
	for _, id := range movementIDs {
		if !slices.ContainsFunc(listed.Transactions, func(m transactions.Movement) bool {
			return m.ID == id && m.Type == "LOAN_PAYMENT"
		}) {
			t.Fatalf("history category filter missed loan payment %s", id)
		}
	}
	disbursementHistory := f.send("GET", a.path()+"/transactions?type=LOAN_DISBURSEMENT", a.token, "", "")
	f.check(disbursementHistory, 200, "")
	disbursements := decodeBudgetFixture[struct{ Transactions []transactions.Movement }](t, disbursementHistory)
	if len(disbursements.Transactions) != 1 || disbursements.Transactions[0].ID != disbursementID ||
		disbursements.Transactions[0].LoanPayment != nil {
		t.Fatalf("unexpected disbursement history: %+v", disbursements.Transactions)
	}

	reversalResp := f.send("POST", a.path()+"/transactions/"+movementIDs[2]+"/reversal", a.token, "loan-rev3", "")
	f.check(reversalResp, 201, "")
	reversal := decodeBudgetFixture[transactions.Movement](t, reversalResp)
	if reversal.Type != "REVERSAL" || reversal.ReversalOf == nil || *reversal.ReversalOf != movementIDs[2] ||
		reversal.LoanPayment == nil || reversal.LoanPayment.Principal != "0.00" ||
		reversal.LoanPayment.Interest != "5.00" || reversal.LoanPayment.Fees != "1.50" ||
		reversal.LoanPayment.CategoryID == nil || *reversal.LoanPayment.CategoryID != food {
		t.Fatalf("unexpected loan reversal: %+v", reversal)
	}
	info = f.loanInfo(a, loanID)
	if info.PendingBalance != "1102.75" || info.PrincipalPaid != "97.25" || info.InterestPaid != "12.75" || info.FeesPaid != "0.00" {
		t.Fatalf("reversal did not restore loan summary: %+v", info)
	}
	if detail = f.detail(a, budget.ID); detail.Totals.Spent != "12.75" {
		t.Fatalf("reversal did not restore budget: %+v", detail.Totals)
	}

	// Loan without disbursement: OPENING carries the current debt.
	noDisbursement := f.createLoanAccount(a, "loan-opening", loanAccountBody(
		"LOAN", "500.00", "Financiera", "1200.00",
		`"annualRate":"0","termMonths":6,"paymentDay":31,"startDate":"2026-12-10"`,
	))
	if noDisbursement.Balance != "500.00" {
		t.Fatalf("opening loan balance = %s", noDisbursement.Balance)
	}
	openingInfo := f.loanInfo(a, noDisbursement.ID)
	if openingInfo.PendingBalance != "500.00" || openingInfo.AnnualRate == nil || *openingInfo.AnnualRate != "0" ||
		openingInfo.Installment != nil || openingInfo.RemainingInstallments != 6 ||
		openingInfo.NextPaymentDate == nil || *openingInfo.NextPaymentDate != "2026-12-31" ||
		openingInfo.SuggestedInstallment != "83.33" {
		t.Fatalf("unexpected opening loan info: %+v", openingInfo)
	}
	rateZeroSuggestion := f.send("GET", a.path()+"/accounts/"+noDisbursement.ID+"/loan/suggestion?date=2026-12-10", a.token, "", "")
	f.check(rateZeroSuggestion, 200, "")
	if got := decodeBudgetFixture[ledger.LoanSuggestion](t, rateZeroSuggestion); got.Interest != "0.00" || got.Principal != "83.33" || got.Total != "83.33" {
		t.Fatalf("unexpected zero-rate suggestion: %+v", got)
	}

	// Informal debt requires only creditor and original amount.
	informal := f.createLoanAccount(a, "informal-debt", loanAccountBody(
		"INFORMAL_DEBT", "250.00", "Luis", "300.00", "",
	))
	informalInfo := f.loanInfo(a, informal.ID)
	if informalInfo.Type != "INFORMAL_DEBT" || informalInfo.AnnualRate != nil || informalInfo.TermMonths != nil ||
		informalInfo.Installment != nil || informalInfo.PaymentDay != nil || informalInfo.StartDate != nil ||
		informalInfo.PendingBalance != "250.00" || informalInfo.PaidPercentage != "16.67" ||
		informalInfo.RemainingInstallments != 1 || informalInfo.NextPaymentDate != nil ||
		informalInfo.SuggestedInstallment != "250.00" {
		t.Fatalf("unexpected informal debt info: %+v", informalInfo)
	}

	// PATCH metadata audits only effective changes.
	patchPath := a.path() + "/accounts/" + loanID + "/loan"
	f.check(f.send("PATCH", patchPath, a.token, "", `{"creditor":"  Banco Nuevo  "}`), 200, "")
	f.check(f.send("PATCH", patchPath, a.token, "", `{"creditor":"Banco Nuevo"}`), 200, "")
	var loanAudits int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_id = $2 AND resource_type = 'FINANCIAL_ACCOUNT'
		  AND action = 'LOAN_DETAILS_UPDATED' AND actor_user_id = $3`, a.space, loanID, a.user).Scan(&loanAudits); err != nil {
		t.Fatal(err)
	}
	if loanAudits != 1 || f.loanInfo(a, loanID).Creditor != "Banco Nuevo" {
		t.Fatalf("unexpected loan update audit count %d", loanAudits)
	}
	f.check(f.send("PATCH", patchPath, a.token, "", `{"annualRate":null}`), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", patchPath, a.token, "", `{}`), 400, "VALIDATION_FAILED")

	// A foreign user never sees the loan.
	for _, route := range []struct{ method, suffix, body string }{
		{"GET", "", ""}, {"PATCH", "", `{"creditor":"Otro"}`},
		{"GET", "/suggestion", ""}, {"GET", "/schedule", ""},
	} {
		w := f.send(route.method, b.path()+"/accounts/"+loanID+"/loan"+route.suffix, b.token, "foreign-loan", route.body)
		f.check(w, 404, "NOT_FOUND")
	}
}

func TestLoanValidationIsolationAndIdempotency(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := loanTestFixture(t, now)
	a, b := f.register(), f.register()
	bank := f.account(a, "BANK", "100")
	cash := f.account(a, "CASH", "10")
	card := f.account(a, "CREDIT_CARD", "0")
	food := f.category(a, "EXPENSE", 0)
	incomeCategory := f.category(a, "INCOME", 0)
	foreignBank := f.account(b, "BANK", "100")
	foreignLoanAccount := f.createLoanAccount(b, "foreign-loan", loanAccountBody("LOAN", "0", "Banco B", "100.00",
		`"annualRate":"10","termMonths":12,"paymentDay":10,"startDate":"2026-11-01"`))
	foreignCategory := f.category(b, "EXPENSE", 0)
	const date = "2026-12-17"
	validLoanFields := `"annualRate":"12.75","termMonths":12,"paymentDay":15,"startDate":"2026-12-01"`
	loan := f.createLoanAccount(a, "valid-loan", loanAccountBody("LOAN", "0", "Banco", "500.00",
		validLoanFields+fmt.Sprintf(`,"disbursementAccountId":%q`, bank)))
	loanID := loan.ID

	// Account creation validation.
	invalidLoans := []struct {
		name string
		body string
		code int
	}{
		{"missing loan object", `{"name":"X","type":"LOAN","openingBalance":"0"}`, 400},
		{"loan on non-loan", `{"name":"X","type":"BANK","openingBalance":"0","loan":{"creditor":"A","originalAmount":"1"}}`, 400},
		{"card on loan", fmt.Sprintf(`{"name":"X","type":"LOAN","openingBalance":"0","creditCard":{"color":"green"},"loan":{"creditor":"A","originalAmount":"1",%s}}`, validLoanFields), 400},
		{"missing creditor", `{"name":"X","type":"LOAN","openingBalance":"0","loan":{"originalAmount":"1",` + validLoanFields + `}}`, 400},
		{"blank creditor", `{"name":"X","type":"LOAN","openingBalance":"0","loan":{"creditor":"   ","originalAmount":"1",` + validLoanFields + `}}`, 400},
		{"large creditor", loanAccountBody("LOAN", "0", strings.Repeat("á", 121), "1", validLoanFields), 400},
		{"zero original", loanAccountBody("LOAN", "0", "A", "0", validLoanFields), 400},
		{"rate scale", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"12.34567","termMonths":12,"paymentDay":15,"startDate":"2026-12-01"`), 400},
		{"rate range", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"1000","termMonths":12,"paymentDay":15,"startDate":"2026-12-01"`), 400},
		{"negative rate", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"-1","termMonths":12,"paymentDay":15,"startDate":"2026-12-01"`), 400},
		{"term low", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"1","termMonths":0,"paymentDay":15,"startDate":"2026-12-01"`), 400},
		{"term high", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"1","termMonths":601,"paymentDay":15,"startDate":"2026-12-01"`), 400},
		{"day low", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"1","termMonths":12,"paymentDay":0,"startDate":"2026-12-01"`), 400},
		{"day high", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"1","termMonths":12,"paymentDay":32,"startDate":"2026-12-01"`), 400},
		{"start date", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"1","termMonths":12,"paymentDay":15,"startDate":"2026-02-30"`), 400},
		{"disbursement future start", loanAccountBody("LOAN", "0", "A", "10", `"annualRate":"12.75","termMonths":12,"paymentDay":15,"startDate":"2026-12-18"`+fmt.Sprintf(`,"disbursementAccountId":%q`, bank)), 400},
		{"disbursement with opening", loanAccountBody("LOAN", "1", "A", "10", validLoanFields+fmt.Sprintf(`,"disbursementAccountId":%q`, bank)), 400},
		{"foreign disbursement", loanAccountBody("LOAN", "0", "A", "10", validLoanFields+fmt.Sprintf(`,"disbursementAccountId":%q`, foreignBank)), 404},
		{"malformed disbursement", loanAccountBody("LOAN", "0", "A", "10", validLoanFields+`,"disbursementAccountId":"bad"`), 400},
		{"informal missing creditor", `{"name":"X","type":"INFORMAL_DEBT","openingBalance":"0","loan":{"originalAmount":"1"}}`, 400},
		{"informal optional invalid", loanAccountBody("INFORMAL_DEBT", "0", "A", "10", `"termMonths":0`), 400},
		{"unknown loan field", loanAccountBody("LOAN", "0", "A", "10", validLoanFields+`,"extra":1`), 400},
	}
	for i, tc := range invalidLoans {
		t.Run(tc.name, func(t *testing.T) {
			code := "VALIDATION_FAILED"
			if tc.code == 404 {
				code = "NOT_FOUND"
			}
			f.check(f.send("POST", a.path()+"/accounts", a.token, fmt.Sprintf("invalid-loan-%d", i), tc.body), tc.code, code)
		})
	}
	f.check(f.send("GET", a.path()+"/accounts/"+cash+"/loan", a.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("PATCH", a.path()+"/accounts/"+cash+"/loan", a.token, "", `{"creditor":"Nuevo"}`), 404, "NOT_FOUND")
	f.check(f.send("GET", b.path()+"/accounts/"+loanID+"/loan", b.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("POST", a.path()+"/transactions", a.token, "generic-loan-kind",
		fmt.Sprintf(`{"type":"LOAN_PAYMENT","accountId":%q,"counterAccountId":%q,"amount":"1","effectiveDate":"%s"}`, bank, loanID, date)), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/transactions", a.token, "generic-loan-disbursement",
		fmt.Sprintf(`{"type":"LOAN_DISBURSEMENT","accountId":%q,"counterAccountId":%q,"amount":"1","effectiveDate":"%s"}`, bank, loanID, date)), 400, "VALIDATION_FAILED")

	// Archived disbursement account rolls back the account creation.
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/archive", a.token, "", ""), 200, "")
	f.check(f.send("POST", a.path()+"/accounts", a.token, "archived-disbursement",
		loanAccountBody("LOAN", "0", "A", "10", validLoanFields+fmt.Sprintf(`,"disbursementAccountId":%q`, bank))), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/reactivate", a.token, "", ""), 200, "")

	// Payment validation.
	validPayment := func(account, principal, interest, fees, category, date string) string {
		return loanPaymentBody(account, principal, interest, fees, category, date, "")
	}
	invalidPayments := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"cash loan type", a.path() + "/accounts/" + cash + "/loan/payments", validPayment(bank, "1", "0", "0", "", date), 400, "VALIDATION_FAILED"},
		{"liability payer", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(card, "1", "0", "0", "", date), 400, "VALIDATION_FAILED"},
		{"same account", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(loanID, "1", "0", "0", "", date), 400, "VALIDATION_FAILED"},
		{"foreign loan", b.path() + "/accounts/" + foreignLoanAccount.ID + "/loan/payments", validPayment(foreignBank, "1", "0", "0", "", date), 404, "NOT_FOUND"},
		{"foreign payer", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(foreignBank, "1", "0", "0", "", date), 404, "NOT_FOUND"},
		{"foreign category", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "1", "0", "0", foreignCategory, date), 404, "NOT_FOUND"},
		{"income category", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "1", "0", "0", incomeCategory, date), 400, "VALIDATION_FAILED"},
		{"zero total", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "0", "0", "0", "", date), 400, "VALIDATION_FAILED"},
		{"negative principal", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "-1", "0", "0", "", date), 400, "VALIDATION_FAILED"},
		{"overflow total", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "1000000000000.00", "0.01", "0", "", date), 400, "VALIDATION_FAILED"},
		{"scale overflow", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "1.001", "0", "0", "", date), 400, "VALIDATION_FAILED"},
		{"future date", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "1", "0", "0", "", "2026-12-18"), 400, "VALIDATION_FAILED"},
		{"invalid date", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(bank, "1", "0", "0", "", "2026-02-30"), 400, "VALIDATION_FAILED"},
		{"blank description", a.path() + "/accounts/" + loanID + "/loan/payments", loanPaymentBody(bank, "1", "0", "0", "", date, "   "), 400, "VALIDATION_FAILED"},
		{"insufficient cash", a.path() + "/accounts/" + loanID + "/loan/payments", validPayment(cash, "20", "0", "0", "", date), 422, "INSUFFICIENT_CASH"},
	}
	for i, tc := range invalidPayments {
		t.Run(tc.name, func(t *testing.T) {
			f.check(f.send("POST", tc.path, a.token, fmt.Sprintf("invalid-pay-%d", i), tc.body), tc.status, tc.code)
		})
	}

	// Archived loan and archived category are rejected.
	f.check(f.send("POST", a.path()+"/accounts/"+loanID+"/archive", a.token, "", ""), 200, "")
	f.check(f.loanPayment(a, loanID, "archived-loan", validPayment(bank, "1", "0", "0", "", date)), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/accounts/"+loanID+"/reactivate", a.token, "", ""), 200, "")
	f.exec("UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1", food)
	f.check(f.loanPayment(a, loanID, "archived-category", validPayment(bank, "1", "0", "0", food, date)), 400, "VALIDATION_FAILED")
	f.exec("UPDATE amuniva.transaction_categories SET active = true WHERE public_id = $1", food)

	// Disbursement validation.
	for i, tc := range []struct {
		name, loan, body string
		status           int
	}{
		{"zero amount", loanID, fmt.Sprintf(`{"accountId":%q,"amount":"0"}`, bank), 400},
		{"negative", loanID, fmt.Sprintf(`{"accountId":%q,"amount":"-1"}`, bank), 400},
		{"overflow", loanID, fmt.Sprintf(`{"accountId":%q,"amount":"1000000000000.01"}`, bank), 400},
		{"future", loanID, fmt.Sprintf(`{"accountId":%q,"amount":"1","effectiveDate":"2026-12-18"}`, bank), 400},
		{"foreign payer", loanID, fmt.Sprintf(`{"accountId":%q,"amount":"1"}`, foreignBank), 404},
		{"wrong loan type", cash, fmt.Sprintf(`{"accountId":%q,"amount":"1"}`, bank), 400},
	} {
		t.Run("disbursement-"+tc.name, func(t *testing.T) {
			code := "VALIDATION_FAILED"
			if tc.status == 404 {
				code = "NOT_FOUND"
			}
			f.check(f.loanDisbursement(a, tc.loan, fmt.Sprintf("invalid-disb-%d", i), tc.body), tc.status, code)
		})
	}

	// Idempotency: same key + normalized body replays, different body conflicts.
	paymentBody := validPayment(bank, "5.00", "1.00", "0", food, date)
	first := f.loanPayment(a, loanID, "idem-payment", paymentBody)
	f.check(first, 201, "")
	firstMovement := decodeBudgetFixture[transactions.Movement](t, first)
	replay := f.loanPayment(a, loanID, "idem-payment", validPayment(bank, "05.0", "1", "0.00", food, date))
	f.check(replay, 201, "")
	if replay.Body.String() != first.Body.String() || replay.Header().Get("Location") != first.Header().Get("Location") {
		t.Fatal("loan payment replay changed response")
	}
	if got := f.loanPayment(a, loanID, "idem-payment", validPayment(bank, "6.00", "1.00", "0", food, date)); got.Code != 409 ||
		!strings.Contains(got.Body.String(), `"code":"IDEMPOTENCY_KEY_REUSED"`) {
		t.Fatalf("expected reused key conflict, got %d: %s", got.Code, got.Body)
	}
	var paymentCount int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.financial_transactions
		WHERE space_id = $1 AND kind = 'LOAN_PAYMENT' AND public_id = $2`, a.space, firstMovement.ID).Scan(&paymentCount); err != nil || paymentCount != 1 {
		t.Fatalf("idempotent payment count = %d, %v", paymentCount, err)
	}
	disbBody := fmt.Sprintf(`{"accountId":%q,"amount":"2.00"}`, bank)
	disbFirst := f.loanDisbursement(a, loanID, "idem-disbursement", disbBody)
	f.check(disbFirst, 201, "")
	disbReplay := f.loanDisbursement(a, loanID, "idem-disbursement", fmt.Sprintf(`{"accountId":%q,"amount":"02"}`, bank))
	f.check(disbReplay, 201, "")
	if disbReplay.Body.String() != disbFirst.Body.String() {
		t.Fatal("loan disbursement replay changed response")
	}
	f.check(f.loanDisbursement(a, loanID, "idem-disbursement", fmt.Sprintf(`{"accountId":%q,"amount":"3"}`, bank)), 409, "IDEMPOTENCY_KEY_REUSED")
}

func TestLoanObligationPaymentAndReversal(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := loanTestFixture(t, now)
	a := f.register()
	bank := f.account(a, "BANK", "100")
	food := f.category(a, "EXPENSE", 0)
	loan := f.createLoanAccount(a, "obligation-loan", loanAccountBody(
		"LOAN", "500.00", "Banco", "500.00",
		`"annualRate":"0","termMonths":12,"paymentDay":1,"startDate":"2026-11-01"`,
	))
	obligationBody := fmt.Sprintf(`{"name":"Cuota préstamo","expectedAmount":"50","categoryId":%q,"loanAccountId":%q,"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":1},"startDate":"2026-11-01"}`, food, loan.ID)
	w := f.send("POST", a.path()+"/obligations", a.token, "loan-obligation", obligationBody)
	f.check(w, 201, "")
	obligation := decodeBudgetFixture[planning.Obligation](t, w)
	if obligation.LoanAccountID == nil || *obligation.LoanAccountID != loan.ID {
		t.Fatalf("obligation missing loan account: %+v", obligation)
	}
	cash := f.account(a, "CASH", "0")
	f.check(f.send("POST", a.path()+"/obligations", a.token, "invalid-loan-obligation", strings.Replace(obligationBody, loan.ID, cash, 1)), 400, "VALIDATION_FAILED")

	occurrences := func() []planning.Occurrence {
		t.Helper()
		r := f.send("GET", a.path()+"/obligation-occurrences?from=2026-11-01&to=2026-12-31", a.token, "", "")
		f.check(r, 200, "")
		return decodeBudgetFixture[planning.OccurrencePage](t, r).Occurrences
	}
	items := occurrences()
	if len(items) != 2 || items[0].Status != "PENDING" || items[1].Status != "PENDING" {
		t.Fatalf("unexpected obligation occurrences: %+v", items)
	}
	first, second := items[0], items[1]
	budget := f.create(a, "loan-obligation-budget", `{"period":"2026-12","totalLimit":"100"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+food, a.token, "", `{"amount":"60"}`), 204, "")

	paymentBody := loanPaymentBody(bank, "40.00", "10.00", "0", food, "2026-12-17", "")
	endpoint := a.path() + "/obligation-occurrences/" + first.ID + "/loan-payment"
	paid := f.send("POST", endpoint, a.token, "occurrence-loan-pay", paymentBody)
	f.check(paid, 204, "")
	replay := f.send("POST", endpoint, a.token, "occurrence-loan-pay", loanPaymentBody(bank, "40", "10.00", "0.00", food, "2026-12-17", ""))
	f.check(replay, 204, "")
	var movementCount int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.financial_transactions
		WHERE space_id = $1 AND kind = 'LOAN_PAYMENT'`, a.space).Scan(&movementCount); err != nil || movementCount != 1 {
		t.Fatalf("occurrence loan payment count = %d, %v", movementCount, err)
	}
	items = occurrences()
	if items[0].Status != "PAID" || items[0].TransactionID == nil {
		t.Fatalf("occurrence was not marked paid: %+v", items[0])
	}
	paidMovement := f.send("GET", a.path()+"/transactions/"+*items[0].TransactionID, a.token, "", "")
	f.check(paidMovement, 200, "")
	item := decodeBudgetFixture[transactions.Movement](t, paidMovement)
	if item.Type != "LOAN_PAYMENT" || item.Amount != "50.00" || item.LoanPayment == nil ||
		item.LoanPayment.Principal != "40.00" || item.LoanPayment.Interest != "10.00" ||
		item.LoanPayment.Fees != "0.00" || item.LoanPayment.CategoryID == nil || *item.LoanPayment.CategoryID != food ||
		item.ObligationPayment == nil || item.ObligationPayment.OccurrenceID != first.ID || item.ObligationPayment.ObligationID != obligation.ID {
		t.Fatalf("unexpected obligation loan payment movement: %+v", item)
	}
	var paidAudits, recordedAudits int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1 AND action = 'OCCURRENCE_PAID' AND resource_id = $2),
		       (SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1 AND action = 'FINANCIAL_TRANSACTION_RECORDED' AND resource_id = $3)`,
		a.space, first.ID, item.ID).Scan(&paidAudits, &recordedAudits); err != nil {
		t.Fatal(err)
	}
	if paidAudits != 1 || recordedAudits != 1 {
		t.Fatalf("unexpected obligation loan payment audits: paid=%d recorded=%d", paidAudits, recordedAudits)
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "10.00" {
		t.Fatalf("obligation loan payment budget should count only interest: %+v", detail.Totals)
	}

	// Reversal reopens the occurrence and restores balances/budget.
	rev := f.send("POST", a.path()+"/transactions/"+item.ID+"/reversal", a.token, "reverse-occurrence-loan", "")
	f.check(rev, 201, "")
	items = occurrences()
	if items[0].Status != "PENDING" || items[0].TransactionID != nil || items[0].PaidAt != nil {
		t.Fatalf("reversal did not reopen occurrence: %+v", items[0])
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "0.00" {
		t.Fatalf("reversal did not restore budget: %+v", detail.Totals)
	}
	if info := f.loanInfo(a, loan.ID); info.PendingBalance != "500.00" || info.PrincipalPaid != "0.00" ||
		info.InterestPaid != "0.00" {
		t.Fatalf("reversal did not restore loan summary: %+v", info)
	}

	// Link/unlink accepts an existing LOAN_PAYMENT movement.
	standalone := f.loanPayment(a, loan.ID, "standalone-loan-payment", loanPaymentBody(bank, "5.00", "0", "0", "", "2026-12-17", ""))
	f.check(standalone, 201, "")
	standaloneMovement := decodeBudgetFixture[transactions.Movement](t, standalone)
	linkPath := a.path() + "/obligation-occurrences/" + second.ID + "/link"
	f.check(f.send("POST", linkPath, a.token, "link-loan-payment", fmt.Sprintf(`{"transactionId":%q}`, standaloneMovement.ID)), 204, "")
	items = occurrences()
	if items[1].Status != "PAID" || items[1].TransactionID == nil || *items[1].TransactionID != standaloneMovement.ID {
		t.Fatalf("loan payment was not linked: %+v", items[1])
	}
	f.check(f.send("DELETE", linkPath, a.token, "", ""), 204, "")
	items = occurrences()
	if items[1].Status != "PENDING" || items[1].TransactionID != nil {
		t.Fatalf("loan payment was not unlinked: %+v", items[1])
	}
	f.check(f.send("POST", linkPath, a.token, "link-loan-payment-2", fmt.Sprintf(`{"transactionId":%q}`, standaloneMovement.ID)), 204, "")
	reversal := f.send("POST", a.path()+"/transactions/"+standaloneMovement.ID+"/reversal", a.token, "reverse-linked-loan", "")
	f.check(reversal, 201, "")
	items = occurrences()
	if items[1].Status != "PENDING" || items[1].TransactionID != nil {
		t.Fatalf("reversal did not reopen linked loan occurrence: %+v", items[1])
	}
}

func parseMinorAmount(t *testing.T, value string) int64 {
	t.Helper()
	whole, fraction, _ := strings.Cut(value, ".")
	if len(fraction) != 2 {
		t.Fatalf("unexpected money value %q", value)
	}
	wholeValue, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	fractionValue, err := strconv.ParseInt(fraction, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return wholeValue*100 + fractionValue
}

func formatMinorAmount(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}

func TestLoanConcurrency(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	user := base.register()
	bank := base.account(user, "BANK", "100")
	loan := base.createLoanAccount(user, "race-loan", loanAccountBody(
		"LOAN", "1000.00", "Banco", "2000.00",
		`"annualRate":"0","termMonths":120,"paymentDay":15,"startDate":"2026-12-01"`,
	))
	accountPath := user.path() + "/accounts/" + loan.ID
	payment := func(key, principal string) *httptest.ResponseRecorder {
		return base.loanPayment(user, loan.ID, key, loanPaymentBody(bank, principal, "0", "0", "", "2026-12-17", ""))
	}
	checkRaceResult := func(w *httptest.ResponseRecorder, allowTransient bool) (bool, string) {
		t.Helper()
		if w.Code == 201 {
			id := decodeBudgetFixture[transactions.Movement](t, w).ID
			return false, id
		}
		if allowTransient && w.Code == 503 && strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`) && w.Header().Get("Retry-After") == "1" {
			return true, ""
		}
		t.Fatalf("unexpected concurrent response %d: %s", w.Code, w.Body)
		return false, ""
	}
	const iterations = 50
	for i := range iterations {
		clock = clock.Add(time.Minute)
		prior := payment(fmt.Sprintf("prior-%d", i), "1.00")
		base.check(prior, 201, "")
		priorMovement := decodeBudgetFixture[transactions.Movement](t, prior)

		// Payment concurrent with reversal.
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		go func() { <-start; results <- payment(fmt.Sprintf("race-rev-pay-%d", i), "1.00") }()
		go func() {
			<-start
			results <- base.send("POST", user.path()+"/transactions/"+priorMovement.ID+"/reversal", user.token, fmt.Sprintf("race-reverse-%d", i), "")
		}()
		close(start)
		first, second := <-results, <-results
		checkRaceResult(first, true)
		checkRaceResult(second, true)

		// Two concurrent payments to the same loan.
		start = make(chan struct{})
		results = make(chan *httptest.ResponseRecorder, 2)
		go func() { <-start; results <- payment(fmt.Sprintf("race-pay-a-%d", i), "1.00") }()
		go func() { <-start; results <- payment(fmt.Sprintf("race-pay-b-%d", i), "1.00") }()
		close(start)
		for range 2 {
			w := <-results
			base.check(w, 201, "")
		}

		// Payment concurrent with a balance adjustment.
		var currentMinor int64
		if err := base.runtime.QueryRow(t.Context(), `
			SELECT b.credit_total_minor - b.debit_total_minor
			FROM amuniva.financial_accounts AS f
			JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = f.ledger_account_id
			WHERE f.id = $1`, loan.ID).Scan(&currentMinor); err != nil {
			t.Fatal(err)
		}
		targetMinor := currentMinor + 100
		adjustBody := fmt.Sprintf(`{"actualBalance":%q,"effectiveDate":"2026-12-17"}`, formatMinorAmount(targetMinor))
		start = make(chan struct{})
		results = make(chan *httptest.ResponseRecorder, 2)
		go func() { <-start; results <- payment(fmt.Sprintf("race-adjust-pay-%d", i), "1.00") }()
		go func() {
			<-start
			results <- base.send("POST", accountPath+"/balance-adjustment", user.token, fmt.Sprintf("race-adjust-%d", i), adjustBody)
		}()
		close(start)
		adjustResponses := []*httptest.ResponseRecorder{<-results, <-results}
		adjustSucceeded := false
		paymentSucceeded := false
		for _, w := range adjustResponses {
			if w.Code == 201 {
				// Distinguish payment vs adjustment by decoded movement type.
				item := decodeBudgetFixture[transactions.Movement](t, w)
				switch item.Type {
				case "ADJUSTMENT":
					adjustSucceeded = true
				case "LOAN_PAYMENT":
					paymentSucceeded = true
				default:
					t.Fatalf("unexpected movement type in race: %s", item.Type)
				}
				continue
			}
			if w.Code == 503 && strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`) {
				continue
			}
			t.Fatalf("unexpected adjustment race response %d: %s", w.Code, w.Body)
		}
		if !adjustSucceeded && !paymentSucceeded {
			t.Fatalf("iteration %d: both concurrent operations failed", i)
		}
		if paymentSucceeded {
			info := base.loanInfo(user, loan.ID)
			pending := parseMinorAmount(t, info.PendingBalance)
			if adjustSucceeded {
				if pending != targetMinor && pending != targetMinor-100 {
					t.Fatalf("iteration %d: pending %d neither %d nor %d", i, pending, targetMinor, targetMinor-100)
				}
			} else if pending != currentMinor-100 {
				t.Fatalf("iteration %d: pending %d, want %d", i, pending, currentMinor-100)
			}
		} else if adjustSucceeded {
			info := base.loanInfo(user, loan.ID)
			if pending := parseMinorAmount(t, info.PendingBalance); pending != targetMinor {
				t.Fatalf("iteration %d: pending %d, want %d", i, pending, targetMinor)
			}
		}
	}

	var mismatches, unbalanced int
	if err := base.runtime.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM (
		            SELECT a.id FROM amuniva.ledger_accounts AS a
		            LEFT JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = a.id
		            LEFT JOIN amuniva.journal_postings AS p ON p.ledger_account_id = a.id
		            WHERE a.space_id = $1
		            GROUP BY a.id, b.debit_total_minor, b.credit_total_minor
		            HAVING b.debit_total_minor IS DISTINCT FROM coalesce(sum(p.debit_minor), 0)
		                OR b.credit_total_minor IS DISTINCT FROM coalesce(sum(p.credit_minor), 0)
		        ) AS mismatch),
		        (SELECT count(*) FROM (
		            SELECT p.journal_entry_id FROM amuniva.journal_postings AS p
		            JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
		            WHERE j.space_id = $1
		            GROUP BY p.journal_entry_id
		            HAVING sum(p.debit_minor) <> sum(p.credit_minor)
		        ) AS bad)`, user.space).Scan(&mismatches, &unbalanced); err != nil {
		t.Fatal(err)
	}
	if mismatches != 0 || unbalanced != 0 {
		t.Fatalf("ledger invariant failed after races: mismatches=%d unbalanced=%d", mismatches, unbalanced)
	}
}
