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
	"sync"
	"testing"
	"time"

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
	var clockMu sync.Mutex
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clock
	}
	handler := newServerWithMovementClock(config.API{MaxBodyBytes: 1 << 20, AllowedOrigin: origin}, slog.New(slog.DiscardHandler), runtime, now).Handler
	sessions := identity.New(runtime, 0)
	register := func() (user, personal, token string) {
		t.Helper()
		const password = "fixture-long-passphrase"
		var nonce [12]byte
		rand.Read(nonce[:])
		email := fmt.Sprintf("account-%x@example.test", nonce)
		if err := sessions.Register(t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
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
		if method != "GET" {
			clockMu.Lock()
			clock = clock.Add(61 * time.Second)
			clockMu.Unlock()
		}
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

	t.Run("management", func(t *testing.T) {
		bank, card := path(spaceA)+"/"+ids[3], path(spaceA)+"/"+ids[7]
		accountRequest := func(method, target, body string) *httptest.ResponseRecorder {
			return send(method, target, tokenA, "", body, origin)
		}
		patch := func(target, body string) ledger.Account {
			t.Helper()
			w := accountRequest("PATCH", target, body)
			check(w, 200, "")
			var account ledger.Account
			if err := json.Unmarshal(w.Body.Bytes(), &account); err != nil {
				t.Fatal(err)
			}
			return account
		}
		if a := patch(bank, `{"name":"  Ahorro  "}`); a.Name != "Ahorro" || !a.IncludeInOverview {
			t.Fatal("rename did not preserve omitted fields")
		}
		if a := patch(bank, `{"includeInOverview":false}`); a.IncludeInOverview || a.Name != "Ahorro" {
			t.Fatal("overview update did not preserve name")
		}
		if a := patch(card, `{"creditLimit":"123.45"}`); a.CreditCard == nil || *a.CreditCard.Limit != "123.45" || *a.CreditCard.StatementDay != 1 || *a.CreditCard.PaymentDueDay != 28 {
			t.Fatal("limit update did not preserve billing days")
		}
		if a := patch(card, `{"statementDay":28}`); *a.CreditCard.StatementDay != 28 {
			t.Fatal("statement day did not update")
		}
		if a := patch(card, `{"dueDay":1}`); *a.CreditCard.PaymentDueDay != 1 {
			t.Fatal("due day did not update")
		}
		if a := patch(card, `{"name":"Viajes","includeInOverview":false,"creditLimit":null,"statementDay":null,"dueDay":null}`); a.Name != "Viajes" || a.IncludeInOverview || a.CreditCard == nil ||
			a.CreditCard.Limit != nil || a.CreditCard.StatementDay != nil || a.CreditCard.PaymentDueDay != nil {
			t.Fatal("combined patch did not clear optional card details")
		}
		for _, body := range []string{
			"", `{}`, `null`, `{"name":""}`, `{"name":" "}`, fmt.Sprintf(`{"name":%q}`, strings.Repeat("a", 61)),
			`{"name":null}`, `{"includeInOverview":null}`, `{"name":"one","name":"two"}`,
			`{"statementDay":0}`, `{"statementDay":32}`, `{"dueDay":32}`, `{"dueDay":1.5}`, `{"creditLimit":1}`,
			`{"creditLimit":"-1"}`, `{"creditLimit":"9223372036854775808"}`, `{"creditLimit":"1000000000000.01"}`,
			`{"type":"BANK"}`, `{"kind":"BANK"}`, `{"currency":"USD"}`, `{"status":"ACTIVE"}`,
		} {
			check(accountRequest("PATCH", card, body), 400, "VALIDATION_FAILED")
		}
		for _, body := range []string{`{"creditLimit":null}`, `{"statementDay":2}`, `{"dueDay":2}`} {
			check(accountRequest("PATCH", bank, body), 400, "VALIDATION_FAILED")
		}
		for _, query := range []string{"?status=", "?status=archived", "?status=ACTIVE&status=ALL", "?status=%GG"} {
			check(accountRequest("GET", path(spaceA)+query, ""), 400, "VALIDATION_FAILED")
		}
		for _, endpoint := range []struct{ method, suffix, body string }{
			{"PATCH", "", `{"name":"Denied"}`}, {"POST", "/archive", ""}, {"POST", "/reactivate", ""},
		} {
			for _, denied := range []string{path(spaceB) + "/" + ids[3], path(household) + "/" + ids[3], path(spaceA) + "/invalid", path(spaceA) + "/00000000-0000-0000-0000-000000000000"} {
				w := accountRequest(endpoint.method, denied+endpoint.suffix, endpoint.body)
				check(w, 404, "NOT_FOUND")
				if w.Body.String() != missing.Body.String() {
					t.Fatal("nonuniform account 404")
				}
			}
			check(send(endpoint.method, bank+endpoint.suffix, tokenB, "", endpoint.body, origin), 404, "NOT_FOUND")
			check(send(endpoint.method, bank+endpoint.suffix, tokenA, "", endpoint.body, "https://other.example.test"), 403, "FORBIDDEN_ORIGIN")
			check(send(endpoint.method, bank+endpoint.suffix, "", "", endpoint.body, origin), 401, "UNAUTHENTICATED")
		}
		movementPath := "/api/v1/spaces/" + spaceA + "/transactions"
		movement := func(key, kind, primary, other string) *httptest.ResponseRecorder {
			body := fmt.Sprintf(`{"type":%q,"accountId":%q,"amount":"1","effectiveDate":"2025-01-01"}`, kind, primary)
			if other != "" {
				body = strings.TrimSuffix(body, "}") + fmt.Sprintf(`,"counterAccountId":%q}`, other)
			}
			return send("POST", movementPath, tokenA, key, body, origin)
		}
		w := movement("management-original", "TRANSFER", ids[2], ids[3])
		check(w, 201, "")
		original := w.Header().Get("Location")
		w = accountRequest("POST", bank+"/archive", "")
		check(w, 200, "")
		if !strings.Contains(w.Body.String(), `"status":"ARCHIVED"`) || !strings.Contains(w.Body.String(), `"balance":"13.34"`) {
			t.Fatal("archive did not preserve balance")
		}
		w = accountRequest("POST", bank+"/archive", "{}")
		check(w, 200, "")
		for query, present := range map[string]bool{"": false, "?status=ACTIVE": false, "?status=ARCHIVED": true, "?status=ALL": true} {
			w := accountRequest("GET", path(spaceA)+query, "")
			check(w, 200, "")
			if strings.Contains(w.Body.String(), ids[3]) != present {
				t.Fatal("wrong account list for " + query)
			}
		}
		for i, attempt := range []struct{ kind, primary, other string }{
			{"INCOME", ids[3], ""}, {"EXPENSE", ids[3], ""},
			{"TRANSFER", ids[3], ids[2]}, {"TRANSFER", ids[2], ids[3]},
			{"CARD_PAYMENT", ids[3], ids[7]},
		} {
			check(movement(fmt.Sprintf("blocked-%d", i), attempt.kind, attempt.primary, attempt.other), 400, "VALIDATION_FAILED")
		}
		check(accountRequest("POST", card+"/archive", ""), 200, "")
		check(movement("blocked-card-purchase", "EXPENSE", ids[7], ""), 400, "VALIDATION_FAILED")
		check(movement("blocked-card-payment", "CARD_PAYMENT", ids[2], ids[7]), 400, "VALIDATION_FAILED")
		history := accountRequest("GET", original, "")
		check(history, 200, "")
		check(send("POST", original+"/reversal", tokenA, "management-reverse", "", origin), 400, "VALIDATION_FAILED")
		if read := accountRequest("GET", original, ""); read.Body.String() != history.Body.String() {
			t.Fatal("rejected reversal changed movement history")
		}
		assertLedger := func(status string) {
			t.Helper()
			var fStatus, lStatus, lName string
			if err := runtime.QueryRow(t.Context(), `
				SELECT f.status, l.status, l.name FROM amuniva.financial_accounts f
				JOIN amuniva.ledger_accounts l ON l.id = f.ledger_account_id WHERE f.id = $1
			`, ids[3]).Scan(&fStatus, &lStatus, &lName); err != nil {
				t.Fatal(err)
			}
			if fStatus != status || lStatus != status || lName != "Ahorro" {
				t.Fatal("financial and ledger settings diverged")
			}
		}
		assertLedger("ARCHIVED")
		for range 2 {
			w := accountRequest("POST", bank+"/reactivate", "")
			check(w, 200, "")
			if !strings.Contains(w.Body.String(), `"status":"ACTIVE"`) || !strings.Contains(w.Body.String(), `"balance":"13.34"`) {
				t.Fatal("reactivation did not preserve balance")
			}
		}
		assertLedger("ACTIVE")
		check(send("POST", original+"/reversal", tokenA, "management-reverse", "", origin), 201, "")
		var updates, archives, reactivations int
		if err := runtime.QueryRow(t.Context(), `
			SELECT count(*) FILTER (WHERE action = 'FINANCIAL_ACCOUNT_UPDATED'),
			       count(*) FILTER (WHERE action = 'FINANCIAL_ACCOUNT_ARCHIVED'),
			       count(*) FILTER (WHERE action = 'FINANCIAL_ACCOUNT_REACTIVATED')
			FROM amuniva.audit_events WHERE space_id = $1 AND actor_user_id = $2
			  AND resource_type = 'FINANCIAL_ACCOUNT' AND resource_id = $3 AND request_id = 'account-fixture'
		`, spaceA, userA, ids[3]).Scan(&updates, &archives, &reactivations); err != nil {
			t.Fatal(err)
		}
		if updates != 2 || archives != 1 || reactivations != 1 {
			t.Fatalf("unexpected account audit counts: %d %d %d", updates, archives, reactivations)
		}
	})

	t.Run("card color", func(t *testing.T) {
		const defaultCard = `{"name":"Default card","type":"CREDIT_CARD","openingBalance":"0"}`
		const customCard = `{"name":"Travel card","type":"CREDIT_CARD","openingBalance":"25","creditCard":{"color":"ocean"}}`
		const change = `{"cardColor":"plum"}`
		defaultAccount := decode(send("POST", path(spaceA), tokenA, "default-card", defaultCard, origin), spaceA)
		if defaultAccount.CreditCard == nil || defaultAccount.CreditCard.Color != "green" {
			t.Fatal("card without color did not default to green")
		}
		explicitGreen := strings.TrimSuffix(defaultCard, "}") + `,"creditCard":{"color":"green"}}`
		if replay := decode(send("POST", path(spaceA), tokenA, "default-card", explicitGreen, origin), spaceA); replay.ID != defaultAccount.ID {
			t.Fatal("explicit green did not replay the same account")
		}
		created := decode(send("POST", path(spaceA), tokenA, "custom-card", customCard, origin), spaceA)
		if created.CreditCard == nil || created.CreditCard.Color != "ocean" {
			t.Fatal("card color was not persisted on create")
		}
		check(send("POST", path(spaceA), tokenA, "custom-card", strings.Replace(customCard, "ocean", "moss", 1), origin), 409, "IDEMPOTENCY_KEY_REUSED")
		target := path(spaceA) + "/" + created.ID
		for _, denied := range []struct{ url, token string }{
			{target, tokenB},
			{path(spaceB) + "/" + created.ID, tokenB},
			{path(household) + "/" + created.ID, tokenA},
		} {
			check(send("PATCH", denied.url, denied.token, "", change, origin), 404, "NOT_FOUND")
		}
		snapshot := func() string {
			t.Helper()
			var result string
			if err := runtime.QueryRow(t.Context(), `
                SELECT jsonb_build_array(
                    (SELECT jsonb_agg(j ORDER BY j.id) FROM amuniva.journal_entries j WHERE space_id = $1),
                    (SELECT jsonb_agg(p ORDER BY p.id) FROM amuniva.journal_postings p WHERE space_id = $1),
                    (SELECT jsonb_agg(b ORDER BY b.ledger_account_id) FROM amuniva.ledger_account_balances b WHERE space_id = $1)
                )::text`, spaceA).Scan(&result); err != nil {
				t.Fatal(err)
			}
			return result
		}
		before := snapshot()
		updated := send("PATCH", target, tokenA, "", change, origin)
		check(updated, 200, "")
		var account ledger.Account
		if err := json.Unmarshal(updated.Body.Bytes(), &account); err != nil || account.CreditCard == nil || account.CreditCard.Color != "plum" || account.Balance != created.Balance {
			t.Fatalf("invalid color update: %v", err)
		}
		if snapshot() != before {
			t.Fatal("color update changed journal entries, postings or balances")
		}
		auditAndTimestamp := func() (int, time.Time) {
			t.Helper()
			var count int
			var updatedAt time.Time
			if err := runtime.QueryRow(t.Context(), `
				SELECT (SELECT count(*) FROM amuniva.audit_events
				        WHERE resource_id = $1 AND space_id = $2 AND actor_user_id = $3
				          AND action = 'FINANCIAL_ACCOUNT_UPDATED' AND resource_type = 'FINANCIAL_ACCOUNT'
				          AND request_id = 'account-fixture'),
				       updated_at
				FROM amuniva.financial_accounts WHERE id = $1 AND space_id = $2
			`, created.ID, spaceA, userA).Scan(&count, &updatedAt); err != nil {
				t.Fatal(err)
			}
			return count, updatedAt
		}
		count, updatedAt := auditAndTimestamp()
		if count != 1 {
			t.Fatalf("expected one scoped audit event, got %d", count)
		}
		for _, body := range []string{
			change, `{"name":"  Travel card  "}`,
			`{"includeInOverview":true,"creditLimit":null,"statementDay":null,"dueDay":null}`,
		} {
			repeated := send("PATCH", target, tokenA, "", body, origin)
			check(repeated, 200, "")
			if repeated.Body.String() != updated.Body.String() {
				t.Fatal("no-op patch changed the account response")
			}
			if count, timestamp := auditAndTimestamp(); count != 1 || !timestamp.Equal(updatedAt) {
				t.Fatalf("no-op patch %s changed audit count or updated_at: %d, %v", body, count, timestamp)
			}
		}
		detail := send("GET", target, tokenA, "", "", origin)
		check(detail, 200, "")
		if detail.Body.String() != updated.Body.String() {
			t.Fatal("detail differs from color update response")
		}
		list := send("GET", path(spaceA), tokenA, "", "", origin)
		check(list, 200, "")
		var listed struct{ Accounts []ledger.Account }
		if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(listed.Accounts, func(a ledger.Account) bool {
			return a.ID == created.ID && a.CreditCard != nil && a.CreditCard.Color == "plum"
		}) {
			t.Fatal("card color not returned in list")
		}
		for _, invalid := range []struct{ method, url, body, field string }{
			{"POST", path(spaceA), strings.Replace(customCard, "ocean", "unknown", 1), "creditCard.color"},
			{"POST", path(spaceA), strings.Replace(customCard, "CREDIT_CARD", "BANK", 1), "creditCard"},
			{"PATCH", target, `{"cardColor":"unknown"}`, "cardColor"},
			{"PATCH", target, `{"cardColor":null}`, "cardColor"},
			{"PATCH", path(spaceA) + "/" + ids[3], change, "creditCard"},
		} {
			w := send(invalid.method, invalid.url, tokenA, "invalid-card-color", invalid.body, origin)
			check(w, 400, "VALIDATION_FAILED")
			if !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":[%q]`, invalid.field)) {
				t.Fatalf("missing field in validation error: %s", w.Body)
			}
		}
	})

	t.Run("card days", func(t *testing.T) {
		var cardID string
		for _, day := range []int16{29, 30, 31} {
			body := fmt.Sprintf(`{"name":"Card %d","type":"CREDIT_CARD","openingBalance":"0","creditCard":{"statementDay":%d,"paymentDueDay":%d}}`, day, day, day)
			created := decode(send("POST", path(spaceA), tokenA, fmt.Sprintf("card-day-%d", day), body, origin), spaceA)
			if created.CreditCard == nil || created.CreditCard.StatementDay == nil || *created.CreditCard.StatementDay != day ||
				created.CreditCard.PaymentDueDay == nil || *created.CreditCard.PaymentDueDay != day {
				t.Fatalf("card day %d was not preserved", day)
			}
			if day == 29 {
				cardID = created.ID
			}
		}
		for _, day := range []int16{29, 30, 31} {
			w := send("PATCH", path(spaceA)+"/"+cardID, tokenA, "", fmt.Sprintf(`{"statementDay":%d,"dueDay":%d}`, day, day), origin)
			check(w, 200, "")
			var updated ledger.Account
			if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil || updated.CreditCard == nil ||
				updated.CreditCard.StatementDay == nil || *updated.CreditCard.StatementDay != day ||
				updated.CreditCard.PaymentDueDay == nil || *updated.CreditCard.PaymentDueDay != day {
				t.Fatalf("card day %d was not updated: %v", day, err)
			}
		}
		for _, day := range []int{0, 32, -1} {
			for _, field := range []struct{ name, detail string }{
				{"statementDay", "creditCard.statementDay"},
				{"paymentDueDay", "creditCard.paymentDueDay"},
			} {
				body := fmt.Sprintf(`{"name":"Bad card","type":"CREDIT_CARD","openingBalance":"0","creditCard":{"%s":%d}}`, field.name, day)
				w := send("POST", path(spaceA), tokenA, fmt.Sprintf("invalid-card-%s-%d", field.name, day), body, origin)
				check(w, 400, "VALIDATION_FAILED")
				if !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":[%q]`, field.detail)) {
					t.Fatalf("missing field detail for create %s=%d: %s", field.name, day, w.Body)
				}
			}
			for _, field := range []struct{ name, detail string }{
				{"statementDay", "statementDay"},
				{"dueDay", "dueDay"},
			} {
				w := send("PATCH", path(spaceA)+"/"+cardID, tokenA, "", fmt.Sprintf(`{"%s":%d}`, field.name, day), origin)
				check(w, 400, "VALIDATION_FAILED")
				if !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":[%q]`, field.detail)) {
					t.Fatalf("missing field detail for patch %s=%d: %s", field.name, day, w.Body)
				}
			}
		}
	})

	t.Run("opening balance correction", func(t *testing.T) {
		const suffix = "/opening-balance-correction"
		newAccount := func(kind, amount string) string {
			t.Helper()
			body := fmt.Sprintf(`{"type":%q,"name":"Opening fixture","openingBalance":%q}`, kind, amount)
			return decode(send("POST", path(spaceA), tokenA, "fixture-"+kind, body, origin), spaceA).ID
		}
		card := newAccount("CREDIT_CARD", "12.34")
		cash := newAccount("CASH", "0")
		bank := newAccount("BANK", "10")
		cardPath := path(spaceA) + "/" + card
		correct := func(id, key, amount string) *httptest.ResponseRecorder {
			return send("POST", path(spaceA)+"/"+id+suffix, tokenA, key, fmt.Sprintf(`{"openingBalance":%q}`, amount), origin)
		}
		assertAccount := func(w *httptest.ResponseRecorder, balance string, editable bool) {
			t.Helper()
			check(w, 200, "")
			var got ledger.Account
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Balance != balance || got.OpeningBalanceEditable != editable {
				t.Fatalf("expected balance %s and editable %t, got %s (%v)", balance, editable, w.Body, err)
			}
		}
		const notEditable = "OPENING_BALANCE_NOT_EDITABLE"
		check(correct(card, "unchanged", "012.34"), 409, notEditable)
		for _, invalid := range []string{"9223372036854775808", "1000000000000.01", "-1", "+1", "1.001", "1e2", " 1"} {
			check(correct(card, "invalid", invalid), 400, "VALIDATION_FAILED")
		}
		for _, body := range []string{`{}`, `{"openingBalance":1}`, `{"openingBalance":null}`, `{"openingBalance":"1","openingBalance":"2"}`} {
			check(send("POST", cardPath+suffix, tokenA, "invalid", body, origin), 400, "VALIDATION_FAILED")
		}
		check(correct(card, "", "1"), 400, "VALIDATION_FAILED")
		const payload = `{"openingBalance":"1"}`
		check(send("POST", cardPath+suffix, tokenB, "denied", payload, origin), 404, "NOT_FOUND")
		check(send("POST", path(spaceB)+"/"+card+suffix, tokenB, "denied", payload, origin), 404, "NOT_FOUND")
		check(send("POST", path(household)+"/"+card+suffix, tokenA, "denied", payload, origin), 404, "NOT_FOUND")
		check(send("POST", cardPath+suffix, tokenA, "denied", payload, "https://other.example.test"), 403, "FORBIDDEN_ORIGIN")
		check(send("POST", cardPath+suffix, "", "denied", payload, origin), 401, "UNAUTHENTICATED")

		assertAccount(correct(card, "opening-1", "42"), "42.00", true)
		assertAccount(correct(card, "opening-1", "042.0"), "42.00", true)
		check(correct(card, "opening-1", "43"), 409, "IDEMPOTENCY_KEY_REUSED")
		check(correct(cash, "opening-1", "42"), 409, "IDEMPOTENCY_KEY_REUSED")
		assertAccount(correct(card, "opening-2", "1.01"), "1.01", true)
		assertAccount(correct(card, "opening-1", "42"), "1.01", true)
		assertAccount(correct(card, "opening-3", "0"), "0.00", true)
		check(correct(card, "opening-unchanged-zero", "0"), 409, notEditable)
		assertAccount(correct(cash, "opening-cash", "2"), "2.00", true)
		assertAccount(correct(cash, "opening-cash-zero", "0"), "0.00", true)

		var previous, next []int64
		var scopedAudit bool
		if err := runtime.QueryRow(t.Context(), `
			SELECT array_agg(previous_opening_balance_minor ORDER BY id),
			       array_agg(new_opening_balance_minor ORDER BY id),
			       bool_and(space_id = $2 AND actor_user_id = $3 AND request_id = 'account-fixture'
			           AND resource_type = 'FINANCIAL_ACCOUNT')
			FROM amuniva.audit_events
			WHERE resource_id = $1 AND action = 'FINANCIAL_ACCOUNT_OPENING_BALANCE_CORRECTED'
		`, card, spaceA, userA).Scan(&previous, &next, &scopedAudit); err != nil {
			t.Fatal(err)
		}
		if !scopedAudit || !slices.Equal(previous, []int64{1234, 4200, 101}) || !slices.Equal(next, []int64{4200, 101, 0}) {
			t.Fatalf("correction audit = %v → %v, scope valid %v", previous, next, scopedAudit)
		}

		assertAccount(send("POST", cardPath+"/archive", tokenA, "", "", origin), "0.00", false)
		check(correct(card, "opening-archived", "1"), 409, notEditable)
		assertAccount(send("POST", cardPath+"/reactivate", tokenA, "", "", origin), "0.00", true)
		movementPath := "/api/v1/spaces/" + spaceA + "/transactions"
		movement := func(key, kind, other string) *httptest.ResponseRecorder {
			body := fmt.Sprintf(`{"type":%q,"accountId":%q,"counterAccountId":%q,"amount":"1","effectiveDate":"2025-01-01"}`, kind, bank, other)
			return send("POST", movementPath, tokenA, key, body, origin)
		}
		transfer := movement("opening-transfer", "TRANSFER", cash)
		check(transfer, 201, "")
		assertAccount(send("GET", path(spaceA)+"/"+cash, tokenA, "", "", origin), "1.00", false)
		check(correct(cash, "opening-moved", "4"), 409, notEditable)
		check(correct(bank, "opening-moved", "4"), 409, notEditable)
		check(send("POST", transfer.Header().Get("Location")+"/reversal", tokenA, "opening-transfer-reversed", "", origin), 201, "")
		assertAccount(send("GET", path(spaceA)+"/"+cash, tokenA, "", "", origin), "0.00", false)
		check(correct(cash, "opening-reversed", "4"), 409, notEditable)
		check(movement("opening-card-payment", "CARD_PAYMENT", card), 201, "")
		assertAccount(send("GET", cardPath, tokenA, "", "", origin), "-1.00", false)
		check(correct(card, "opening-paid", "4"), 409, notEditable)
	})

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
		var accountID pgtype.UUID
		if err := accountID.Scan(ids[0]); err != nil {
			t.Fatal(err)
		}
		name := "Denied"
		accounts := ledger.NewAccounts(runtime)
		if _, err := accounts.Update(t.Context(), stale, accountID, ledger.AccountPatch{Name: &name}); !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Fatalf("stale authorization allowed a patch: %v", err)
		}
		if _, err := accounts.CorrectOpeningBalance(t.Context(), stale, accountID, "revoked", "1"); !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Fatalf("stale authorization allowed an opening balance correction: %v", err)
		}
		for _, archived := range []bool{true, false} {
			if _, err := accounts.SetArchived(t.Context(), stale, accountID, archived); !errors.Is(err, ledger.ErrAccountNotFound) {
				t.Fatalf("stale authorization allowed a status request: %v", err)
			}
		}
	}
}

