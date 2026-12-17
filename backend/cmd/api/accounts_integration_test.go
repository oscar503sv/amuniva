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

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestFinancialAccounts(t *testing.T) {
	const origin = "https://amuniva.example.test"
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	migrator := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	handler := newServer(config.API{MaxBodyBytes: 1 << 20, AllowedOrigin: origin}, slog.New(slog.DiscardHandler), runtime).Handler
	sessions := identity.New(runtime, 0)
	register := func() (user, personal, token string) {
		t.Helper()
		const password = "fixture-long-passphrase"
		var nonce [12]byte
		rand.Read(nonce[:])
		email := fmt.Sprintf("account-%x@example.test", nonce)
		if err := sessions.Register(t.Context(), email, password); err != nil {
			t.Fatal(err)
		}
		session, err := sessions.Login(t.Context(), email, password)
		if err != nil {
			t.Fatal(err)
		}
		if err := runtime.QueryRow(t.Context(), `
			SELECT u.id::text, s.id::text FROM amuniva.users u
			JOIN amuniva.spaces s ON s.personal_owner_user_id = u.id WHERE u.email = $1
		`, email).Scan(&user, &personal); err != nil {
			t.Fatal(err)
		}
		return user, personal, session.Token
	}
	userA, spaceA, tokenA := register()
	userB, spaceB, tokenB := register()

	path := func(space string) string { return "/api/v1/spaces/" + space + "/accounts" }
	send := func(method, url, token, key, body, requestOrigin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("X-Request-ID", "account-fixture")
		req.Header.Set("Origin", requestOrigin)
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
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") ||
			(code != "" && !strings.Contains(w.Body.String(), fmt.Sprintf(`"code":%q`, code))) {
			t.Fatalf("expected HTTP %d (%s) with JSON and no-store, got %d: %s", status, code, w.Code, w.Body)
		}
	}
	decode := func(w *httptest.ResponseRecorder, space string) ledger.Account {
		t.Helper()
		check(w, 201, "")
		var account ledger.Account
		if err := json.Unmarshal(w.Body.Bytes(), &account); err != nil || account.ID == "" ||
			w.Header().Get("Location") != path(space)+"/"+account.ID {
			t.Fatalf("invalid account or Location: %v", err)
		}
		return account
	}
	const valid = `{"name":"Cash","type":"CASH","openingBalance":"1"}`
	empty := send("GET", path(spaceA), tokenA, "", "", origin)
	check(empty, 200, "")
	if strings.TrimSpace(empty.Body.String()) != `{"accounts":[]}` {
		t.Fatal("empty account list is not an empty array")
	}

	var ids []string
	for _, kind := range []string{"CASH", "BANK", "OTHER_ASSET", "CREDIT_CARD", "OTHER_LIABILITY"} {
		for _, amount := range []string{"0.00", "12.34"} {
			card := ""
			if kind == "CREDIT_CARD" {
				card = `,"creditCard":{"limit":"100","statementDay":1,"paymentDueDay":28}`
			}
			body := fmt.Sprintf(`{"name":"  Cafe\u0301  ","type":%q,"openingBalance":%q%s}`, kind, amount, card)
			key := kind + "-" + amount
			created := send("POST", path(spaceA), tokenA, key, body, origin)
			account := decode(created, spaceA)
			ids = append(ids, account.ID)
			class := ledger.ClassAsset
			wantDebit, wantCredit := int64(1234), int64(0)
			if kind == "CREDIT_CARD" || kind == "OTHER_LIABILITY" {
				class = ledger.ClassLiability
				wantDebit, wantCredit = wantCredit, wantDebit
			}
			if account.Type != ledger.AccountType(kind) || account.Balance != amount || account.Class != class ||
				account.Name != "Café" || !account.IncludeInOverview || account.Currency != "USD" || account.Status != "ACTIVE" {
				t.Fatalf("unexpected account for %s opening %s", kind, amount)
			}
			if kind == "CREDIT_CARD" {
				if account.CreditCard == nil || account.CreditCard.Limit == nil || *account.CreditCard.Limit != "100.00" ||
					account.CreditCard.StatementDay == nil || *account.CreditCard.StatementDay != 1 ||
					account.CreditCard.PaymentDueDay == nil || *account.CreditCard.PaymentDueDay != 28 {
					t.Fatal("missing card details")
				}
			} else if account.CreditCard != nil {
				t.Fatal("unexpected card details")
			}
			detail := send("GET", path(spaceA)+"/"+account.ID, tokenA, "", "", origin)
			check(detail, 200, "")
			replay := send("POST", path(spaceA), tokenA, key, body, origin)
			decode(replay, spaceA)
			if detail.Body.String() != created.Body.String() || replay.Body.String() != created.Body.String() {
				t.Fatal("create, detail and replay differ")
			}
			var entries, postings, openings int
			var debit, credit int64
			if err := runtime.QueryRow(t.Context(), `
				SELECT count(DISTINCT own.journal_entry_id), count(p.id), count(p.id) FILTER (WHERE j.kind = 'OPENING'),
				       coalesce(sum(own.debit_minor) FILTER (WHERE p.id = own.id), 0)::bigint,
				       coalesce(sum(own.credit_minor) FILTER (WHERE p.id = own.id), 0)::bigint
				FROM amuniva.financial_accounts f
				JOIN amuniva.journal_postings own ON own.ledger_account_id = f.ledger_account_id
				JOIN amuniva.journal_entries j ON j.id = own.journal_entry_id
				JOIN amuniva.journal_postings p ON p.journal_entry_id = j.id
				WHERE f.id = $1
			`, account.ID).Scan(&entries, &postings, &openings, &debit, &credit); err != nil {
				t.Fatal(err)
			}
			if amount == "0.00" {
				if entries != 0 || postings != 0 {
					t.Fatal("zero opening created postings")
				}
			} else if entries != 1 || postings != 2 || openings != 2 || debit != wantDebit || credit != wantCredit {
				t.Fatalf("incorrect opening journal for %s", kind)
			}
		}
	}

	// The first account was committed with a zero opening. Runtime cannot post its opening later.
	_, err := runtime.Exec(t.Context(), "SELECT amuniva.post_financial_account_opening($1, $2, $3, 100)", spaceA, userA, ids[0])
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "AM116" {
		t.Fatalf("late opening returned %v, want AM116", err)
	}

	// Retries use the normalized payload, including default overview and decimal scale.
	normalized := send("POST", path(spaceA), tokenA, "CASH-12.34", `{"type":"CASH","name":"Café","openingBalance":"012.34","includeInOverview":true}`, origin)
	if decode(normalized, spaceA).ID != ids[1] {
		t.Fatal("canonical replay created another account")
	}
	check(send("POST", path(spaceA), tokenA, "CASH-12.34", valid, origin), 409, "IDEMPOTENCY_KEY_REUSED")
	decode(send("POST", path(spaceB), tokenB, "CASH-12.34", valid, origin), spaceB)

	var equityDebit, equityCredit, income, expense int64
	if err := runtime.QueryRow(t.Context(), `
		SELECT sum(b.debit_total_minor) FILTER (WHERE a.system_key = 'OPENING_EQUITY')::bigint,
		       sum(b.credit_total_minor) FILTER (WHERE a.system_key = 'OPENING_EQUITY')::bigint,
		       sum(b.debit_total_minor+b.credit_total_minor) FILTER (WHERE a.system_key = 'INCOME')::bigint,
		       sum(b.debit_total_minor+b.credit_total_minor) FILTER (WHERE a.system_key = 'EXPENSE')::bigint
		FROM amuniva.ledger_accounts a JOIN amuniva.ledger_account_balances b ON b.ledger_account_id = a.id
		WHERE a.space_id = $1
	`, spaceA).Scan(&equityDebit, &equityCredit, &income, &expense); err != nil {
		t.Fatal(err)
	}
	if equityDebit != 2*1234 || equityCredit != 3*1234 || income != 0 || expense != 0 {
		t.Fatal("system totals differ from opening postings")
	}

	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 10)
	for range cap(results) {
		go func() {
			<-start
			results <- send("POST", path(spaceA), tokenA, "concurrent", valid, origin)
		}()
	}
	close(start)
	first := <-results
	decode(first, spaceA)
	for range cap(results) - 1 {
		w := <-results
		decode(w, spaceA)
		if w.Body.String() != first.Body.String() {
			t.Fatal("concurrent replay returned a different response")
		}
	}
	for _, amount := range []string{"1000000000000.01", "9223372036854775808", "-1"} {
		body := fmt.Sprintf(`{"name":"Cash","type":"CASH","openingBalance":%q}`, amount)
		check(send("POST", path(spaceA), tokenA, "invalid", body, origin), 400, "VALIDATION_FAILED")
	}
	check(send("POST", path(spaceA), tokenA, "", valid, origin), 400, "VALIDATION_FAILED")
	check(send("POST", path(spaceA), tokenA, "contains space", valid, origin), 400, "VALIDATION_FAILED")
	check(send("POST", path(spaceA), tokenA, strings.Repeat("a", 181), valid, origin), 400, "VALIDATION_FAILED")

	var accounts, openings, audits, reservations, invalidAudit, movements int
	if err := runtime.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM amuniva.financial_accounts WHERE space_id = $1),
		       (SELECT count(*) FROM amuniva.journal_entries WHERE space_id = $1 AND kind = 'OPENING'),
		       (SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1 AND actor_user_id = $2
		           AND action = 'FINANCIAL_ACCOUNT_CREATED' AND resource_type = 'FINANCIAL_ACCOUNT'),
		       (SELECT count(*) FROM amuniva.idempotency_records WHERE actor_user_id = $2),
		       (SELECT count(*) FROM amuniva.audit_events e WHERE e.space_id = $1 AND
		           (e.request_id IS DISTINCT FROM 'account-fixture' OR NOT EXISTS
		                (SELECT 1 FROM amuniva.financial_accounts f WHERE f.id = e.resource_id AND f.space_id = e.space_id))),
		       (SELECT count(*) FROM amuniva.financial_transactions WHERE space_id = $1)
	`, spaceA, userA).Scan(&accounts, &openings, &audits, &reservations, &invalidAudit, &movements); err != nil {
		t.Fatal(err)
	}
	if accounts != 11 || openings != 6 || audits != 11 || reservations != 11 || invalidAudit != 0 || movements != 0 {
		t.Fatalf("unexpected number of accounts, opening entries, audit events, reservations or movements: %d %d %d %d %d %d",
			accounts, openings, audits, reservations, invalidAudit, movements)
	}
	list := send("GET", path(spaceA), tokenA, "", "", origin)
	check(list, 200, "")
	var listed struct{ Accounts []ledger.Account }
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed.Accounts) != 11 {
		t.Fatalf("invalid list: %v", err)
	}
	for i, id := range ids {
		if listed.Accounts[i].ID != id {
			t.Fatal("account listing order differs from creation order")
		}
	}

	missing := send("GET", path(spaceB)+"/00000000-0000-0000-0000-000000000000", tokenB, "", "", origin)
	check(missing, 404, "NOT_FOUND")
	uniform := func(method, url, token string) {
		t.Helper()
		w := send(method, url, token, "denied", valid, origin)
		check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatal("404 response differs from unknown account")
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := migrator.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE amuniva.financial_accounts SET name = 'Changed', include_in_overview = false WHERE id = $1", ids[1])
	updated := send("GET", path(spaceA)+"/"+ids[1], tokenA, "", "", origin)
	check(updated, 200, "")
	if !strings.Contains(updated.Body.String(), `"name":"Changed"`) {
		t.Fatal("detail did not reflect the update")
	}
	replayed := send("POST", path(spaceA), tokenA, "CASH-12.34", `{"type":"CASH","name":"Café","openingBalance":"12.34"}`, origin)
	decode(replayed, spaceA)
	if replayed.Body.String() != normalized.Body.String() {
		t.Fatal("account update changed the replay response")
	}

	var household string
	if err := migrator.QueryRow(t.Context(), `
		INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Hogar') RETURNING id::text
	`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", household, userA)
	exec(`INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN'), ($1, 'HOUSEHOLD', $3, 'MEMBER')`, household, userA, userB)

	t.Run("categories", func(t *testing.T) {
		categoryPath := func(space string) string { return "/api/v1/spaces/" + space + "/categories" }
		list := func(target, token string) *httptest.ResponseRecorder {
			return send("GET", target, token, "", "", origin)
		}
		base := categoryPath(spaceA)
		w := list(base, tokenA)
		check(w, 200, "")
		var result struct{ Categories []transactions.Category }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Categories) != 14 {
			t.Fatalf("unexpected categories: %s (%v)", w.Body, err)
		}
		if first := result.Categories[0]; first.Name != "Comida" || first.Kind != transactions.CategoryExpense || !first.Active || len(first.ID) != 36 {
			t.Fatalf("unexpected first category: %+v", first)
		}
		for _, filter := range []struct {
			kind transactions.CategoryKind
			want []transactions.Category
		}{{transactions.CategoryExpense, result.Categories[:10]}, {transactions.CategoryIncome, result.Categories[10:]}} {
			w := list(base+"?kind="+string(filter.kind), tokenA)
			check(w, 200, "")
			var filtered struct{ Categories []transactions.Category }
			if err := json.Unmarshal(w.Body.Bytes(), &filtered); err != nil || !slices.Equal(filtered.Categories, filter.want) {
				t.Fatalf("unexpected %s categories: %s (%v)", filter.kind, w.Body, err)
			}
			for _, category := range filtered.Categories {
				if category.Kind != filter.kind {
					t.Fatalf("unexpected category kind %s", category.Kind)
				}
			}
		}
		exec("UPDATE amuniva.transaction_categories SET active = false WHERE public_id = $1", result.Categories[0].ID)
		archived := list(base+"?kind=EXPENSE", tokenA)
		check(archived, 200, "")
		if !strings.Contains(archived.Body.String(), `"active":false`) {
			t.Fatal("archived category missing")
		}
		for _, query := range []string{"?kind=ALL", "?kind=", "?kind=INCOME&kind=EXPENSE", "?kind=%GG"} {
			check(list(base+query, tokenA), 400, "VALIDATION_FAILED")
		}
		for _, denied := range []string{spaceB, household, "malformed", strings.ToUpper(spaceA)} {
			w := list(categoryPath(denied)+"?kind=invalid", tokenA)
			check(w, 404, "NOT_FOUND")
			if w.Body.String() != missing.Body.String() {
				t.Fatalf("nonuniform 404 for %s", denied)
			}
		}
		check(list(base, ""), 401, "UNAUTHENTICATED")
	})

	for _, target := range []string{spaceA, household} {
		uniform("GET", path(target), tokenB)
		uniform("GET", path(target)+"/"+ids[0], tokenB)
		uniform("POST", path(target), tokenB)
	}
	for _, id := range []string{ids[0], "invalid", strings.ToUpper(ids[0]), strings.ReplaceAll(ids[0], "-", "")} {
		uniform("GET", path(spaceB)+"/"+id, tokenB)
	}
	uniform("GET", path("malformed"), tokenB)
	check(send("GET", path(spaceA), "", "", "", origin), 401, "UNAUTHENTICATED")
	check(send("GET", path(spaceA)+"/"+ids[0], "", "", "", origin), 401, "UNAUTHENTICATED")
	check(send("POST", path(spaceA), "", "denied", valid, origin), 401, "UNAUTHENTICATED")
	check(send("POST", path(spaceA), tokenA, "denied", valid, "https://other.example.test"), 403, "FORBIDDEN_ORIGIN")

	actor, err := sessions.ValidateSession(t.Context(), tokenA)
	if err != nil {
		t.Fatal(err)
	}
	var spaceID pgtype.UUID
	if err := spaceID.Scan(spaceA); err != nil {
		t.Fatal(err)
	}
	stale, err := spaces.New(runtime).Authorize(t.Context(), actor, spaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"LEFT", "REMOVED"} {
		exec("UPDATE amuniva.space_memberships SET status = $1, left_at = now() WHERE space_id = $2 AND user_id = $3", status, spaceA, userA)
		uniform("GET", path(spaceA), tokenA)
		uniform("GET", path(spaceA)+"/"+ids[0], tokenA)
		uniform("POST", path(spaceA), tokenA)
		_, err := ledger.NewAccounts(runtime).Create(t.Context(), stale, "revoked", ledger.CreateAccount{
			Name: "Denied", Type: "BANK", OpeningBalance: "1",
		})
		if !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Fatalf("stale authorization allowed a write: %v", err)
		}
	}
}
