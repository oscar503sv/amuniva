//go:build integration

package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestTransactionHistoryFilters(t *testing.T) {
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
		email := "history-" + strings.ToLower(rand.Text()) + "@example.test"
		if err := sessions.Register(t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
			t.Fatal(err)
		}
		session, err := sessions.Login(t.Context(), email, password)
		if err != nil {
			t.Fatal(err)
		}
		if err := runtime.QueryRow(t.Context(), `SELECT u.id::text, s.id::text FROM amuniva.users u
			JOIN amuniva.spaces s ON s.personal_owner_user_id = u.id WHERE u.email = $1`, email).Scan(&user, &space); err != nil {
			t.Fatal(err)
		}
		return user, space, session.Token
	}
	userA, spaceA, tokenA := register()
	_, spaceB, tokenB := register()
	// Reversals take the profile's civil date: 2026-12-17 00:01 UTC is still
	// 2026-12-16 in El Salvador.
	if _, err := migrator.Exec(t.Context(), "UPDATE amuniva.users SET time_zone = 'America/El_Salvador' WHERE id = $1", userA); err != nil {
		t.Fatal(err)
	}
	path := func(space string) string { return "/api/v1/spaces/" + space + "/transactions" }
	base := path(spaceA)
	send := func(method, target, token, key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("X-Request-ID", "history-fixture")
		req.Header.Set("Origin", origin)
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
			t.Fatalf("expected HTTP %d (%s), got %d: %s", status, code, w.Code, w.Body)
		}
	}
	createAccount := func(space, token, key, kind string) string {
		t.Helper()
		w := send("POST", "/api/v1/spaces/"+space+"/accounts", token, key,
			fmt.Sprintf(`{"type":%q,"name":%q,"openingBalance":"0"}`, kind, kind))
		check(w, 201, "")
		var account struct{ ID string }
		if err := json.Unmarshal(w.Body.Bytes(), &account); err != nil || account.ID == "" {
			t.Fatalf("invalid account: %v", err)
		}
		return account.ID
	}
	bank, cash, otherAsset := createAccount(spaceA, tokenA, "history-bank", "BANK"),
		createAccount(spaceA, tokenA, "history-cash", "CASH"),
		createAccount(spaceA, tokenA, "history-other", "OTHER_ASSET")
	card := createAccount(spaceA, tokenA, "history-card", "CREDIT_CARD")
	foreignBank := createAccount(spaceB, tokenB, "history-foreign-bank", "BANK")
	category := func(space, kind string, offset int) string {
		t.Helper()
		var id string
		if err := runtime.QueryRow(t.Context(), `SELECT public_id::text FROM amuniva.transaction_categories
			WHERE space_id = $1 AND kind = $2 ORDER BY id LIMIT 1 OFFSET $3`, space, kind, offset).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	incomeCategory := category(spaceA, "INCOME", 0)
	expenseCategory := category(spaceA, "EXPENSE", 0)
	otherExpenseCategory := category(spaceA, "EXPENSE", 1)
	foreignCategory := category(spaceB, "EXPENSE", 0)

	movementBody := func(kind, account, counter, amount, day, categoryID string) string {
		fields := fmt.Sprintf(`{"type":%q,"accountId":%q,"amount":%q,"effectiveDate":%q,"description":"historial privado"`,
			kind, account, amount, day)
		if counter != "" {
			fields += fmt.Sprintf(`,"counterAccountId":%q`, counter)
		}
		if categoryID != "" {
			fields += fmt.Sprintf(`,"categoryId":%q`, categoryID)
		}
		return fields + "}"
	}
	var history []transactions.Movement
	create := func(key, kind, account, counter, amount, day, categoryID string) transactions.Movement {
		t.Helper()
		w := send("POST", base, tokenA, key, movementBody(kind, account, counter, amount, day, categoryID))
		check(w, 201, "")
		var item transactions.Movement
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil || item.ID == "" {
			t.Fatalf("invalid movement: %v", err)
		}
		history = append(history, item)
		return item
	}
	reverse := func(key string, original transactions.Movement) transactions.Movement {
		t.Helper()
		w := send("POST", base+"/"+original.ID+"/reversal", tokenA, key, "")
		check(w, 201, "")
		var item transactions.Movement
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil || item.ID == "" {
			t.Fatalf("invalid reversal: %v", err)
		}
		if item.Type != "REVERSAL" || item.ReversalOf == nil || *item.ReversalOf != original.ID ||
			item.ReversedBy != nil || item.CategoryID != nil || item.Description != nil {
			t.Fatalf("incorrect reversal projection: %+v", item)
		}
		if item.EffectiveDate != "2026-12-16" {
			t.Fatalf("reversal date = %s, want profile civil date", item.EffectiveDate)
		}
		history = append(history, item)
		return item
	}

	expense1 := create("history-e1", "EXPENSE", bank, "", "10.00", "2026-11-10", expenseCategory)
	create("history-e2", "EXPENSE", bank, "", "20.00", "2026-11-12", expenseCategory)
	income1 := create("history-i1", "INCOME", bank, "", "100.00", "2026-11-12", incomeCategory)
	create("history-t1", "TRANSFER", bank, cash, "5.00", "2026-11-13", "")
	create("history-t2", "TRANSFER", bank, otherAsset, "7.00", "2026-11-14", "")
	cardPayment := create("history-p1", "CARD_PAYMENT", bank, card, "3.00", "2026-11-15", "")
	create("history-e3", "EXPENSE", card, "", "4.00", "2026-11-16", expenseCategory)
	create("history-e4", "EXPENSE", bank, "", "6.00", "2026-11-17", otherExpenseCategory)
	reversedExpense := create("history-e5", "EXPENSE", bank, "", "8.00", "2026-11-18", expenseCategory)
	expenseReversal := reverse("history-r1", reversedExpense)
	paymentReversal := reverse("history-r2", cardPayment)

	// Movements in another space must never leak into this history.
	createForeign := func(key, day string) transactions.Movement {
		t.Helper()
		w := send("POST", path(spaceB), tokenB, key, movementBody("INCOME", foreignBank, "", "50.00", day, ""))
		check(w, 201, "")
		var item transactions.Movement
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil || item.ID == "" {
			t.Fatal(err)
		}
		return item
	}
	foreignOne := createForeign("history-b1", "2026-11-20")
	foreignTwo := createForeign("history-b2", "2026-11-21")

	type entry struct {
		item transactions.Movement
		seq  int
	}
	expected := func(include func(transactions.Movement) bool) []string {
		items := make([]entry, 0, len(history))
		for i, item := range history {
			if include(item) {
				items = append(items, entry{item: item, seq: i})
			}
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].item.EffectiveDate != items[j].item.EffectiveDate {
				return items[i].item.EffectiveDate > items[j].item.EffectiveDate
			}
			return items[i].seq > items[j].seq
		})
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.item.ID
		}
		return ids
	}
	type pageResponse struct {
		Transactions []transactions.Movement `json:"transactions"`
		NextCursor   *string                 `json:"nextCursor"`
	}
	fetch := func(space, token, query string) (pageResponse, *httptest.ResponseRecorder) {
		t.Helper()
		target := path(space)
		if query != "" {
			target += "?" + query
		}
		w := send("GET", target, token, "", "")
		check(w, 200, "")
		var page pageResponse
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatalf("invalid history page: %v", err)
		}
		return page, w
	}
	idsOf := func(page pageResponse) []string {
		ids := make([]string, len(page.Transactions))
		for i, item := range page.Transactions {
			ids[i] = item.ID
		}
		return ids
	}
	checkList := func(query string, want []string) pageResponse {
		t.Helper()
		page, w := fetch(spaceA, tokenA, query)
		got := idsOf(page)
		if !slices.Equal(got, want) {
			t.Fatalf("query %q returned %v, want %v", query, got, want)
		}
		if len(want) == 0 && strings.TrimSpace(w.Body.String()) != `{"transactions":[],"nextCursor":null}` {
			t.Fatalf("empty history body = %s", w.Body)
		}
		if page.NextCursor != nil {
			t.Fatalf("unexpected nextCursor for %q", query)
		}
		return page
	}
	containsAccount := func(item transactions.Movement, account string) bool {
		return item.AccountID == account || (item.CounterAccountID != nil && *item.CounterAccountID == account)
	}
	containsCategory := func(item transactions.Movement, categoryID string) bool {
		return item.CategoryID != nil && *item.CategoryID == categoryID
	}

	all := expected(func(transactions.Movement) bool { return true })
	if len(all) != len(history) {
		t.Fatalf("history length mismatch: %d vs %d", len(all), len(history))
	}
	checkList("", all)
	checkList("limit=100", all)
	checkList("accountId="+bank, expected(func(m transactions.Movement) bool { return containsAccount(m, bank) }))
	checkList("accountId="+cash, expected(func(m transactions.Movement) bool { return containsAccount(m, cash) }))
	checkList("accountId="+otherAsset, expected(func(m transactions.Movement) bool { return containsAccount(m, otherAsset) }))
	checkList("accountId="+card, expected(func(m transactions.Movement) bool { return containsAccount(m, card) }))
	checkList("categoryId="+expenseCategory, expected(func(m transactions.Movement) bool { return containsCategory(m, expenseCategory) }))
	checkList("categoryId="+otherExpenseCategory, expected(func(m transactions.Movement) bool { return containsCategory(m, otherExpenseCategory) }))
	checkList("type=EXPENSE", expected(func(m transactions.Movement) bool { return m.Type == "EXPENSE" }))
	checkList("type=INCOME", expected(func(m transactions.Movement) bool { return m.Type == "INCOME" }))
	checkList("type=TRANSFER", expected(func(m transactions.Movement) bool { return m.Type == "TRANSFER" }))
	checkList("type=CARD_PAYMENT", expected(func(m transactions.Movement) bool { return m.Type == "CARD_PAYMENT" }))
	checkList("type=REVERSAL", expected(func(m transactions.Movement) bool { return m.Type == "REVERSAL" }))
	checkList("type=INCOME,EXPENSE", expected(func(m transactions.Movement) bool {
		return m.Type == "INCOME" || m.Type == "EXPENSE"
	}))
	checkList("type=EXPENSE,INCOME", expected(func(m transactions.Movement) bool {
		return m.Type == "INCOME" || m.Type == "EXPENSE"
	}))
	dateRange := func(from, to string) func(transactions.Movement) bool {
		return func(m transactions.Movement) bool {
			return (from == "" || m.EffectiveDate >= from) && (to == "" || m.EffectiveDate <= to)
		}
	}
	checkList("from=2026-11-12&to=2026-11-13", expected(dateRange("2026-11-12", "2026-11-13")))
	checkList("from=2026-11-12&to=2026-11-12", expected(dateRange("2026-11-12", "2026-11-12")))
	checkList("to=2026-11-12", expected(dateRange("", "2026-11-12")))
	checkList("from=2026-11-18", expected(dateRange("2026-11-18", "")))
	checkList("from=2026-11-01&to=2026-11-05", nil)
	checkList("accountId="+bank+"&type=EXPENSE&from=2026-11-10&to=2026-11-17", expected(func(m transactions.Movement) bool {
		return containsAccount(m, bank) && m.Type == "EXPENSE" && m.EffectiveDate >= "2026-11-10" && m.EffectiveDate <= "2026-11-17"
	}))
	checkList("accountId="+card+"&type=REVERSAL", expected(func(m transactions.Movement) bool {
		return containsAccount(m, card) && m.Type == "REVERSAL"
	}))
	checkList("categoryId="+expenseCategory+"&type=REVERSAL", nil)
	checkList("accountId="+bank+"&categoryId="+expenseCategory, expected(func(m transactions.Movement) bool {
		return containsAccount(m, bank) && containsCategory(m, expenseCategory)
	}))

	// Reversal links are visible in both history and detail; originals keep
	// their historical category after being reversed.
	reversalsPage := checkList("type=REVERSAL", expected(func(m transactions.Movement) bool { return m.Type == "REVERSAL" }))
	links := map[string]string{}
	for _, item := range reversalsPage.Transactions {
		if item.ReversalOf == nil || *item.ReversalOf == "" {
			t.Fatalf("reversal %s lacks reversalOf", item.ID)
		}
		links[item.ID] = *item.ReversalOf
	}
	if links[expenseReversal.ID] != reversedExpense.ID || links[paymentReversal.ID] != cardPayment.ID {
		t.Fatalf("unexpected reversal links: %v", links)
	}
	checkDetailLink := func(originalID, reversalID string) {
		t.Helper()
		w := send("GET", base+"/"+originalID, tokenA, "", "")
		check(w, 200, "")
		var item transactions.Movement
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		if item.ReversedBy == nil || *item.ReversedBy != reversalID || item.ReversalOf != nil {
			t.Fatalf("original %s reversedBy = %v, want %s", originalID, item.ReversedBy, reversalID)
		}
	}
	checkDetailLink(reversedExpense.ID, expenseReversal.ID)
	checkDetailLink(cardPayment.ID, paymentReversal.ID)
	if reversedExpense.CategoryID == nil || *reversedExpense.CategoryID != expenseCategory {
		t.Fatal("original category was not preserved")
	}
	var listedOriginal transactions.Movement
	for _, item := range checkList("accountId="+bank, expected(func(m transactions.Movement) bool { return containsAccount(m, bank) })).Transactions {
		if item.ID == reversedExpense.ID {
			listedOriginal = item
		}
	}
	if listedOriginal.ReversedBy == nil || *listedOriginal.ReversedBy != expenseReversal.ID {
		t.Fatal("history omitted reversedBy on the original movement")
	}

	// Keyset pagination with filters covers equal dates without duplicates or gaps.
	paginate := func(query string, limit int) []string {
		t.Helper()
		var got []string
		cursor := ""
		for page := 0; ; page++ {
			if page > len(history)+2 {
				t.Fatal("pagination did not advance")
			}
			fullQuery := query + "&limit=" + strconv.Itoa(limit)
			if cursor != "" {
				fullQuery += "&cursor=" + cursor
			}
			pageData, _ := fetch(spaceA, tokenA, fullQuery)
			got = append(got, idsOf(pageData)...)
			if pageData.NextCursor == nil {
				break
			}
			cursor = *pageData.NextCursor
		}
		seen := make(map[string]struct{}, len(got))
		for _, id := range got {
			if _, duplicate := seen[id]; duplicate {
				t.Fatalf("duplicate movement in pagination for %q: %s", query, id)
			}
			seen[id] = struct{}{}
		}
		return got
	}
	bankExpected := expected(func(m transactions.Movement) bool { return containsAccount(m, bank) })
	if got := paginate("accountId="+bank, 2); !slices.Equal(got, bankExpected) {
		t.Fatalf("full filtered pagination = %v, want %v", got, bankExpected)
	}
	typedExpected := expected(func(m transactions.Movement) bool { return m.Type == "INCOME" || m.Type == "EXPENSE" })
	if got := paginate("type=INCOME,EXPENSE", 1); !slices.Equal(got, typedExpected) {
		t.Fatalf("typed pagination = %v, want %v", got, typedExpected)
	}
	// Legacy unfiltered history still paginates fully.
	if got := paginate("", 3); !slices.Equal(got, all) {
		t.Fatalf("unfiltered pagination = %v, want %v", got, all)
	}

	// Cursors are bound to filters, not to the limit.
	firstPage, _ := fetch(spaceA, tokenA, "accountId="+bank+"&limit=2")
	if firstPage.NextCursor == nil {
		t.Fatal("expected a cursor for filtered page")
	}
	filteredCursor := *firstPage.NextCursor
	for _, query := range []string{
		"cursor=" + filteredCursor,
		"accountId=" + cash + "&cursor=" + filteredCursor,
		"accountId=" + bank + "&type=EXPENSE&cursor=" + filteredCursor,
		"accountId=" + bank + "&categoryId=" + expenseCategory + "&cursor=" + filteredCursor,
	} {
		check(send("GET", base+"?"+query, tokenA, "", ""), 400, "VALIDATION_FAILED")
	}
	if next, _ := fetch(spaceA, tokenA, "accountId="+bank+"&limit=5&cursor="+filteredCursor); len(next.Transactions) > 5 {
		t.Fatal("cursor with another limit returned too many rows")
	}
	// Type list order is canonical, so reordering the same set keeps the cursor valid.
	typePage, _ := fetch(spaceA, tokenA, "type=INCOME,EXPENSE&limit=1")
	if typePage.NextCursor == nil {
		t.Fatal("expected a cursor for typed page")
	}
	if w := send("GET", base+"?type=EXPENSE,INCOME&limit=1&cursor="+*typePage.NextCursor, tokenA, "", ""); w.Code != 200 {
		t.Fatalf("reordered type cursor returned %d: %s", w.Code, w.Body)
	}

	// Version 1 cursors remain valid only for the unfiltered history.
	legacyRaw := make([]byte, 17)
	legacyRaw[0] = 1
	idBytes, err := hex.DecodeString(strings.ReplaceAll(reversedExpense.ID, "-", ""))
	if err != nil {
		t.Fatal(err)
	}
	copy(legacyRaw[1:], idBytes)
	legacy := base64.RawURLEncoding.EncodeToString(legacyRaw)
	if w := send("GET", base+"?cursor="+legacy, tokenA, "", ""); w.Code != 200 {
		t.Fatalf("legacy unfiltered cursor returned %d: %s", w.Code, w.Body)
	}
	check(send("GET", base+"?type=EXPENSE&cursor="+legacy, tokenA, "", ""), 400, "VALIDATION_FAILED")

	// Invalid query parameters and filters are rejected uniformly.
	for _, query := range []string{
		"unknown=1", "limit=0", "limit=101", "limit=x", "limit=1&limit=2",
		"accountId=bad", "accountId=" + strings.ToUpper(bank), "accountId=" + bank + "&accountId=" + bank,
		"categoryId=bad", "categoryId=" + expenseCategory + "&categoryId=" + expenseCategory,
		"type=", "type=OPENING", "type=expense", "type=INCOME,", "type=INCOME,INCOME",
		"type=INCOME&type=EXPENSE", "type=INCOME,%20EXPENSE",
		"from=2026-2-01", "from=2026-02-29", "from=0000-01-01", "from=garbage", "from=2026-01-01&from=2026-01-02",
		"to=2026-13-01", "to=&limit=1", "to=2026-01-01&to=2026-01-02",
		"from=2026-02-01&to=2026-01-31", "cursor=invalid", "cursor=&limit=1",
	} {
		check(send("GET", base+"?"+query, tokenA, "", ""), 400, "VALIDATION_FAILED")
	}

	// A foreign account or category yields the same empty 200 as an unknown one:
	// no existence oracle and no other space's rows.
	emptyForeign := send("GET", base+"?accountId="+foreignBank, tokenA, "", "")
	emptyUnknown := send("GET", base+"?accountId="+missingID, tokenA, "", "")
	check(emptyForeign, 200, "")
	check(emptyUnknown, 200, "")
	if emptyForeign.Body.String() != emptyUnknown.Body.String() ||
		strings.TrimSpace(emptyForeign.Body.String()) != `{"transactions":[],"nextCursor":null}` {
		t.Fatalf("account emptiness reveals existence or returns rows: %s", emptyForeign.Body)
	}
	emptyForeignCategory := send("GET", base+"?categoryId="+foreignCategory, tokenA, "", "")
	emptyUnknownCategory := send("GET", base+"?categoryId="+missingID, tokenA, "", "")
	check(emptyForeignCategory, 200, "")
	check(emptyUnknownCategory, 200, "")
	if emptyForeignCategory.Body.String() != emptyUnknownCategory.Body.String() ||
		strings.TrimSpace(emptyForeignCategory.Body.String()) != `{"transactions":[],"nextCursor":null}` {
		t.Fatalf("category emptiness reveals existence or returns rows: %s", emptyForeignCategory.Body)
	}
	// The foreign space's own history contains its movements, proving the empty
	// result above filtered them rather than the space being empty.
	foreignPage, _ := fetch(spaceB, tokenB, "")
	if !slices.Contains(idsOf(foreignPage), foreignOne.ID) || !slices.Contains(idsOf(foreignPage), foreignTwo.ID) {
		t.Fatal("foreign space fixture missing movements")
	}
	// A cursor issued in another space is rejected even when the filter matches.
	foreignFiltered, _ := fetch(spaceB, tokenB, "accountId="+foreignBank+"&limit=1")
	if foreignFiltered.NextCursor == nil {
		t.Fatal("expected foreign cursor")
	}
	check(send("GET", base+"?accountId="+foreignBank+"&cursor="+*foreignFiltered.NextCursor, tokenA, "", ""), 400, "VALIDATION_FAILED")

	// IDOR on the space path: foreign, household, malformed and unknown spaces
	// return the same 404 body.
	var household string
	if err := migrator.QueryRow(t.Context(), `INSERT INTO amuniva.spaces(kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Historial hogar') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(t.Context(), "INSERT INTO amuniva.households(space_id, created_by_user_id) VALUES($1, $2)", household, userA); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(t.Context(), `INSERT INTO amuniva.space_memberships(space_id, space_kind, user_id, role)
		VALUES($1, 'HOUSEHOLD', $2, 'ADMIN')`, household, userA); err != nil {
		t.Fatal(err)
	}
	missing := send("GET", path(missingID), tokenA, "", "")
	check(missing, 404, "NOT_FOUND")
	for _, space := range []string{spaceB, household, "malformed", strings.ToUpper(spaceA)} {
		w := send("GET", path(space), tokenA, "", "")
		check(w, 404, "NOT_FOUND")
		if w.Body.String() != missing.Body.String() {
			t.Fatalf("space %q returned a non-uniform 404: %s", space, w.Body)
		}
	}
	// The owner of the other space only sees its own movements.
	foreignQuery, _ := fetch(spaceB, tokenB, "accountId="+foreignBank)
	foreignIDs := idsOf(foreignQuery)
	if !slices.Contains(foreignIDs, foreignOne.ID) || !slices.Contains(foreignIDs, foreignTwo.ID) {
		t.Fatalf("foreign account filter missed its movements: %v", foreignIDs)
	}
	if slices.Contains(foreignIDs, expense1.ID) || slices.Contains(foreignIDs, income1.ID) {
		t.Fatal("foreign space list leaked movements from the personal space")
	}
}