func TestFinancialWriteLockConflicts(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	id := f.account(user, "BANK", "10")
	path := user.path() + "/accounts/" + id
	asset := f.account(user, "OTHER_ASSET", "10")
	movement := f.movement(user, "expense", "EXPENSE", asset, "", "", "1", "2026-11-30")
	budget := f.create(user, "budget", `{"period":"2026-11"}`)
	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), "SELECT id FROM amuniva.financial_accounts WHERE id IN ($1,$2) FOR UPDATE", id, asset); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT id FROM amuniva.budgets WHERE id=$1 FOR UPDATE", budget.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, method, path, body string }{
		{"account", "PATCH", path, `{"name":"Updated"}`},
		{"opening", "POST", path + "/opening-balance-correction", `{"openingBalance":"12"}`},
		{"movement", "PATCH", user.path() + "/transactions/" + movement.ID, `{"description":"Updated"}`},
		{"budget", "PATCH", user.path() + "/budgets/" + budget.ID, `{"totalLimit":"12"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := f
			f.t = t
			w := f.send(tc.method, tc.path, user.token, "blocked", tc.body)
			f.check(w, 503, "TRANSIENT_CONFLICT")
			if w.Header().Get("Retry-After") != "1" {
				t.Error("missing Retry-After")
			}
		})
	}
}

func TestCardReadsOneSnapshot(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	card := f.installmentCard(user, "card", "20")
	principal, err := identity.New(f.runtime, 0).ValidateSession(t.Context(), user.token)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := spaces.New(f.runtime).Authorize(t.Context(), principal, transactions.ParseID(user.space))
	if err != nil {
		t.Fatal(err)
	}
	// The profile clock runs after the account query, before loading plans.
	accounts := ledger.NewAccountsWithClock(f.runtime, func() time.Time {
		w := f.installmentPost(user, card.ID, "between-reads", `{"amount":"90","installments":3,"effectiveDate":"2026-11-30"}`)
		f.check(w, 201, "")
		return time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	})
	got, err := accounts.Get(t.Context(), scope, transactions.ParseID(card.ID))
	if err != nil {
		t.Fatal(err)
	}
	if got.Balance != "0.00" || got.Installments.ActivePlans != 0 {
		t.Error("account and plans observed different snapshots")
	}
	if next := f.cardAccount(user, card.ID); next.Balance != "90.00" || next.Installments.ActivePlans != 1 {
		t.Error("next read missed purchase")
	}
}
