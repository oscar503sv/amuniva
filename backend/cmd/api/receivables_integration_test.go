//go:build integration

package main

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func receivableBody(name, opening, debtor, original string, fields ...string) string {
	receivable := fmt.Sprintf(`"debtor":%q,"originalAmount":%q`, debtor, original)
	if len(fields) > 0 {
		receivable += "," + strings.Join(fields, ",")
	}
	return fmt.Sprintf(`{"name":%q,"type":"RECEIVABLE","openingBalance":%q,"receivable":{%s}}`, name, opening, receivable)
}

func (f budgetFixture) createReceivable(user budgetUser, key, body string) ledger.Account {
	f.t.Helper()
	w := f.send("POST", user.path()+"/accounts", user.token, key, body)
	f.check(w, 201, "")
	account := decodeBudgetFixture[ledger.Account](f.t, w)
	if account.Type != "RECEIVABLE" || account.Class != ledger.ClassAsset ||
		w.Header().Get("Location") != user.path()+"/accounts/"+account.ID {
		f.t.Fatalf("unexpected receivable account: %+v", account)
	}
	return account
}

func (f budgetFixture) receivableInfo(user budgetUser, id string) ledger.Receivable {
	f.t.Helper()
	w := f.send("GET", user.path()+"/accounts/"+id+"/receivable", user.token, "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[ledger.Receivable](f.t, w)
}

func (f budgetFixture) receivableCollection(user budgetUser, id, key, body string) *httptest.ResponseRecorder {
	return f.send("POST", user.path()+"/accounts/"+id+"/receivable/collections", user.token, key, body)
}

func (f budgetFixture) receivableLending(user budgetUser, id, key, body string) *httptest.ResponseRecorder {
	return f.send("POST", user.path()+"/accounts/"+id+"/receivable/lendings", user.token, key, body)
}

func collectionBody(account, principal, interest, category, date, description string) string {
	body := fmt.Sprintf(`{"accountId":%q,"principal":%q,"interest":%q`, account, principal, interest)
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

func lendingBody(account, amount, date, description string) string {
	body := fmt.Sprintf(`{"accountId":%q,"amount":%q`, account, amount)
	if date != "" {
		body += fmt.Sprintf(`,"effectiveDate":%q`, date)
	}
	if description != "" {
		body += fmt.Sprintf(`,"description":%q`, description)
	}
	return body + "}"
}

func TestReceivablesLifecycleInvariantsAndBudget(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return now })
	a, b := f.register(), f.register()
	bank := f.account(a, "BANK", "500")
	incomeCategory := f.category(a, "INCOME", 0)
	expenseCategory := f.category(a, "EXPENSE", 0)
	foreignBank := f.account(b, "BANK", "500")
	foreignReceivable := f.createReceivable(b, "foreign-receivable",
		receivableBody("Ajeno", "0", "Deudor B", "50.00"))
	foreignCategory := f.category(b, "INCOME", 0)
	const date = "2026-12-17"

	// Create from an account: no opening, same-transaction TRANSFER, no income/expense.
	account := f.createReceivable(a, "receivable-main", receivableBody(
		"Me deben", "0", "  Juan Pe\u0301rez  ", "100.00",
		`"expectedDate":"2027-01-15"`, `"note":"  Préstamo  "`, fmt.Sprintf(`"sourceAccountId":%q`, bank),
	))
	receivableID := account.ID
	if account.Balance != "100.00" || account.OpeningBalanceEditable {
		t.Fatalf("unexpected created receivable account: %+v", account)
	}
	var lendingMovementID string
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT t.public_id::text FROM amuniva.financial_transactions AS t
		WHERE t.space_id = $1 AND t.kind = 'TRANSFER'
		  AND t.primary_account_id = $2 AND t.other_account_id = $3`, a.space, bank, receivableID).Scan(&lendingMovementID); err != nil {
		t.Fatal(err)
	}
	var systemPostings int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.journal_postings AS p
		JOIN amuniva.journal_entries AS j ON j.id = p.journal_entry_id
		JOIN amuniva.ledger_accounts AS la ON la.id = p.ledger_account_id
		WHERE j.id = (SELECT journal_entry_id FROM amuniva.financial_transactions WHERE public_id = $1)
		  AND la.system_key IN ('INCOME', 'EXPENSE')`, lendingMovementID).Scan(&systemPostings); err != nil {
		t.Fatal(err)
	}
	if systemPostings != 0 {
		t.Fatal("receivable lending touched INCOME or EXPENSE")
	}
	if got := f.receivableInfo(a, receivableID); got.Debtor != "Juan Pérez" || got.OriginalAmount != "100.00" ||
		got.ExpectedDate == nil || *got.ExpectedDate != "2027-01-15" ||
		got.Note == nil || *got.Note != "Préstamo" || got.PendingBalance != "100.00" ||
		got.CollectedPercentage != "0.00" || got.PrincipalCollected != "0.00" ||
		got.InterestCollected != "0.00" || got.ForgivenAmount != "0.00" ||
		got.Type != "RECEIVABLE" || got.Status != "ACTIVE" {
		t.Fatalf("unexpected receivable summary: %+v", got)
	}

	budget := f.create(a, "dec-receivable-budget", `{"period":"2026-12","totalLimit":"50"}`)
	f.check(f.send("PUT", a.path()+"/budgets/"+budget.ID+"/allocations/"+expenseCategory, a.token, "", `{"amount":"50"}`), 204, "")
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "0.00" {
		t.Fatalf("lending counted as spending: %+v", detail.Totals)
	}

	// Collection: principal is not income, interest is income with its category.
	collectResp := f.receivableCollection(a, receivableID, "collect-1",
		collectionBody(bank, "60.00", "10.00", incomeCategory, date, "Cobro parcial"))
	f.check(collectResp, 201, "")
	collection := decodeBudgetFixture[transactions.Movement](t, collectResp)
	if collection.Type != "RECEIVABLE_COLLECTION" || collection.AccountID != bank ||
		collection.CounterAccountID == nil || *collection.CounterAccountID != receivableID ||
		collection.CategoryID != nil || collection.Amount != "70.00" ||
		collection.ReceivableCollection == nil ||
		collection.ReceivableCollection.Principal != "60.00" ||
		collection.ReceivableCollection.Interest != "10.00" ||
		collection.ReceivableCollection.CategoryID == nil || *collection.ReceivableCollection.CategoryID != incomeCategory ||
		collectResp.Header().Get("Location") != a.path()+"/transactions/"+collection.ID {
		t.Fatalf("unexpected collection movement: %+v", collection)
	}
	var lines int
	var receivableCredit, incomeCredit, bankDebit, debitTotal, creditTotal int64
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*),
		       coalesce(sum(p.credit_minor) FILTER (WHERE fa.id = $2), 0)::bigint,
		       coalesce(sum(p.credit_minor) FILTER (WHERE la.system_key = 'INCOME'), 0)::bigint,
		       coalesce(sum(p.debit_minor) FILTER (WHERE fa2.id = $3), 0)::bigint,
		       coalesce(sum(p.debit_minor), 0)::bigint,
		       coalesce(sum(p.credit_minor), 0)::bigint
		FROM amuniva.financial_transactions AS t
		JOIN amuniva.journal_postings AS p ON p.journal_entry_id = t.journal_entry_id
		LEFT JOIN amuniva.financial_accounts AS fa ON fa.ledger_account_id = p.ledger_account_id AND fa.space_id = t.space_id
		LEFT JOIN amuniva.ledger_accounts AS la ON la.id = p.ledger_account_id AND la.space_id = t.space_id
		LEFT JOIN amuniva.financial_accounts AS fa2 ON fa2.ledger_account_id = p.ledger_account_id AND fa2.space_id = t.space_id
		WHERE t.public_id = $1`, collection.ID, receivableID, bank).Scan(
		&lines, &receivableCredit, &incomeCredit, &bankDebit, &debitTotal, &creditTotal); err != nil {
		t.Fatal(err)
	}
	if lines != 3 || receivableCredit != 6000 || incomeCredit != 1000 || bankDebit != 7000 ||
		debitTotal != 7000 || creditTotal != 7000 {
		t.Fatalf("collection ledger mismatch: lines=%d receivable=%d income=%d bank=%d totals=%d/%d",
			lines, receivableCredit, incomeCredit, bankDebit, debitTotal, creditTotal)
	}
	info := f.receivableInfo(a, receivableID)
	if info.PendingBalance != "40.00" || info.CollectedPercentage != "60.00" ||
		info.PrincipalCollected != "60.00" || info.InterestCollected != "10.00" || info.ForgivenAmount != "0.00" {
		t.Fatalf("unexpected summary after collection: %+v", info)
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "0.00" {
		t.Fatalf("collection counted as spending: %+v", detail.Totals)
	}
	categoryHistory := f.send("GET", a.path()+"/transactions?categoryId="+incomeCategory, a.token, "", "")
	f.check(categoryHistory, 200, "")
	incomeList := decodeBudgetFixture[struct{ Transactions []transactions.Movement }](t, categoryHistory)
	if !slices.ContainsFunc(incomeList.Transactions, func(m transactions.Movement) bool {
		return m.ID == collection.ID && m.Type == "RECEIVABLE_COLLECTION"
	}) {
		t.Fatalf("history category filter missed receivable collection: %+v", incomeList.Transactions)
	}
	typeHistory := f.send("GET", a.path()+"/transactions?type=RECEIVABLE_COLLECTION", a.token, "", "")
	f.check(typeHistory, 200, "")
	typeList := decodeBudgetFixture[struct{ Transactions []transactions.Movement }](t, typeHistory)
	if len(typeList.Transactions) != 1 || typeList.Transactions[0].ID != collection.ID {
		t.Fatalf("type filter missed receivable collection: %+v", typeList.Transactions)
	}

	// Condonation is an explicit EXPENSE from the receivable and counts in the budget.
	condoneResp := f.send("POST", a.path()+"/transactions", a.token, "condone-1",
		fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"categoryId":%q,"amount":"15.00","effectiveDate":%q,"description":"Condonado"}`,
			receivableID, expenseCategory, date))
	f.check(condoneResp, 201, "")
	condonation := decodeBudgetFixture[transactions.Movement](t, condoneResp)
	if condonation.Type != "EXPENSE" || condonation.AccountID != receivableID || condonation.CategoryID == nil ||
		*condonation.CategoryID != expenseCategory {
		t.Fatalf("unexpected condonation movement: %+v", condonation)
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "15.00" || detail.Allocations[0].Spent != "15.00" {
		t.Fatalf("condonation not in budget: %+v", detail)
	}
	info = f.receivableInfo(a, receivableID)
	if info.PendingBalance != "25.00" || info.CollectedPercentage != "75.00" ||
		info.PrincipalCollected != "60.00" || info.InterestCollected != "10.00" || info.ForgivenAmount != "15.00" {
		t.Fatalf("unexpected summary after condonation: %+v", info)
	}

	// Additional lending via dedicated endpoint: TRANSFER, no income/expense, no budget.
	lendResp := f.receivableLending(a, receivableID, "lend-more",
		lendingBody(bank, "20.00", date, "Préstamo adicional"))
	f.check(lendResp, 201, "")
	lending := decodeBudgetFixture[transactions.Movement](t, lendResp)
	if lending.Type != "TRANSFER" || lending.AccountID != bank || lending.CounterAccountID == nil ||
		*lending.CounterAccountID != receivableID || lending.Amount != "20.00" ||
		lending.Description == nil || *lending.Description != "Préstamo adicional" {
		t.Fatalf("unexpected receivable lending: %+v", lending)
	}
	if info = f.receivableInfo(a, receivableID); info.PendingBalance != "45.00" {
		t.Fatalf("lending did not increase pending balance: %+v", info)
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "15.00" {
		t.Fatalf("additional lending changed budget: %+v", detail.Totals)
	}

	// Reversing the collection restores principal, interest and summary.
	reverseResp := f.send("POST", a.path()+"/transactions/"+collection.ID+"/reversal", a.token, "reverse-collection", "")
	f.check(reverseResp, 201, "")
	reversal := decodeBudgetFixture[transactions.Movement](t, reverseResp)
	if reversal.Type != "REVERSAL" || reversal.ReversalOf == nil || *reversal.ReversalOf != collection.ID ||
		reversal.ReceivableCollection == nil || reversal.ReceivableCollection.Principal != "60.00" ||
		reversal.ReceivableCollection.Interest != "10.00" ||
		reversal.ReceivableCollection.CategoryID == nil || *reversal.ReceivableCollection.CategoryID != incomeCategory {
		t.Fatalf("unexpected collection reversal: %+v", reversal)
	}
	info = f.receivableInfo(a, receivableID)
	if info.PendingBalance != "105.00" || info.PrincipalCollected != "0.00" ||
		info.InterestCollected != "0.00" || info.ForgivenAmount != "15.00" {
		t.Fatalf("reversal did not restore receivable summary: %+v", info)
	}
	// Reversing the condonation restores the budget and pending balance.
	f.check(f.send("POST", a.path()+"/transactions/"+condonation.ID+"/reversal", a.token, "reverse-condonation", ""), 201, "")
	info = f.receivableInfo(a, receivableID)
	if info.PendingBalance != "120.00" || info.ForgivenAmount != "0.00" {
		t.Fatalf("condonation reversal did not restore summary: %+v", info)
	}
	if detail := f.detail(a, budget.ID); detail.Totals.Spent != "0.00" {
		t.Fatalf("condonation reversal did not restore budget: %+v", detail.Totals)
	}

	// PATCH metadata audits only effective changes; nullable fields clear.
	patchPath := a.path() + "/accounts/" + receivableID + "/receivable"
	f.check(f.send("PATCH", patchPath, a.token, "", `{"debtor":"  Juan Nuevo  "}`), 200, "")
	f.check(f.send("PATCH", patchPath, a.token, "", `{"debtor":"Juan Nuevo"}`), 200, "")
	f.check(f.send("PATCH", patchPath, a.token, "", `{"expectedDate":null,"note":null,"originalAmount":"150.00"}`), 200, "")
	var receivableAudits int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_id = $2 AND resource_type = 'FINANCIAL_ACCOUNT'
		  AND action = 'RECEIVABLE_DETAILS_UPDATED' AND actor_user_id = $3`, a.space, receivableID, a.user).Scan(&receivableAudits); err != nil {
		t.Fatal(err)
	}
	if receivableAudits != 2 {
		t.Fatalf("unexpected receivable update audit count %d", receivableAudits)
	}
	if info = f.receivableInfo(a, receivableID); info.Debtor != "Juan Nuevo" || info.OriginalAmount != "150.00" ||
		info.ExpectedDate != nil || info.Note != nil || info.PendingBalance != "120.00" ||
		info.CollectedPercentage != "20.00" {
		t.Fatalf("unexpected patched receivable: %+v", info)
	}
	f.check(f.send("PATCH", patchPath, a.token, "", `{"debtor":null}`), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", patchPath, a.token, "", `{}`), 400, "VALIDATION_FAILED")

	// Archived accounts reject new movements but remain readable.
	f.check(f.send("POST", a.path()+"/accounts/"+receivableID+"/archive", a.token, "", ""), 200, "")
	if info = f.receivableInfo(a, receivableID); info.Status != "ARCHIVED" || info.PendingBalance != "120.00" {
		t.Fatalf("archived receivable should stay readable: %+v", info)
	}
	f.check(f.receivableCollection(a, receivableID, "archived-collection",
		collectionBody(bank, "1", "0", "", date, "")), 400, "VALIDATION_FAILED")
	f.check(f.receivableLending(a, receivableID, "archived-lending",
		lendingBody(bank, "1", date, "")), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/accounts/"+receivableID+"/reactivate", a.token, "", ""), 200, "")

	// Cross-space access always returns 404.
	for _, route := range []struct {
		method, path, key, body string
	}{
		{"GET", "/accounts/" + receivableID + "/receivable", "", ""},
		{"PATCH", "/accounts/" + receivableID + "/receivable", "", `{"debtor":"Otro"}`},
		{"POST", "/accounts/" + receivableID + "/receivable/collections", "foreign-collect",
			collectionBody(foreignBank, "1", "0", "", date, "")},
		{"POST", "/accounts/" + receivableID + "/receivable/lendings", "foreign-lend",
			lendingBody(foreignBank, "1", date, "")},
	} {
		w := f.send(route.method, b.path()+route.path, b.token, route.key, route.body)
		f.check(w, 404, "NOT_FOUND")
	}
	f.check(f.receivableCollection(a, receivableID, "foreign-body-account",
		collectionBody(foreignBank, "1", "0", "", date, "")), 404, "NOT_FOUND")
	f.check(f.receivableCollection(a, receivableID, "foreign-body-category",
		collectionBody(bank, "0", "1", foreignCategory, date, "")), 404, "NOT_FOUND")
	f.check(f.receivableLending(a, receivableID, "foreign-body-lend",
		lendingBody(foreignBank, "1", date, "")), 404, "NOT_FOUND")
	f.check(f.receivableCollection(a, foreignReceivable.ID, "foreign-path-receivable",
		collectionBody(bank, "0", "1", "", date, "")), 404, "NOT_FOUND")
	f.check(f.receivableLending(a, foreignReceivable.ID, "foreign-path-lend",
		lendingBody(bank, "1", date, "")), 404, "NOT_FOUND")

	// Generic routes reject constructing a receivable collection directly.
	f.check(f.send("POST", a.path()+"/transactions", a.token, "generic-receivable-kind",
		fmt.Sprintf(`{"type":"RECEIVABLE_COLLECTION","accountId":%q,"counterAccountId":%q,"amount":"1","effectiveDate":%q}`,
			bank, receivableID, date)), 400, "VALIDATION_FAILED")
	// Generic INCOME into a receivable is rejected; generic EXPENSE (condonation) is accepted.
	f.check(f.send("POST", a.path()+"/transactions", a.token, "income-receivable",
		fmt.Sprintf(`{"type":"INCOME","accountId":%q,"amount":"1","effectiveDate":%q}`, receivableID, date)), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/transactions", a.token, "generic-transfer-receivable",
		fmt.Sprintf(`{"type":"TRANSFER","accountId":%q,"counterAccountId":%q,"amount":"1","effectiveDate":%q}`,
			bank, receivableID, date)), 201, "")
}

func TestReceivableCreationAndMovementValidation(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	a, b := f.register(), f.register()
	bank := f.account(a, "BANK", "100")
	cash := f.account(a, "CASH", "0")
	card := f.account(a, "CREDIT_CARD", "0")
	foreignBank := f.account(b, "BANK", "100")
	foreignCategory := f.category(b, "INCOME", 0)
	incomeCategory := f.category(a, "INCOME", 0)
	expenseCategory := f.category(a, "EXPENSE", 0)
	archivedCategory := f.category(a, "INCOME", 1)
	f.exec("UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1", archivedCategory)
	const date = "2026-12-17"
	valid := f.createReceivable(a, "valid-receivable", receivableBody("Cuenta", "50.00", "Deudor", "100.00"))
	if valid.Balance != "50.00" {
		t.Fatalf("opening receivable balance = %s", valid.Balance)
	}
	if info := f.receivableInfo(a, valid.ID); info.PendingBalance != "50.00" || info.CollectedPercentage != "50.00" {
		t.Fatalf("unexpected opening summary: %+v", info)
	}
	other := f.createReceivable(a, "other-receivable", receivableBody("Otra", "100.00", "Deudor 2", "100.00"))

	invalidCreate := []struct {
		name string
		body string
		code int
	}{
		{"missing receivable", `{"name":"X","type":"RECEIVABLE","openingBalance":"0"}`, 400},
		{"receivable on bank", `{"name":"X","type":"BANK","openingBalance":"0","receivable":{"debtor":"A","originalAmount":"1"}}`, 400},
		{"card on receivable", `{"name":"X","type":"RECEIVABLE","openingBalance":"0","creditCard":{"color":"green"},"receivable":{"debtor":"A","originalAmount":"1"}}`, 400},
		{"loan on receivable", `{"name":"X","type":"RECEIVABLE","openingBalance":"0","loan":{"creditor":"A","originalAmount":"1"},"receivable":{"debtor":"A","originalAmount":"1"}}`, 400},
		{"missing debtor", `{"name":"X","type":"RECEIVABLE","openingBalance":"0","receivable":{"originalAmount":"1"}}`, 400},
		{"blank debtor", receivableBody("X", "0", "   ", "1"), 400},
		{"large debtor", receivableBody("X", "0", strings.Repeat("á", 121), "1"), 400},
		{"zero original", receivableBody("X", "0", "A", "0"), 400},
		{"overflow original", receivableBody("X", "0", "A", "1000000000000.01"), 400},
		{"invalid expected date", receivableBody("X", "0", "A", "1", `"expectedDate":"2026-02-30"`), 400},
		{"blank note", receivableBody("X", "0", "A", "1", `"note":"   "`), 400},
		{"large note", receivableBody("X", "0", "A", "1", fmt.Sprintf(`"note":%q`, strings.Repeat("á", 501))), 400},
		{"opening greater than original", receivableBody("X", "101", "A", "100"), 400},
		{"source with opening", receivableBody("X", "1", "A", "100", fmt.Sprintf(`"sourceAccountId":%q`, bank)), 400},
		{"malformed source", receivableBody("X", "0", "A", "100", `"sourceAccountId":"bad"`), 400},
		{"foreign source", receivableBody("X", "0", "A", "100", fmt.Sprintf(`"sourceAccountId":%q`, foreignBank)), 404},
		{"source receivable", receivableBody("X", "0", "A", "100", fmt.Sprintf(`"sourceAccountId":%q`, other.ID)), 400},
		{"source liability", receivableBody("X", "0", "A", "100", fmt.Sprintf(`"sourceAccountId":%q`, card)), 400},
		{"unknown receivable field", receivableBody("X", "0", "A", "100", `"extra":1`), 400},
	}
	for i, tc := range invalidCreate {
		if i%10 == 0 {
			clock = clock.Add(time.Minute)
		}
		t.Run(tc.name, func(t *testing.T) {
			code := "VALIDATION_FAILED"
			if tc.code == 404 {
				code = "NOT_FOUND"
			}
			f.check(f.send("POST", a.path()+"/accounts", a.token, fmt.Sprintf("invalid-receivable-%d", i), tc.body), tc.code, code)
		})
	}

	// Insufficient cash source rolls back the account creation.
	beforeAccounts := accountCount(t, f, a)
	f.check(f.send("POST", a.path()+"/accounts", a.token, "insufficient-cash-receivable",
		receivableBody("Sin fondos", "0", "A", "10.00", fmt.Sprintf(`"sourceAccountId":%q`, cash))), 422, "INSUFFICIENT_CASH")
	if after := accountCount(t, f, a); after != beforeAccounts {
		t.Fatalf("failed receivable creation left accounts behind: %d -> %d", beforeAccounts, after)
	}
	// Archived source rolls back too.
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/archive", a.token, "", ""), 200, "")
	f.check(f.send("POST", a.path()+"/accounts", a.token, "archived-source-receivable",
		receivableBody("Archivada", "0", "A", "10.00", fmt.Sprintf(`"sourceAccountId":%q`, bank))), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/reactivate", a.token, "", ""), 200, "")
	if after := accountCount(t, f, a); after != beforeAccounts {
		t.Fatalf("archived-source creation left accounts behind: %d -> %d", beforeAccounts, after)
	}

	// Collection and lending validation.
	receivablePath := "/accounts/" + valid.ID + "/receivable"
	clock = clock.Add(time.Minute)
	for i, tc := range []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"zero total", receivablePath + "/collections", collectionBody(bank, "0", "0", "", date, ""), 400, "VALIDATION_FAILED"},
		{"negative principal", receivablePath + "/collections", collectionBody(bank, "-1", "0", "", date, ""), 400, "VALIDATION_FAILED"},
		{"scale overflow", receivablePath + "/collections", collectionBody(bank, "1.001", "0", "", date, ""), 400, "VALIDATION_FAILED"},
		{"overflow total", receivablePath + "/collections", collectionBody(bank, "1000000000000.00", "0.01", "", date, ""), 400, "VALIDATION_FAILED"},
		{"future date", receivablePath + "/collections", collectionBody(bank, "1", "0", "", "2026-12-18", ""), 400, "VALIDATION_FAILED"},
		{"invalid date", receivablePath + "/collections", collectionBody(bank, "1", "0", "", "2026-02-30", ""), 400, "VALIDATION_FAILED"},
		{"blank description", receivablePath + "/collections", collectionBody(bank, "1", "0", "", date, "   "), 400, "VALIDATION_FAILED"},
		{"overpayment", receivablePath + "/collections", collectionBody(bank, "50.01", "0", "", date, ""), 422, "RECEIVABLE_OVERPAYMENT"},
		{"expense category", receivablePath + "/collections", collectionBody(bank, "0", "1", expenseCategory, date, ""), 400, "VALIDATION_FAILED"},
		{"archived category", receivablePath + "/collections", collectionBody(bank, "0", "1", archivedCategory, date, ""), 400, "VALIDATION_FAILED"},
		{"foreign category", receivablePath + "/collections", collectionBody(bank, "0", "1", foreignCategory, date, ""), 404, "NOT_FOUND"},
		{"foreign account", receivablePath + "/collections", collectionBody(foreignBank, "0", "1", "", date, ""), 404, "NOT_FOUND"},
		{"receivable asset", receivablePath + "/collections", collectionBody(other.ID, "0", "1", "", date, ""), 400, "VALIDATION_FAILED"},
		{"same asset", receivablePath + "/collections", collectionBody(valid.ID, "0", "1", "", date, ""), 400, "VALIDATION_FAILED"},
		{"liability asset", receivablePath + "/collections", collectionBody(card, "0", "1", "", date, ""), 400, "VALIDATION_FAILED"},
		{"wrong path type", "/accounts/" + bank + "/receivable/collections", collectionBody(bank, "0", "1", "", date, ""), 400, "VALIDATION_FAILED"},
		{"zero lending", receivablePath + "/lendings", lendingBody(bank, "0", date, ""), 400, "VALIDATION_FAILED"},
		{"negative lending", receivablePath + "/lendings", lendingBody(bank, "-1", date, ""), 400, "VALIDATION_FAILED"},
		{"overflow lending", receivablePath + "/lendings", lendingBody(bank, "1000000000000.01", date, ""), 400, "VALIDATION_FAILED"},
		{"future lending", receivablePath + "/lendings", lendingBody(bank, "1", "2026-12-18", ""), 400, "VALIDATION_FAILED"},
		{"foreign lending", receivablePath + "/lendings", lendingBody(foreignBank, "1", date, ""), 404, "NOT_FOUND"},
		{"receivable lending source", receivablePath + "/lendings", lendingBody(other.ID, "1", date, ""), 400, "VALIDATION_FAILED"},
		{"wrong lending path", "/accounts/" + bank + "/receivable/lendings", lendingBody(bank, "1", date, ""), 400, "VALIDATION_FAILED"},
	} {
		if i%10 == 0 {
			clock = clock.Add(time.Minute)
		}
		t.Run(tc.name, func(t *testing.T) {
			f.check(f.send("POST", a.path()+tc.path, a.token, fmt.Sprintf("invalid-receivable-move-%d", i), tc.body), tc.status, tc.code)
		})
	}
	clock = clock.Add(time.Minute)

	// Archived asset and archived receivable.
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/archive", a.token, "", ""), 200, "")
	f.check(f.receivableCollection(a, valid.ID, "archived-asset-collect",
		collectionBody(bank, "0", "1", "", date, "")), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/reactivate", a.token, "", ""), 200, "")
	f.check(f.send("POST", a.path()+"/accounts/"+valid.ID+"/archive", a.token, "", ""), 200, "")
	f.check(f.receivableCollection(a, valid.ID, "archived-receivable-collect",
		collectionBody(bank, "0", "1", "", date, "")), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", a.path()+"/accounts/"+valid.ID+"/reactivate", a.token, "", ""), 200, "")
	f.check(f.send("GET", a.path()+"/accounts/00000000-0000-0000-0000-000000000000/receivable", a.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", a.path()+"/accounts/not-a-uuid/receivable", a.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("PATCH", a.path()+"/accounts/"+bank+"/receivable", a.token, "", `{"debtor":"X"}`), 404, "NOT_FOUND")
	f.check(f.send("GET", a.path()+"/accounts/"+bank+"/receivable", a.token, "", ""), 404, "NOT_FOUND")

	// Idempotency: normalized replay succeeds, different payload conflicts.
	collect := collectionBody(bank, "5.00", "1.00", incomeCategory, date, "")
	first := f.receivableCollection(a, valid.ID, "idem-collection", collect)
	f.check(first, 201, "")
	firstMovement := decodeBudgetFixture[transactions.Movement](t, first)
	replay := f.receivableCollection(a, valid.ID, "idem-collection",
		collectionBody(bank, "05.0", "1", incomeCategory, date, ""))
	f.check(replay, 201, "")
	if replay.Body.String() != first.Body.String() || replay.Header().Get("Location") != first.Header().Get("Location") {
		t.Fatal("collection replay changed response")
	}
	f.check(f.receivableCollection(a, valid.ID, "idem-collection",
		collectionBody(bank, "6.00", "1.00", incomeCategory, date, "")), 409, "IDEMPOTENCY_KEY_REUSED")
	var movementCount int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.financial_transactions
		WHERE space_id = $1 AND kind = 'RECEIVABLE_COLLECTION' AND public_id = $2`, a.space, firstMovement.ID).Scan(&movementCount); err != nil || movementCount != 1 {
		t.Fatalf("idempotent collection count = %d, %v", movementCount, err)
	}
	lendFirst := f.receivableLending(a, valid.ID, "idem-lending", lendingBody(bank, "2.00", "", ""))
	f.check(lendFirst, 201, "")
	firstLending := decodeBudgetFixture[transactions.Movement](t, lendFirst)
	lendReplay := f.receivableLending(a, valid.ID, "idem-lending", lendingBody(bank, "02", date, ""))
	// An omitted date and an explicit date have different hashes.
	f.check(lendReplay, 409, "IDEMPOTENCY_KEY_REUSED")
	lendReplay = f.receivableLending(a, valid.ID, "idem-lending", lendingBody(bank, "02", "", ""))
	f.check(lendReplay, 201, "")
	if lendReplay.Body.String() != lendFirst.Body.String() {
		t.Fatal("lending replay changed response")
	}
	f.check(f.receivableLending(a, valid.ID, "idem-lending", lendingBody(bank, "3", "", "")), 409, "IDEMPOTENCY_KEY_REUSED")
	if firstLending.ID == "" {
		t.Fatal("missing lending id")
	}
}

