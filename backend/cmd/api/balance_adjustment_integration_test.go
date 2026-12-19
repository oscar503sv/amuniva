//go:build integration

package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestBalanceAdjustment(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	bank := f.account(a, "BANK", "100")
	cash := f.account(a, "CASH", "20")
	card := f.account(a, "CREDIT_CARD", "30")
	unused := f.account(a, "OTHER_ASSET", "0")
	const date = "2026-11-30"
	food := f.category(a, "EXPENSE", 0)
	f.movement(a, "bank-income", "INCOME", bank, "", "", "10", date)
	f.movement(a, "cash-spend", "EXPENSE", cash, "", food, "5", date)
	f.movement(a, "credit-purchase", "EXPENSE", card, "", food, "10", date)
	period := f.create(a, "monthly-budget", `{"period":"2026-11"}`)
	path := func(user budgetUser, account string) string {
		return user.path() + "/accounts/" + account + "/balance-adjustment"
	}
	adjust := func(account, key, target string) *httptest.ResponseRecorder {
		return f.send("POST", path(a, account), a.token, key, fmt.Sprintf(`{"actualBalance":%q}`, target))
	}
	balance := func(account string) string {
		t.Helper()
		tree := f.send("GET", a.path()+"/accounts/"+account, a.token, "", "")
		f.check(tree, 200, "")
		return decodeBudgetFixture[ledger.Account](t, tree).Balance
	}
	expectBalance := func(account, expected string) {
		t.Helper()
		if got := balance(account); got != expected {
			t.Fatalf("balance %s: want %s, got %s", account, expected, got)
		}
	}
	snapshot := func() string {
		t.Helper()
		var value string
		err := f.runtime.QueryRow(t.Context(), `
			SELECT jsonb_build_array(
				(SELECT count(*) FROM amuniva.journal_entries WHERE space_id = $1),
				(SELECT count(*) FROM amuniva.journal_postings WHERE space_id = $1),
				(SELECT count(*) FROM amuniva.ledger_accounts WHERE space_id = $1),
				(SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1),
				(SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1),
				(SELECT count(*) FROM amuniva.idempotency_records WHERE actor_user_id = $2)
			)::text`, a.space, a.user).Scan(&value)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	before := snapshot()
	f.check(adjust(bank, "same", "110"), 409, "BALANCE_UNCHANGED")
	f.check(adjust(cash, "negative", "-0.01"), 422, "INSUFFICIENT_CASH")
	f.check(adjust(unused, "opening", "1"), 409, "BALANCE_ADJUSTMENT_UNAVAILABLE")
	f.check(adjust(bank, "beyond-bigint", "92233720368547758.08"), 400, "VALIDATION_FAILED")
	f.check(adjust(bank, "delta-overflow", "-92233720368547758.08"), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", path(a, bank), a.token, "", `{"actualBalance":"1"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", path(a, bank), a.token, "future", `{"actualBalance":"1","effectiveDate":"2026-12-01"}`), 400, "VALIDATION_FAILED")
	for _, body := range []string{`{}`, `{"actualBalance":12}`, `{"actualBalance":"1","note":null}`, `{"actualBalance":"1","unknown":""}`} {
		f.check(f.send("POST", path(a, bank), a.token, "invalid", body), 400, "VALIDATION_FAILED")
	}
	f.check(f.send("POST", a.path()+"/transactions", a.token, "generic-adjustment",
		fmt.Sprintf(`{"type":"ADJUSTMENT","accountId":%q,"amount":"1","effectiveDate":%q}`, bank, date)), 400, "VALIDATION_FAILED")
	if snapshot() != before {
		t.Fatal("rejected adjustments changed persisted state")
	}

	var household string
	err := f.owner.QueryRow(t.Context(), `
		INSERT INTO amuniva.spaces (kind, currency_code, name) VALUES ('HOUSEHOLD', 'USD', 'Adjustment household') RETURNING id::text
	`).Scan(&household)
	if err != nil {
		t.Fatal(err)
	}
	f.exec("INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", household, a.user)
	f.exec(`INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role, status)
		VALUES ($1,'HOUSEHOLD',$2,'ADMIN','ACTIVE')`, household, a.user)
	for _, denial := range []struct{ url, token string }{
		{path(a, bank), b.token},
		{path(b, bank), b.token},
		{path(b, bank), a.token},
		{path(budgetUser{space: household}, bank), a.token},
	} {
		f.check(f.send("POST", denial.url, denial.token, "denied", `{"actualBalance":"125"}`), 404, "NOT_FOUND")
	}
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/archive", a.token, "", ""), 200, "")
	f.check(adjust(bank, "archived", "125"), 409, "ACCOUNT_ARCHIVED")
	f.check(f.send("POST", a.path()+"/accounts/"+bank+"/reactivate", a.token, "", ""), 200, "")

	payload := `{"actualBalance":"125","note":"  Bank reconciliation  "}`
	w := f.send("POST", path(a, bank), a.token, "adjust-bank", payload)
	f.check(w, 201, "")
	bankAdjustment := decodeBudgetFixture[transactions.Movement](t, w)
	if bankAdjustment.Type != "ADJUSTMENT" || bankAdjustment.Amount != "15.00" ||
		bankAdjustment.EffectiveDate != date || bankAdjustment.AccountID != bank ||
		bankAdjustment.CounterAccountID != nil || bankAdjustment.CategoryID != nil ||
		bankAdjustment.Description == nil || *bankAdjustment.Description != "Bank reconciliation" ||
		w.Header().Get("Location") != a.path()+"/transactions/"+bankAdjustment.ID {
		t.Fatalf("unexpected adjustment: %+v", bankAdjustment)
	}
	same := f.send("POST", path(a, bank), a.token, "adjust-bank", `{"actualBalance":"0125.0","note":"Bank reconciliation"}`)
	f.check(same, 201, "")
	if same.Body.String() != w.Body.String() {
		t.Fatal("replay returned a different movement")
	}
	f.check(adjust(bank, "adjust-bank", "126"), 409, "IDEMPOTENCY_KEY_REUSED")
	expectBalance(bank, "125.00")

	for _, tc := range []struct{ target, want, debit, credit string }{
		{"55", "55.00", "0", "1500"},
		{"-2", "-2.00", "5700", "0"},
	} {
		result := adjust(card, "card-to-"+tc.target, tc.target)
		f.check(result, 201, "")
		id := decodeBudgetFixture[transactions.Movement](t, result).ID
		var debit, credit string
		err := f.runtime.QueryRow(t.Context(), `
			SELECT p.debit_minor::text, p.credit_minor::text FROM amuniva.journal_postings p
			JOIN amuniva.financial_transactions t ON t.journal_entry_id = p.journal_entry_id
			JOIN amuniva.financial_accounts f ON f.id = t.primary_account_id AND f.ledger_account_id = p.ledger_account_id
			WHERE t.public_id = $1`, id).Scan(&debit, &credit)
		if err != nil || debit != tc.debit || credit != tc.credit {
			t.Fatalf("card adjustment postings: debit %s, credit %s (%v)", debit, credit, err)
		}
		expectBalance(card, tc.want)
	}

	var valid bool
	err = f.runtime.QueryRow(t.Context(), `
		SELECT
		  (SELECT count(*) = 1 FROM amuniva.ledger_accounts
		   WHERE space_id = $2 AND system_key = 'BALANCE_ADJUSTMENT' AND class = 'EQUITY')
		  AND (SELECT count(*) = 1 FROM amuniva.audit_events
		       WHERE resource_id = $1 AND space_id = $2 AND actor_user_id = $3
		         AND action = 'FINANCIAL_TRANSACTION_BALANCE_ADJUSTED'
		         AND resource_type = 'FINANCIAL_TRANSACTION' AND request_id = 'budget-fixture'
		         AND previous_opening_balance_minor IS NULL AND new_opening_balance_minor IS NULL)
		  AND (SELECT count(*) = 2 AND sum(p.debit_minor) = sum(p.credit_minor)
		         AND sum(p.debit_minor) = 1500 AND bool_and(j.kind = 'ADJUSTMENT')
		       FROM amuniva.journal_postings p
		       JOIN amuniva.financial_transactions ft ON ft.journal_entry_id = p.journal_entry_id
		       JOIN amuniva.journal_entries j ON j.id = p.journal_entry_id
		       WHERE ft.public_id = $1)`, bankAdjustment.ID, a.space, a.user).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("adjustment invariant or audit failed: %v", err)
	}
	_, err = f.owner.Exec(t.Context(), `
		UPDATE amuniva.journal_postings SET debit_minor = debit_minor
		WHERE journal_entry_id = (SELECT journal_entry_id FROM amuniva.financial_transactions WHERE public_id = $1)`, bankAdjustment.ID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "AM002" {
		t.Fatalf("confirmed posting was not protected: %v", err)
	}

	reversal := f.send("POST", w.Header().Get("Location")+"/reversal", a.token, "reverse-adjustment", "")
	f.check(reversal, 201, "")
	reversed := decodeBudgetFixture[transactions.Movement](t, reversal)
	if reversed.ReversalOf == nil || *reversed.ReversalOf != bankAdjustment.ID {
		t.Fatal("reversal did not link to adjustment")
	}
	expectBalance(bank, "110.00")
	replay := f.send("POST", path(a, bank), a.token, "adjust-bank", payload)
	f.check(replay, 201, "")
	if replay.Body.String() != w.Body.String() {
		t.Fatal("replay after reversal changed the original response")
	}
	if got := f.detail(a, period.ID).Totals.Spent; got != "15.00" {
		t.Fatalf("adjustments changed monthly budget spend: %s", got)
	}
	history := f.send("GET", a.path()+"/transactions?type=INCOME,EXPENSE", a.token, "", "")
	f.check(history, 200, "")
	totals := decodeBudgetFixture[struct{ Transactions []transactions.Movement }](t, history)
	if len(totals.Transactions) != 3 {
		t.Fatalf("income/expense query included other kinds: %v", totals.Transactions)
	}

	const parallel = 10
	results := make(chan *httptest.ResponseRecorder, parallel)
	start := make(chan struct{})
	targets := make([]string, 0, parallel)
	for i := range parallel {
		target := fmt.Sprintf("%d.00", 200+i)
		targets = append(targets, target)
		go func() {
			<-start
			results <- adjust(bank, "parallel-"+target, target)
		}()
	}
	close(start)
	for range parallel {
		f.check(<-results, 201, "")
	}
	if final := balance(bank); !slices.Contains(targets, final) {
		t.Fatalf("parallel requests produced unexpected balance %s", final)
	}
	var reconciled bool
	err = f.runtime.QueryRow(t.Context(), `
		WITH adjusted AS (
			SELECT p.debit_minor - p.credit_minor AS delta, row_number() OVER (ORDER BY ft.id) AS n
			FROM amuniva.financial_transactions ft
			JOIN amuniva.financial_accounts f ON f.id = ft.primary_account_id
			JOIN amuniva.journal_postings p ON p.journal_entry_id = ft.journal_entry_id AND p.ledger_account_id = f.ledger_account_id
			WHERE f.id = $1 AND ft.kind = 'ADJUSTMENT' AND ft.public_id <> $2
		), running AS (
			SELECT 11000 + sum(delta) OVER (ORDER BY n) AS actual FROM adjusted
		)
		SELECT count(*) = $3 AND count(DISTINCT actual) = $3
			AND bool_and(actual BETWEEN 20000 AND 20900 AND mod(actual, 100) = 0)
		FROM running`, bank, bankAdjustment.ID, parallel).Scan(&reconciled)
	if err != nil || !reconciled {
		t.Fatalf("parallel adjustments did not reach each target exactly once: %v", err)
	}
}

func TestBalanceAdjustmentRateLimit(t *testing.T) {
	f := newBudgetFixture(t)
	a := f.register()
	account := f.account(a, "BANK", "0") // First request in the shared ledger bucket.
	p := a.path() + "/accounts/" + account + "/balance-adjustment"
	for range 59 {
		f.check(f.send("POST", p, a.token, "rate", "malformed"), 400, "VALIDATION_FAILED")
	}
	rejected := f.send("POST", p, a.token, "rate", "malformed")
	f.check(rejected, 429, "RATE_LIMITED")
	if strings.TrimSpace(rejected.Header().Get("Retry-After")) == "" {
		t.Fatal("missing Retry-After")
	}
}
