//go:build integration

package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestCreditCardPurchases(t *testing.T) {
	const origin = "https://amuniva.example.test"
	const missingID = "00000000-0000-0000-0000-000000000000"
	const day = "2026-11-16"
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
		email := "card-" + strings.ToLower(rand.Text()) + "@example.test"
		if err := sessions.Register(t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := migrator.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	user, space, token := register()
	_, otherSpace, otherToken := register()
	exec("UPDATE amuniva.users SET time_zone = 'America/El_Salvador' WHERE id = $1", user)
	path := func(s string) string { return "/api/v1/spaces/" + s + "/transactions" }
	base := path(space)
	send := func(method, target, tok, key, body, source string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("X-Request-ID", "card-fixture")
		req.Header.Set("Origin", source)
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		if tok != "" {
			req.Header.Set("Cookie", "__Host-amuniva_session="+tok)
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
	createAccount := func(s, tok, kind, opening string) string {
		t.Helper()
		key := "card-account-" + kind + "-" + strings.ToLower(rand.Text())
		w := send("POST", "/api/v1/spaces/"+s+"/accounts", tok, key,
			fmt.Sprintf(`{"type":%q,"name":%q,"openingBalance":%q}`, kind, kind, opening), origin)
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
	balanceOf := func(account string) string {
		t.Helper()
		w := send("GET", "/api/v1/spaces/"+space+"/accounts/"+account, token, "", "", origin)
		check(w, 200, "")
		var accountView ledger.Account
		if err := json.Unmarshal(w.Body.Bytes(), &accountView); err != nil {
			t.Fatal(err)
		}
		return accountView.Balance
	}
	body := func(kind, account, amount, categoryID, description string) string {
		categoryField := ""
		if categoryID != "" {
			categoryField = fmt.Sprintf(`,"categoryId":%q`, categoryID)
		}
		descriptionField := ""
		if description != "" {
			descriptionField = fmt.Sprintf(`,"description":%q`, description)
		}
		return fmt.Sprintf(`{"type":%q,"accountId":%q,"amount":%q,"effectiveDate":%q%s%s}`,
			kind, account, amount, day, categoryField, descriptionField)
	}
	create := func(s, tok, key, payload string) *httptest.ResponseRecorder {
		return send("POST", path(s), tok, key, payload, origin)
	}
	reverse := func(s, tok, key, id string) *httptest.ResponseRecorder {
		return send("POST", path(s)+"/"+id+"/reversal", tok, key, "", origin)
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
	ledgerTotals := func(movementID string) (entries, postings int, expenseDebit, cardCredit, expenseCredit, cardDebit, amountMinor int64) {
		t.Helper()
		if err := runtime.QueryRow(t.Context(), `
    SELECT count(DISTINCT j.id),count(p.id),
      coalesce(sum(p.debit_minor) FILTER (WHERE a.system_key='EXPENSE'),0)::bigint,
      coalesce(sum(p.credit_minor) FILTER (WHERE a.id=f.ledger_account_id),0)::bigint,
      coalesce(sum(p.credit_minor) FILTER (WHERE a.system_key='EXPENSE'),0)::bigint,
      coalesce(sum(p.debit_minor) FILTER (WHERE a.id=f.ledger_account_id),0)::bigint,
      max(m.amount_minor)::bigint
    FROM amuniva.financial_transactions m JOIN amuniva.journal_entries j ON j.id=m.journal_entry_id
    JOIN amuniva.journal_postings p ON p.journal_entry_id=j.id JOIN amuniva.ledger_accounts a ON a.id=p.ledger_account_id
    JOIN amuniva.financial_accounts f ON f.id=m.primary_account_id WHERE m.public_id=$1`, movementID).
			Scan(&entries, &postings, &expenseDebit, &cardCredit, &expenseCredit, &cardDebit, &amountMinor); err != nil {
			t.Fatal(err)
		}
		return
	}
	assertBalanced := func(movementID string) {
		t.Helper()
		var debit, credit int64
		if err := runtime.QueryRow(t.Context(), `
    SELECT sum(p.debit_minor)::bigint, sum(p.credit_minor)::bigint
    FROM amuniva.financial_transactions m JOIN amuniva.journal_postings p ON p.journal_entry_id=m.journal_entry_id
    WHERE m.public_id=$1`, movementID).Scan(&debit, &credit); err != nil {
			t.Fatal(err)
		}
		if debit != credit {
			t.Fatalf("unbalanced journal entry: debit %d credit %d", debit, credit)
		}
	}
	ledgerBalance := func(systemKey string) int64 {
		t.Helper()
		var value int64
		if err := runtime.QueryRow(t.Context(), `
    SELECT coalesce(sum(b.debit_total_minor-b.credit_total_minor),0)::bigint
    FROM amuniva.ledger_accounts a JOIN amuniva.ledger_account_balances b ON b.ledger_account_id=a.id
    WHERE a.space_id=$1 AND a.system_key=$2`, space, systemKey).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	countMovements := func() int64 {
		t.Helper()
		var value int64
		if err := runtime.QueryRow(t.Context(), `SELECT count(*)::bigint FROM amuniva.financial_transactions WHERE space_id=$1`, space).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}

	card := createAccount(space, token, "CREDIT_CARD", "10.00")
	liability := createAccount(space, token, "OTHER_LIABILITY", "0")
	foreignCard := createAccount(otherSpace, otherToken, "CREDIT_CARD", "0")
	if got := balanceOf(card); got != "10.00" {
		t.Fatalf("opening card balance = %q", got)
	}
	expenseCategory := category(space, "EXPENSE", 0)
	incomeCategory := category(space, "INCOME", 0)
	archivedCategory := category(space, "EXPENSE", 1)
	foreignCategory := category(otherSpace, "EXPENSE", 0)
	exec("UPDATE amuniva.transaction_categories SET active=false WHERE public_id=$1", archivedCategory)

	// A credit card purchase debits EXPENSE once and credits the liability account.
	purchasePayload := body("EXPENSE", card, "150.00", expenseCategory, "Supermercado")
	purchaseResponse := create(space, token, "card-purchase", purchasePayload)
	purchase := read(purchaseResponse, 201, space)
	if purchase.Type != "EXPENSE" || purchase.AccountID != card || purchase.Amount != "150.00" || purchase.Currency != "USD" ||
		purchase.CategoryID == nil || *purchase.CategoryID != expenseCategory || purchase.Description == nil ||
		*purchase.Description != "Supermercado" || purchase.ReversalOf != nil || purchase.ReversedBy != nil {
		t.Fatal("incorrect card purchase projection")
	}
	if got := balanceOf(card); got != "160.00" {
		t.Fatalf("card balance after purchase = %q", got)
	}
	entries, postings, expenseDebit, cardCredit, expenseCredit, cardDebit, amountMinor := ledgerTotals(purchase.ID)
	if entries != 1 || postings != 2 || expenseDebit != 15000 || cardCredit != 15000 ||
		expenseCredit != 0 || cardDebit != 0 || amountMinor != 15000 {
		t.Fatalf("unexpected card purchase postings: %d %d %d %d %d %d %d",
			entries, postings, expenseDebit, cardCredit, expenseCredit, cardDebit, amountMinor)
	}
	assertBalanced(purchase.ID)
	if got := ledgerBalance("EXPENSE"); got != 15000 {
		t.Fatalf("expense ledger balance = %d", got)
	}
	var categorized int64
	if err := runtime.QueryRow(t.Context(), `
    SELECT count(*)::bigint FROM amuniva.financial_transactions m
    JOIN amuniva.journal_postings p ON p.journal_entry_id=m.journal_entry_id
    JOIN amuniva.ledger_accounts a ON a.id=p.ledger_account_id
    WHERE m.space_id=$1 AND m.public_id=$2 AND m.category_id=(SELECT id FROM amuniva.transaction_categories WHERE public_id=$3)
      AND a.system_key='EXPENSE' AND p.debit_minor=15000`, space, purchase.ID, expenseCategory).Scan(&categorized); err != nil {
		t.Fatal(err)
	}
	if categorized != 1 {
		t.Fatalf("category expense postings = %d", categorized)
	}

	// Same key and canonical payload replay the original 201 without posting again.
	replayPayload := strings.Replace(purchasePayload, `"150.00"`, `"0150.00"`, 1)
	if w := create(space, token, "card-purchase", replayPayload); w.Code != 201 || w.Body.String() != purchaseResponse.Body.String() {
		t.Fatalf("replay differs: %d %s", w.Code, w.Body)
	}
	if got := countMovements(); got != 1 || balanceOf(card) != "160.00" {
		t.Fatal("replay duplicated the card purchase")
	}
	conflictPayload := strings.Replace(purchasePayload, `"150.00"`, `"150.01"`, 1)
	check(create(space, token, "card-purchase", conflictPayload), 409, "IDEMPOTENCY_KEY_REUSED")
	if got := countMovements(); got != 1 || balanceOf(card) != "160.00" {
		t.Fatal("idempotency conflict changed balances or movements")
	}

	// Concurrent purchases with the same key record exactly one purchase.
	concurrentPayload := body("EXPENSE", card, "20.00", "", "")
	const workers = 8
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, workers)
	for range workers {
		go func() {
			<-start
			results <- create(space, token, "card-concurrent", concurrentPayload)
		}()
	}
	close(start)
	first := <-results
	read(first, 201, space)
	for range workers - 1 {
		w := <-results
		check(w, 201, "")
		if w.Body.String() != first.Body.String() {
			t.Fatal("concurrent card replay differs")
		}
	}
	if got := countMovements(); got != 2 {
		t.Fatalf("concurrent card purchases recorded %d movements", got-1)
	}
	if got := balanceOf(card); got != "180.00" {
		t.Fatalf("card balance after concurrent purchase = %q", got)
	}

	// INCOME on liabilities remains rejected and reveals nothing about existence.
	for _, account := range []string{card, liability, foreignCard, missingID} {
		w := create(space, token, "card-income", body("INCOME", account, "1.00", "", ""))
		check(w, 400, "VALIDATION_FAILED")
		if w.Body.String() != create(space, token, "card-income", body("INCOME", missingID, "1.00", "", "")).Body.String() {
			t.Fatal("liability income rejection reveals existence")
		}
	}
	// Categories of another kind, archived, foreign or missing are rejected uniformly.
	for _, cat := range []string{incomeCategory, archivedCategory, foreignCategory, missingID} {
		w := create(space, token, "card-bad-category", body("EXPENSE", card, "1.00", cat, ""))
		check(w, 400, "VALIDATION_FAILED")
		if w.Body.String() != create(space, token, "card-bad-category", body("EXPENSE", card, "1.00", missingID, "")).Body.String() {
			t.Fatal("category rejection reveals existence")
		}
	}
	if got := countMovements(); got != 2 || balanceOf(card) != "180.00" {
		t.Fatal("rejected requests changed balances or movements")
	}

	// Reversing a card purchase restores both the liability and the expense.
	reversalResponse := reverse(space, token, "card-reverse", purchase.ID)
	reversal := read(reversalResponse, 201, space)
	if reversal.Type != "REVERSAL" || reversal.AccountID != card || reversal.Amount != "150.00" ||
		reversal.EffectiveDate != "2026-12-16" || reversal.CategoryID != nil || reversal.Description != nil ||
		reversal.ReversalOf == nil || *reversal.ReversalOf != purchase.ID {
		t.Fatal("incorrect card purchase reversal projection")
	}
	assertBalanced(reversal.ID)
	if got := balanceOf(card); got != "30.00" {
		t.Fatalf("card balance after reversal = %q", got)
	}
	if got := ledgerBalance("EXPENSE"); got != 2000 {
		t.Fatalf("expense ledger balance after reversal = %d", got)
	}
	detail := send("GET", base+"/"+purchase.ID, token, "", "", origin)
	original := read(detail, 200, space)
	if original.ReversedBy == nil || *original.ReversedBy != reversal.ID || original.CategoryID == nil || *original.CategoryID != expenseCategory {
		t.Fatal("original card purchase lost reversal linkage or category")
	}
	if w := create(space, token, "card-purchase", purchasePayload); w.Code != 201 || w.Body.String() != purchaseResponse.Body.String() {
		t.Fatal("reversal changed the original creation replay")
	}
	check(reverse(space, token, "card-reverse-twice", purchase.ID), 409, "ALREADY_REVERSED")
	check(reverse(space, token, "card-reverse-reversal", reversal.ID), 409, "NOT_REVERSIBLE")

	// An archived liability account is rejected for new purchases and reversals.
	archivedPurchase := read(create(space, token, "card-archived-before", body("EXPENSE", card, "5.00", "", "")), 201, space)
	if got := balanceOf(card); got != "35.00" {
		t.Fatalf("card balance before archiving = %q", got)
	}
	exec("UPDATE amuniva.financial_accounts SET status='ARCHIVED' WHERE id=$1", card)
	archivedCreate := create(space, token, "card-archived-create", body("EXPENSE", card, "1.00", "", ""))
	check(archivedCreate, 400, "VALIDATION_FAILED")
	if archivedCreate.Body.String() != create(space, token, "card-archived-missing", body("EXPENSE", missingID, "1.00", "", "")).Body.String() {
		t.Fatal("archived account rejection reveals state")
	}
	check(reverse(space, token, "card-archived-reverse", archivedPurchase.ID), 400, "VALIDATION_FAILED")
	exec("UPDATE amuniva.financial_accounts SET status='ACTIVE' WHERE id=$1", card)
	archivedReversal := read(reverse(space, token, "card-archived-reverse", archivedPurchase.ID), 201, space)
	if archivedReversal.ReversalOf == nil || *archivedReversal.ReversalOf != archivedPurchase.ID || balanceOf(card) != "30.00" {
		t.Fatal("reversal after restoring active state failed")
	}

	// An expense on another liability type (OTHER_LIABILITY) follows the same rule: the
	// liability balance rises by the exact amount, the expense is recorded once and
	// the posting is balanced; its reversal restores both balances.
	liabilityPayload := body("EXPENSE", liability, "25.00", expenseCategory, "Seguro")
	liabilityPurchase := read(create(space, token, "liability-purchase", liabilityPayload), 201, space)
	if liabilityPurchase.Type != "EXPENSE" || liabilityPurchase.AccountID != liability ||
		liabilityPurchase.Amount != "25.00" || liabilityPurchase.CategoryID == nil ||
		*liabilityPurchase.CategoryID != expenseCategory || liabilityPurchase.Description == nil ||
		*liabilityPurchase.Description != "Seguro" {
		t.Fatal("incorrect other-liability purchase projection")
	}
	if got := balanceOf(liability); got != "25.00" {
		t.Fatalf("other-liability balance after purchase = %q", got)
	}
	entries, postings, expenseDebit, cardCredit, expenseCredit, cardDebit, amountMinor = ledgerTotals(liabilityPurchase.ID)
	if entries != 1 || postings != 2 || expenseDebit != 2500 || cardCredit != 2500 ||
		expenseCredit != 0 || cardDebit != 0 || amountMinor != 2500 {
		t.Fatalf("unexpected other-liability postings: %d %d %d %d %d %d %d",
			entries, postings, expenseDebit, cardCredit, expenseCredit, cardDebit, amountMinor)
	}
	assertBalanced(liabilityPurchase.ID)
	if got := ledgerBalance("EXPENSE"); got != 4500 {
		t.Fatalf("expense ledger balance after other-liability purchase = %d", got)
	}
	if err := runtime.QueryRow(t.Context(), `
    SELECT count(*)::bigint FROM amuniva.financial_transactions m
    JOIN amuniva.journal_postings p ON p.journal_entry_id=m.journal_entry_id
    JOIN amuniva.ledger_accounts a ON a.id=p.ledger_account_id
    WHERE m.space_id=$1 AND m.public_id=$2 AND m.category_id=(SELECT id FROM amuniva.transaction_categories WHERE public_id=$3)
      AND a.system_key='EXPENSE' AND p.debit_minor=2500`, space, liabilityPurchase.ID, expenseCategory).Scan(&categorized); err != nil {
		t.Fatal(err)
	}
	if categorized != 1 {
		t.Fatalf("other-liability category expense postings = %d", categorized)
	}
	liabilityReversal := read(reverse(space, token, "liability-reverse", liabilityPurchase.ID), 201, space)
	if liabilityReversal.Type != "REVERSAL" || liabilityReversal.AccountID != liability ||
		liabilityReversal.Amount != "25.00" || liabilityReversal.CategoryID != nil ||
		liabilityReversal.Description != nil || liabilityReversal.ReversalOf == nil ||
		*liabilityReversal.ReversalOf != liabilityPurchase.ID {
		t.Fatal("incorrect other-liability reversal projection")
	}
	assertBalanced(liabilityReversal.ID)
	if got := balanceOf(liability); got != "0.00" {
		t.Fatalf("other-liability balance after reversal = %q", got)
	}
	if got := ledgerBalance("EXPENSE"); got != 2000 {
		t.Fatalf("expense ledger balance after other-liability reversal = %d", got)
	}
	liabilityOriginal := read(send("GET", base+"/"+liabilityPurchase.ID, token, "", "", origin), 200, space)
	if liabilityOriginal.ReversedBy == nil || *liabilityOriginal.ReversedBy != liabilityReversal.ID ||
		liabilityOriginal.CategoryID == nil || *liabilityOriginal.CategoryID != expenseCategory {
		t.Fatal("original other-liability purchase lost reversal linkage or category")
	}

	// Other users' accounts, other spaces and households return uniform 404s.
	missing := send("GET", base+"/"+missingID, token, "", "", origin)
	check(missing, 404, "NOT_FOUND")
	uniform := func(w *httptest.ResponseRecorder) {
		t.Helper()
		check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatal("nonuniform 404")
		}
	}
	var household string
	if err := migrator.QueryRow(t.Context(), `INSERT INTO amuniva.spaces(kind,currency_code,name)
  VALUES ('HOUSEHOLD','USD','Card fixture') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO amuniva.households(space_id,created_by_user_id) VALUES($1,$2)", household, user)
	exec("INSERT INTO amuniva.space_memberships(space_id,space_kind,user_id,role) VALUES($1,'HOUSEHOLD',$2,'ADMIN')", household, user)
	for _, target := range []string{otherSpace, household, "malformed", strings.ToUpper(space)} {
		uniform(send("GET", path(target), token, "", "", origin))
		uniform(create(target, token, "card-idor", purchasePayload))
		uniform(send("GET", path(target)+"/"+purchase.ID, token, "", "", origin))
		uniform(reverse(target, token, "card-idor", purchase.ID))
	}
	uniform(create(space, otherToken, "card-idor", purchasePayload))
	uniform(send("GET", base+"/"+purchase.ID, otherToken, "", "", origin))
	uniform(reverse(space, otherToken, "card-idor", purchase.ID))
	// Raising another user's card on the authorized space is a validation error uniform with missing.
	foreign := create(space, token, "card-foreign-account", body("EXPENSE", foreignCard, "1.00", "", ""))
	check(foreign, 400, "VALIDATION_FAILED")
	if foreign.Body.String() != create(space, token, "card-foreign-account", body("EXPENSE", missingID, "1.00", "", "")).Body.String() {
		t.Fatal("foreign account rejection reveals existence")
	}
	// Another space's movement is invisible even with a valid space in the path.
	otherMovement := read(create(otherSpace, otherToken, "card-other", body("EXPENSE", foreignCard, "7.00", "", "")), 201, otherSpace)
	uniform(send("GET", base+"/"+otherMovement.ID, token, "", "", origin))
	uniform(reverse(space, token, "card-idor-movement", otherMovement.ID))

	// Only successful operations persisted movements, audits and reservations.
	var movements, audits, records int64
	if err := runtime.QueryRow(t.Context(), `SELECT
  (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id=$1),
  (SELECT count(*) FROM amuniva.audit_events WHERE space_id=$1 AND resource_type='FINANCIAL_TRANSACTION'),
  (SELECT count(*) FROM amuniva.idempotency_records WHERE actor_user_id=$2 AND operation='financial_transaction.create'
     AND idempotency_key IN ('card-archived-create','card-foreign-account','card-bad-category','card-income'))`,
		space, user).Scan(&movements, &audits, &records); err != nil {
		t.Fatal(err)
	}
	if movements != 7 || audits != 7 || records != 0 {
		t.Fatalf("persisted counts: movements %d audits %d failed reservations %d", movements, audits, records)
	}
}
