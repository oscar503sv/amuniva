//go:build integration

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestFinancialTransactions(t *testing.T) {
	const origin = "https://amuniva.example.test"
	const missingID = "00000000-0000-0000-0000-000000000000"
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	migrator := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	cfg := config.API{MaxBodyBytes: 1 << 20, AllowedOrigin: origin}
	logger := slog.New(slog.DiscardHandler)
	now := func() time.Time { return time.Date(2026, time.December, 17, 0, 1, 0, 0, time.UTC) }
	handler := newServerWithMovementClock(cfg, logger, runtime, now).Handler
	sessions := identity.New(runtime, 0)
	register := func() (user, space, token string) {
		t.Helper()
		const password = "fixture-long-passphrase"
		email := "transaction-" + strings.ToLower(rand.Text()) + "@example.test"
		if err := sessions.Register(t.Context(), email, password); err != nil {
			t.Fatal(err)
		}
		session, err := sessions.Login(t.Context(), email, password)
		if err != nil {
			t.Fatal(err)
		}
		if err := runtime.QueryRow(t.Context(), `SELECT u.id::text,s.id::text FROM amuniva.users u
    JOIN amuniva.spaces s ON s.personal_owner_user_id=u.id WHERE u.email=$1`, email).Scan(&user, &space); err != nil {
			t.Fatal(err)
		}
		return user, space, session.Token
	}
	user, space, token := register()
	_, otherSpace, otherToken := register()
	path := func(s string) string { return "/api/v1/spaces/" + s + "/transactions" }
	base := path(space)
	send := func(method, target, token, key, body, source string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("X-Request-ID", "movement-fixture")
		req.Header.Set("Origin", source)
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		if token != "" {
			req.Header.Set("Cookie", "__Host-amuniva_session="+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") ||
			(code != "" && !strings.Contains(w.Body.String(), fmt.Sprintf(`"code":%q`, code))) {
			t.Fatalf("expected HTTP %d (%s) with JSON and no-store; got %d %s", status, code, w.Code, w.Body)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := migrator.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE amuniva.users SET time_zone = 'America/El_Salvador' WHERE id = $1", user)
	createAccount := func(s, tok, kind string) string {
		t.Helper()
		w := send("POST", "/api/v1/spaces/"+s+"/accounts", tok, "account-"+kind, fmt.Sprintf(`{"type":%q,"name":%q,"openingBalance":"0"}`, kind, kind), origin)
		check(w, 201, "")
		var account ledger.Account
		if err := json.Unmarshal(w.Body.Bytes(), &account); err != nil || account.ID == "" {
			t.Fatalf("invalid account: %v", err)
		}
		return account.ID
	}
	category := func(s, kind string, offset int) string {
		t.Helper()
		var id string
		if err := runtime.QueryRow(t.Context(), `SELECT public_id::text FROM amuniva.transaction_categories
    WHERE space_id=$1 AND kind=$2 ORDER BY id LIMIT 1 OFFSET $3`, s, kind, offset).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	incomeCategory := category(space, "INCOME", 0)
	expenseCategory := category(space, "EXPENSE", 0)
	archivedCategory := category(space, "EXPENSE", 1)
	foreignCategory := category(otherSpace, "EXPENSE", 0)
	exec("UPDATE amuniva.transaction_categories SET active=false WHERE public_id=$1", archivedCategory)
	body := func(kind, id, amount, day, categoryID string) string {
		categoryField := ""
		if categoryID != "" {
			categoryField = fmt.Sprintf(`,"categoryId":%q`, categoryID)
		}
		return fmt.Sprintf(`{"type":%q,"accountId":%q,"amount":%q,"effectiveDate":%q,"description":"  Cafe\u0301 privado  "%s}`, kind, id, amount, day, categoryField)
	}
	const day = "2026-11-16"
	create := func(key, payload string) *httptest.ResponseRecorder {
		return send("POST", base, token, key, payload, origin)
	}
	detail := func(id string) *httptest.ResponseRecorder { return send("GET", base+"/"+id, token, "", "", origin) }
	reverse := func(key, id string) *httptest.ResponseRecorder {
		return send("POST", base+"/"+id+"/reversal", token, key, "", origin)
	}
	read := func(w *httptest.ResponseRecorder, status int, s string) transactions.Movement {
		t.Helper()
		check(w, status, "")
		var item transactions.Movement
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil || item.ID == "" {
			t.Fatalf("invalid movement: %v", err)
		}
		if status == 201 && w.Header().Get("Location") != path(s)+"/"+item.ID {
			t.Fatal("incorrect movement Location")
		}
		return item
	}
	accounts := map[string]string{}
	var chronological []string
	var cashIncome transactions.Movement
	var cashIncomeBody, originalResponse, cashExpenseBody, cashExpenseResponse string
	for _, kind := range []string{"CASH", "BANK", "OTHER_ASSET"} {
		account := createAccount(space, token, kind)
		accounts[kind] = account
		for _, movementKind := range []string{"INCOME", "EXPENSE"} {
			amount, cat, minor := "12.34", incomeCategory, int64(1234)
			debit, credit := minor, int64(0)
			if movementKind == "EXPENSE" {
				amount, cat, minor = "2.04", expenseCategory, 204
				debit, credit = 0, minor
			}
			payload := body(movementKind, account, amount, day, cat)
			w := create(kind+movementKind, payload)
			item := read(w, 201, space)
			chronological = append(chronological, item.ID)
			if item.Type != movementKind || item.Amount != amount || item.AccountID != account || item.CategoryID == nil || *item.CategoryID != cat ||
				item.Currency != "USD" || item.EffectiveDate != day || item.Description == nil || *item.Description != "Café privado" ||
				item.ReversalOf != nil || item.ReversedBy != nil || item.CreatedAt.IsZero() {
				t.Fatal("incorrect movement projection")
			}
			var entries, postings int
			var accountDebit, accountCredit, systemDebit, systemCredit, storedMinor int64
			if err := runtime.QueryRow(t.Context(), `
    SELECT count(DISTINCT j.id),count(p.id),
      sum(p.debit_minor) FILTER (WHERE a.id=f.ledger_account_id)::bigint,
      sum(p.credit_minor) FILTER (WHERE a.id=f.ledger_account_id)::bigint,
      sum(p.debit_minor) FILTER (WHERE a.system_key=$2)::bigint,
      sum(p.credit_minor) FILTER (WHERE a.system_key=$2)::bigint, max(m.amount_minor)
    FROM amuniva.financial_transactions m JOIN amuniva.journal_entries j ON j.id=m.journal_entry_id
    JOIN amuniva.journal_postings p ON p.journal_entry_id=j.id JOIN amuniva.ledger_accounts a ON a.id=p.ledger_account_id
    JOIN amuniva.financial_accounts f ON f.id=m.primary_account_id WHERE m.public_id=$1
   `, item.ID, movementKind).Scan(&entries, &postings, &accountDebit, &accountCredit, &systemDebit, &systemCredit, &storedMinor); err != nil {
				t.Fatal(err)
			}
			if entries != 1 || postings != 2 || accountDebit != debit || accountCredit != credit || systemDebit != credit || systemCredit != debit || storedMinor != minor {
				t.Fatal("unexpected journal postings or amount")
			}
			if kind == "CASH" && movementKind == "INCOME" {
				cashIncome, cashIncomeBody, originalResponse = item, payload, w.Body.String()
			}
			if kind == "CASH" && movementKind == "EXPENSE" {
				cashExpenseBody, cashExpenseResponse = payload, w.Body.String()
			}
		}
		w := send("GET", "/api/v1/spaces/"+space+"/accounts/"+account, token, "", "", origin)
		check(w, 200, "")
		if !strings.Contains(w.Body.String(), `"balance":"10.30"`) {
			t.Fatal("exact balance missing")
		}
	}
	var income, expense int64
	if err := runtime.QueryRow(t.Context(), `SELECT
  sum(b.credit_total_minor-b.debit_total_minor) FILTER (WHERE a.system_key='INCOME')::bigint,
  sum(b.debit_total_minor-b.credit_total_minor) FILTER (WHERE a.system_key='EXPENSE')::bigint
  FROM amuniva.ledger_accounts a JOIN amuniva.ledger_account_balances b ON b.ledger_account_id=a.id WHERE a.space_id=$1`, space).Scan(&income, &expense); err != nil {
		t.Fatal(err)
	}
	if income != 3702 || expense != 612 {
		t.Fatal("incorrect system balances")
	}

	// An expense on cash and reversal of already-spent cash income both roll back.
	cash := accounts["CASH"]
	overdraw := body("EXPENSE", cash, "11", day, "")
	check(create("overdraw", overdraw), 422, "INSUFFICIENT_CASH")
	check(reverse("spent-income", cashIncome.ID), 422, "INSUFFICIENT_CASH")
	var failedReservations, count, audits int
	if err := runtime.QueryRow(t.Context(), `SELECT
  (SELECT count(*) FROM amuniva.idempotency_records WHERE actor_user_id=$1 AND idempotency_key IN ('overdraw','spent-income')),
  (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id=$2),
  (SELECT count(*) FROM amuniva.audit_events WHERE space_id=$2 AND resource_type='FINANCIAL_TRANSACTION')`, user, space).Scan(&failedReservations, &count, &audits); err != nil {
		t.Fatal(err)
	}
	if failedReservations != 0 || count != 6 || audits != 6 {
		t.Fatal("a failed posting or reversal persisted partial state")
	}

	// Replay matches normalized decimal and description. A change conflicts.
	replayBody := strings.ReplaceAll(strings.ReplaceAll(cashIncomeBody, "12.34", "012.34"), `  Cafe\u0301 privado  `, "Café privado")
	if w := create("CASHINCOME", replayBody); w.Body.String() != originalResponse {
		t.Fatalf("replay differs: %d %s", w.Code, w.Body)
	}
	check(create("CASHINCOME", strings.Replace(cashIncomeBody, "12.34", "12.35", 1)), 409, "IDEMPOTENCY_KEY_REUSED")

	// Same key across create and reverse is independent.
	expenseID := chronological[1]
	reversed := reverse("CASHEXPENSE", expenseID)
	reversal := read(reversed, 201, space)
	if reversal.Type != "REVERSAL" || reversal.EffectiveDate != "2026-12-16" || reversal.Amount != "2.04" || reversal.CategoryID != nil || reversal.Description != nil ||
		reversal.ReversalOf == nil || *reversal.ReversalOf != expenseID {
		t.Fatal("incorrect reversal projection")
	}
	original := read(detail(expenseID), 200, space)
	if original.ReversedBy == nil || *original.ReversedBy != reversal.ID || original.CategoryID == nil {
		t.Fatal("incorrect original reversal linkage")
	}
	balance := send("GET", "/api/v1/spaces/"+space+"/accounts/"+cash, token, "", "", origin)
	check(balance, 200, "")
	if !strings.Contains(balance.Body.String(), `"balance":"12.34"`) {
		t.Fatal("reversal did not restore exact balance")
	}
	if retry := reverse("CASHEXPENSE", expenseID); retry.Body.String() != reversed.Body.String() || retry.Code != 201 {
		t.Fatal("reversal replay differs")
	}
	if retry := create("CASHEXPENSE", cashExpenseBody); retry.Code != 201 || retry.Body.String() != cashExpenseResponse {
		t.Fatal("reversal changed the original creation replay")
	}
	check(reverse("reverse-twice", expenseID), 409, "ALREADY_REVERSED")
	check(reverse("reverse-reversal", reversal.ID), 409, "NOT_REVERSIBLE")
	retried := read(create("overdraw", overdraw), 201, space)
	chronological = append(chronological, retried.ID)

	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 10)
	for range cap(results) {
		go func() { <-start; results <- create("concurrent", body("INCOME", accounts["BANK"], "1.01", day, "")) }()
	}
	close(start)
	first := <-results
	concurrent := read(first, 201, space)
	chronological = append(chronological, concurrent.ID)
	for range cap(results) - 1 {
		w := <-results
		check(w, 201, "")
		if w.Body.String() != first.Body.String() {
			t.Fatal("concurrent replay differs")
		}
	}

	liability := createAccount(space, token, "OTHER_LIABILITY")
	foreign := createAccount(otherSpace, otherToken, "BANK")
	for _, cat := range []string{incomeCategory, archivedCategory, foreignCategory, missingID} {
		w := create("bad-category", body("EXPENSE", cash, "1", day, cat))
		check(w, 400, "VALIDATION_FAILED")
		if w.Body.String() != create("bad-category", body("EXPENSE", cash, "1", day, missingID)).Body.String() {
			t.Fatal("category rejection reveals existence")
		}
	}
	for _, account := range []string{foreign, missingID} {
		w := create("bad-account", body("EXPENSE", account, "1", day, ""))
		check(w, 400, "VALIDATION_FAILED")
		if w.Body.String() != create("bad-account", body("EXPENSE", missingID, "1", day, "")).Body.String() {
			t.Fatal("account rejection reveals existence")
		}
	}
	// INCOME is still rejected for liabilities, uniformly with an unknown account.
	incomeOnLiability := create("income-liability", body("INCOME", liability, "1", day, ""))
	check(incomeOnLiability, 400, "VALIDATION_FAILED")
	if incomeOnLiability.Body.String() != create("income-liability", body("INCOME", missingID, "1", day, "")).Body.String() {
		t.Fatal("liability income rejection reveals existence")
	}
	var records, reversals, invalidAudit int
	if err := runtime.QueryRow(t.Context(), `SELECT
  (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id=$1),
  count(*) FILTER (WHERE action='FINANCIAL_TRANSACTION_RECORDED'),
  count(*) FILTER (WHERE action='FINANCIAL_TRANSACTION_REVERSED'),
  count(*) FILTER (WHERE actor_user_id IS DISTINCT FROM $2 OR request_id IS DISTINCT FROM 'movement-fixture'
    OR NOT EXISTS (SELECT 1 FROM amuniva.financial_transactions m WHERE m.space_id=e.space_id AND m.public_id=e.resource_id))
  FROM amuniva.audit_events e WHERE space_id=$1 AND resource_type='FINANCIAL_TRANSACTION'`, space, user).Scan(&count, &records, &reversals, &invalidAudit); err != nil {
		t.Fatal(err)
	}
	if count != 9 || records != 8 || reversals != 1 || invalidAudit != 0 {
		t.Fatalf("movement and audit counts: %d %d %d %d", count, records, reversals, invalidAudit)
	}

	// A newer reversal sorts first, then equal-date entries sort by insertion order.
	slices.Reverse(chronological)
	expected := append([]string{reversal.ID}, chronological...)
	var listed []string
	next := ""
	for {
		w := send("GET", base+"?limit=2"+next, token, "", "", origin)
		check(w, 200, "")
		var page struct {
			Transactions []transactions.Movement
			NextCursor   *string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Transactions) > 2 {
			t.Fatalf("invalid page: %v", err)
		}
		for _, item := range page.Transactions {
			listed = append(listed, item.ID)
		}
		if page.NextCursor == nil {
			break
		}
		if len(listed) >= len(expected) {
			t.Fatal("unexpected additional page")
		}
		next = "&cursor=" + *page.NextCursor
		if len(listed) == 2 {
			handler = newServerWithMovementClock(cfg, logger, runtime, now).Handler
		}
		altered := "A" + (*page.NextCursor)[1:]
		if altered == *page.NextCursor {
			altered = "B" + (*page.NextCursor)[1:]
		}
		check(send("GET", base+"?cursor="+altered, token, "", "", origin), 400, "VALIDATION_FAILED")
		check(send("GET", path(otherSpace)+"?cursor="+*page.NextCursor, otherToken, "", "", origin), 400, "VALIDATION_FAILED")
	}
	if !slices.Equal(listed, expected) {
		t.Fatal("page order, gaps or duplicates")
	}
	// At 00:01 UTC, the owner in El Salvador is still on December 16.
	check(create("profile-date", body("INCOME", accounts["BANK"], "1.01", "2026-12-17", "")), 400, "VALIDATION_FAILED")
	dated := read(create("profile-date", body("INCOME", accounts["BANK"], "1.01", "2026-12-16", "")), 201, space)
	if dated.EffectiveDate != "2026-12-16" {
		t.Fatal("the profile's current civil date was not preserved")
	}
	for _, query := range []string{"limit=0", "limit=101", "limit=1&limit=2", "cursor=invalid"} {
		check(send("GET", base+"?"+query, token, "", "", origin), 400, "VALIDATION_FAILED")
	}
	check(send("GET", base+"?limit=100", token, "", "", origin), 200, "")

	var household string
	if err := migrator.QueryRow(t.Context(), `INSERT INTO amuniva.spaces(kind,currency_code,name)
  VALUES ('HOUSEHOLD','USD','Fixture') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO amuniva.households(space_id,created_by_user_id) VALUES($1,$2)", household, user)
	exec("INSERT INTO amuniva.space_memberships(space_id,space_kind,user_id,role) VALUES($1,'HOUSEHOLD',$2,'ADMIN')", household, user)
	missing := detail(missingID)
	check(missing, 404, "NOT_FOUND")
	uniform := func(w *httptest.ResponseRecorder) {
		t.Helper()
		check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatal("nonuniform 404")
		}
	}
	for _, s := range []string{otherSpace, household, "malformed", strings.ToUpper(space)} {
		uniform(send("GET", path(s), token, "", "", origin))
		uniform(send("POST", path(s), token, "denied", cashIncomeBody, origin))
		uniform(send("GET", path(s)+"/"+cashIncome.ID, token, "", "", origin))
		uniform(send("POST", path(s)+"/"+cashIncome.ID+"/reversal", token, "denied", "", origin))
	}
	uniform(send("GET", path(otherSpace)+"/"+cashIncome.ID, otherToken, "", "", origin))
	uniform(send("POST", path(otherSpace)+"/"+cashIncome.ID+"/reversal", otherToken, "denied", "", origin))
	for _, id := range []string{"malformed", strings.ToUpper(cashIncome.ID), strings.ReplaceAll(cashIncome.ID, "-", "")} {
		uniform(detail(id))
		uniform(reverse("denied", id))
	}
	check(send("POST", base, "", "denied", cashIncomeBody, origin), 401, "UNAUTHENTICATED")
	check(send("POST", base, token, "denied", cashIncomeBody, "https://other.example.test"), 403, "FORBIDDEN_ORIGIN")
	check(send("POST", base+"/"+cashIncome.ID+"/reversal", token, "denied", "", "https://other.example.test"), 403, "FORBIDDEN_ORIGIN")
	actor, err := sessions.ValidateSession(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := spaces.New(runtime).Authorize(t.Context(), actor, transactions.ParseID(space))
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE amuniva.space_memberships SET status='REMOVED', left_at=now() WHERE space_id=$1 AND user_id=$2", space, user)
	svc := transactions.NewMovements(runtime, now)
	_, err = svc.Create(t.Context(), stale, "revoked", transactions.CreateMovement{Type: transactions.CategoryIncome, AccountID: cash, Amount: "1", EffectiveDate: day})
	if !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("stale create: %v", err)
	}
	_, err = svc.Reverse(t.Context(), stale, "revoked", transactions.ParseID(cashIncome.ID))
	if !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("stale reversal: %v", err)
	}
}