func accountCount(t *testing.T, f budgetFixture, user budgetUser) int {
	t.Helper()
	var count int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.financial_accounts WHERE space_id = $1`, user.space).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func receivableMinor(t *testing.T, f budgetFixture, accountID string) int64 {
	t.Helper()
	var minor int64
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT b.debit_total_minor - b.credit_total_minor
		FROM amuniva.financial_accounts AS a
		JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = a.ledger_account_id
		WHERE a.id = $1`, accountID).Scan(&minor); err != nil {
		t.Fatal(err)
	}
	return minor
}

func TestReceivableConcurrency(t *testing.T) {
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	user := base.register()
	bank := base.account(user, "BANK", "1000")
	incomeCategory := base.category(user, "INCOME", 0)
	receivable := base.createReceivable(user, "race-receivable",
		receivableBody("Carrera", "1000.00", "Deudor", "2000.00"))
	accountPath := user.path() + "/accounts/" + receivable.ID
	collect := func(key, principal string) *httptest.ResponseRecorder {
		return base.receivableCollection(user, receivable.ID, key,
			collectionBody(bank, principal, "0", incomeCategory, "2026-12-17", ""))
	}
	checkRaceResult := func(w *httptest.ResponseRecorder, allowTransient bool) bool {
		t.Helper()
		if w.Code == 201 {
			decodeBudgetFixture[transactions.Movement](t, w)
			return false
		}
		if allowTransient && w.Code == 503 && strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`) &&
			w.Header().Get("Retry-After") == "1" {
			return true
		}
		t.Fatalf("unexpected concurrent response %d: %s", w.Code, w.Body)
		return false
	}
	const iterations = 50
	for i := range iterations {
		clock = clock.Add(time.Minute)
		prior := collect(fmt.Sprintf("prior-%d", i), "1.00")
		base.check(prior, 201, "")
		priorMovement := decodeBudgetFixture[transactions.Movement](t, prior)

		// Collection concurrent with reversal.
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		go func() { <-start; results <- collect(fmt.Sprintf("race-rev-collect-%d", i), "1.00") }()
		go func() {
			<-start
			results <- base.send("POST", user.path()+"/transactions/"+priorMovement.ID+"/reversal",
				user.token, fmt.Sprintf("race-reverse-%d", i), "")
		}()
		close(start)
		first, second := <-results, <-results
		checkRaceResult(first, true)
		checkRaceResult(second, true)

		// Two concurrent collections on the same receivable.
		start = make(chan struct{})
		results = make(chan *httptest.ResponseRecorder, 2)
		go func() { <-start; results <- collect(fmt.Sprintf("race-collect-a-%d", i), "1.00") }()
		go func() { <-start; results <- collect(fmt.Sprintf("race-collect-b-%d", i), "1.00") }()
		close(start)
		for range 2 {
			base.check(<-results, 201, "")
		}

		// Collection concurrent with a balance adjustment on the receivable.
		var currentMinor int64
		if err := base.runtime.QueryRow(t.Context(), `
			SELECT b.debit_total_minor - b.credit_total_minor
			FROM amuniva.financial_accounts AS a
			JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = a.ledger_account_id
			WHERE a.id = $1`, receivable.ID).Scan(&currentMinor); err != nil {
			t.Fatal(err)
		}
		targetMinor := currentMinor + 100
		adjustBody := fmt.Sprintf(`{"actualBalance":%q,"effectiveDate":"2026-12-17"}`, formatMinorAmount(targetMinor))
		start = make(chan struct{})
		results = make(chan *httptest.ResponseRecorder, 2)
		go func() { <-start; results <- collect(fmt.Sprintf("race-adjust-collect-%d", i), "1.00") }()
		go func() {
			<-start
			results <- base.send("POST", accountPath+"/balance-adjustment",
				user.token, fmt.Sprintf("race-adjust-%d", i), adjustBody)
		}()
		close(start)
		adjustSucceeded, collectSucceeded := false, false
		for range 2 {
			w := <-results
			if w.Code == 201 {
				item := decodeBudgetFixture[transactions.Movement](t, w)
				switch item.Type {
				case "ADJUSTMENT":
					adjustSucceeded = true
				case "RECEIVABLE_COLLECTION":
					collectSucceeded = true
				default:
					t.Fatalf("unexpected movement type in race: %s", item.Type)
				}
				continue
			}
			if w.Code == 503 && strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`) {
				continue
			}
			t.Fatalf("iteration %d (current=%d target=%d, adjust=%t collect=%t): unexpected adjustment race response %d: %s",
				i, currentMinor, targetMinor, adjustSucceeded, collectSucceeded, w.Code, w.Body)
		}
		if !adjustSucceeded && !collectSucceeded {
			t.Fatalf("iteration %d: both concurrent operations failed", i)
		}
		if pending := receivableMinor(t, base, receivable.ID); pending < 0 {
			t.Fatalf("iteration %d: receivable balance went negative: %d", i, pending)
		}
	}

	// Concurrent overpayment: only one collection can consume the pending balance.
	clock = clock.Add(time.Minute)
	limit := base.createReceivable(user, "race-overpay",
		receivableBody("Límite", "100.00", "Deudor", "100.00"))
	for i := range 20 {
		clock = clock.Add(time.Minute)
		// Restore pending to 100.00 from the bank before the race.
		current := receivableMinor(t, base, limit.ID)
		if current < 10000 {
			base.check(base.receivableLending(user, limit.ID, fmt.Sprintf("topup-%d", i),
				lendingBody(bank, formatMinorAmount(10000-current), "2026-12-17", "")), 201, "")
		}
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		collectLimit := func(key string) *httptest.ResponseRecorder {
			return base.receivableCollection(user, limit.ID, key,
				collectionBody(bank, "60.00", "0", "", "2026-12-17", ""))
		}
		go func() { <-start; results <- collectLimit(fmt.Sprintf("overpay-a-%d", i)) }()
		go func() { <-start; results <- collectLimit(fmt.Sprintf("overpay-b-%d", i)) }()
		close(start)
		successes := 0
		for range 2 {
			w := <-results
			switch {
			case w.Code == 201:
				successes++
			case w.Code == 422 && strings.Contains(w.Body.String(), `"code":"RECEIVABLE_OVERPAYMENT"`):
			case w.Code == 503 && strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`):
			default:
				t.Fatalf("unexpected overpayment race response %d: %s", w.Code, w.Body)
			}
		}
		if successes > 1 {
			t.Fatalf("iteration %d: %d concurrent overpaying collections succeeded", i, successes)
		}
		if pending := receivableMinor(t, base, limit.ID); pending < 0 {
			t.Fatalf("iteration %d: receivable balance went negative: %d", i, pending)
		}
	}

	// Verify ledger invariants after all races.
	var mismatches, unbalanced, negative int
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
		        ) AS bad),
		        (SELECT count(*) FROM amuniva.financial_accounts AS f
		         JOIN amuniva.ledger_account_balances AS b ON b.ledger_account_id = f.ledger_account_id
		         WHERE f.space_id = $1 AND f.kind IN ('CASH', 'RECEIVABLE')
		           AND b.debit_total_minor < b.credit_total_minor)`, user.space).Scan(&mismatches, &unbalanced, &negative); err != nil {
		t.Fatal(err)
	}
	if mismatches != 0 || unbalanced != 0 || negative != 0 {
		t.Fatalf("ledger invariant failed after races: mismatches=%d unbalanced=%d negative=%d", mismatches, unbalanced, negative)
	}
}

func TestReceivableBalanceFloorErrorCodes(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return now })
	a := f.register()
	bank := f.account(a, "BANK", "100")
	cash := f.account(a, "CASH", "10")
	expenseCategory := f.category(a, "EXPENSE", 0)
	const date = "2026-12-17"
	receivable := f.createReceivable(a, "floor-receivable", receivableBody(
		"Piso cero", "0", "Deudor", "100.00",
	))

	lendResp := f.receivableLending(a, receivable.ID, "floor-lend",
		lendingBody(bank, "100.00", date, ""))
	f.check(lendResp, 201, "")
	lending := decodeBudgetFixture[transactions.Movement](t, lendResp)
	f.check(f.receivableCollection(a, receivable.ID, "floor-collect",
		collectionBody(bank, "100.00", "0", "", date, "")), 201, "")
	if pending := receivableMinor(t, f, receivable.ID); pending != 0 {
		t.Fatalf("pending after full collection = %d", pending)
	}

	// Reversing an already collected lending would leave the receivable negative.
	f.check(f.send("POST", a.path()+"/transactions/"+lending.ID+"/reversal",
		a.token, "floor-reverse-lending", ""), 422, "RECEIVABLE_OVERPAYMENT")
	var reversals int
	if err := f.runtime.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.financial_transactions
		WHERE space_id = $1 AND reversal_of_transaction_id = (
			SELECT id FROM amuniva.financial_transactions WHERE public_id = $2
		)`, a.space, lending.ID).Scan(&reversals); err != nil || reversals != 0 {
		t.Fatalf("failed reversal persisted rows=%d, err=%v", reversals, err)
	}

	// Condoning more than the pending balance uses the receivable floor code too.
	f.check(f.send("POST", a.path()+"/transactions", a.token, "floor-condone",
		fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"categoryId":%q,"amount":"1.00","effectiveDate":%q}`,
			receivable.ID, expenseCategory, date)), 422, "RECEIVABLE_OVERPAYMENT")

	// Balance adjustment cannot leave a receivable below zero.
	f.check(f.send("POST", a.path()+"/accounts/"+receivable.ID+"/balance-adjustment",
		a.token, "floor-adjust",
		fmt.Sprintf(`{"actualBalance":"-1.00","effectiveDate":%q}`, date)), 422, "RECEIVABLE_OVERPAYMENT")

	// Cash keeps its own code.
	f.check(f.send("POST", a.path()+"/transactions", a.token, "floor-cash",
		fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"amount":"20.00","effectiveDate":%q}`,
			cash, date)), 422, "INSUFFICIENT_CASH")
	if pending := receivableMinor(t, f, receivable.ID); pending != 0 {
		t.Fatalf("failed floor operations changed pending balance: %d", pending)
	}
}

func TestReceivableSummaryForFreshOpening(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return now })
	a := f.register()
	account := f.createReceivable(a, "only-opening", receivableBody("Ya me debían", "40.00", "Deudor", "100.00"))
	w := f.send("GET", a.path()+"/accounts/"+account.ID+"/receivable", a.token, "", "")
	f.check(w, 200, "")
	if !strings.Contains(w.Body.String(), `"collectedPercentage":"60.00"`) ||
		!strings.Contains(w.Body.String(), `"pendingBalance":"40.00"`) {
		t.Fatalf("unexpected fresh opening summary: %s", w.Body)
	}
	f.check(f.send("POST", a.path()+"/accounts", a.token, "opening-zero",
		receivableBody("Cero", "0", "Deudor", "30.00")), 201, "")
}
