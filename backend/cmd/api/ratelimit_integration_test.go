//go:build integration

package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

func (f obligationFixture) createReminderObligationForUser(user budgetUser, key, name string) planning.Obligation {
	f.t.Helper()
	body := fmt.Sprintf(`{"name":%q,"expectedAmount":"15","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":12},"startDate":"2026-12-12","endDate":"2026-12-12","reminderDays":2,"reminderEnabled":true}`, name)
	w := f.send("POST", user.path()+"/obligations", user.token, key, body)
	f.check(w, 201, "")
	return decodeBudgetFixture[planning.Obligation](f.t, w)
}

func TestRateLimitAuthenticatedReminderMutations(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	other := f.register()
	obligation := f.createReminderObligation("own", "Own", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	otherObligation := f.createReminderObligationForUser(other, "other", "Other")
	occurrence := f.occurrenceFor(obligation.ID, "2026-12-12")
	otherOccurrence := f.occurrenceForUser(other, otherObligation.ID, "2026-12-12")

	for range 30 {
		f.check(f.request("POST", "/reminders/"+occurrence.ID+"/dismiss", "", ""), 204, "")
	}
	var auditsBefore, auditsAfter int
	var snapshotBefore, snapshotAfter string
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT to_jsonb(v)::text FROM amuniva.obligation_occurrences v
		WHERE space_id = $1 AND public_id = $2`, f.user.space, occurrence.ID).Scan(&snapshotBefore); err != nil {
		t.Fatal(err)
	}
	w := f.request("POST", "/reminders/"+occurrence.ID+"/dismiss", "", "")
	f.check(w, 429, "RATE_LIMITED")
	if retry, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || retry < 1 {
		t.Fatalf("missing or invalid Retry-After: %q", w.Header().Get("Retry-After"))
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT to_jsonb(v)::text FROM amuniva.obligation_occurrences v
		WHERE space_id = $1 AND public_id = $2`, f.user.space, occurrence.ID).Scan(&snapshotAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore || snapshotAfter != snapshotBefore {
		t.Fatalf("rejected request changed state: audits %d -> %d, occurrence changed=%t", auditsBefore, auditsAfter, snapshotBefore != snapshotAfter)
	}
	// Another authenticated user has an independent bucket.
	f.check(f.send("POST", other.path()+"/reminders/"+otherOccurrence.ID+"/dismiss", other.token, "", ""), 204, "")
	// After the one-minute window the original user recovers.
	clock = clock.Add(time.Minute)
	f.check(f.request("POST", "/reminders/"+occurrence.ID+"/dismiss", "", ""), 204, "")
}

func TestRateLimitAuthenticatedObligationMutations(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	other := f.register()
	obligation := f.createReminderObligation("rate-own", "Rate Own", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	otherObligation := f.createReminderObligationForUser(other, "rate-other", "Rate Other")
	// The creation consumed one of the 60 obligation mutation slots.
	for range 59 {
		f.check(f.request("PATCH", "/obligations/"+obligation.ID, "", `{}`), 204, "")
	}
	var auditsBefore, auditsAfter int
	var snapshotBefore, snapshotAfter string
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.QueryRow(t.Context(), `SELECT to_jsonb(o)::text FROM amuniva.obligations o
		WHERE space_id = $1 AND public_id = $2`, f.user.space, obligation.ID).Scan(&snapshotBefore); err != nil {
		t.Fatal(err)
	}
	w := f.request("PATCH", "/obligations/"+obligation.ID, "", `{"name":"Changed"}`)
	f.check(w, 429, "RATE_LIMITED")
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("429 missing Retry-After")
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.QueryRow(t.Context(), `SELECT to_jsonb(o)::text FROM amuniva.obligations o
		WHERE space_id = $1 AND public_id = $2`, f.user.space, obligation.ID).Scan(&snapshotAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore || snapshotAfter != snapshotBefore || strings.Contains(snapshotAfter, "Changed") {
		t.Fatalf("rejected request changed state: audits %d -> %d", auditsBefore, auditsAfter)
	}
	// User B is not affected by user A's exhausted quota.
	f.check(f.send("PATCH", other.path()+"/obligations/"+otherObligation.ID, other.token, "", `{"name":"Other changed"}`), 204, "")
	// The window resets after one minute.
	clock = clock.Add(time.Minute)
	f.check(f.request("PATCH", "/obligations/"+obligation.ID, "", `{"name":"Changed"}`), 204, "")
	var name string
	if err := f.runtime.QueryRow(t.Context(), `SELECT name FROM amuniva.obligations WHERE public_id = $1`, obligation.ID).Scan(&name); err != nil || name != "Changed" {
		t.Fatalf("updated name = %q, %v", name, err)
	}
}

func TestRateLimitMovementMetadataPatch(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	movement := f.movement(f.user, "metadata-limit", "EXPENSE", bank, "", "", "10", "2026-12-10")
	detailPath := f.user.path() + "/transactions/" + movement.ID
	for range 60 {
		w := f.send("PATCH", detailPath, f.user.token, "", `{}`)
		if w.Code != 400 {
			t.Fatalf("invalid metadata patch status = %d, want 400", w.Code)
		}
	}
	before := f.send("GET", detailPath, f.user.token, "", "")
	f.check(before, 200, "")
	var auditsBefore int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	rejected := f.send("PATCH", detailPath, f.user.token, "", `{"description":"Changed"}`)
	f.check(rejected, 429, "RATE_LIMITED")
	if rejected.Header().Get("Retry-After") == "" {
		t.Fatal("429 missing Retry-After")
	}
	after := f.send("GET", detailPath, f.user.token, "", "")
	f.check(after, 200, "")
	if after.Body.String() != before.Body.String() || strings.Contains(after.Body.String(), "Changed") {
		t.Fatal("rejected metadata patch changed the movement")
	}
	var auditsAfter int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore {
		t.Fatalf("rejected metadata patch wrote audits: %d -> %d", auditsBefore, auditsAfter)
	}
}

func sendWithOrigin(f budgetFixture, method, path, token, origin, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Request-ID", "budget-fixture")
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Cookie", "__Host-amuniva_session="+token)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func (f budgetFixture) auditCount(space string) int {
	f.t.Helper()
	var count int
	if err := f.runtime.QueryRow(f.t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, space).Scan(&count); err != nil {
		f.t.Fatal(err)
	}
	return count
}

func TestAuthenticatedMutationRoutesHaveUserRateLimit(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	const dummyID = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1"
	render := func(pattern string) string {
		path := strings.ReplaceAll(pattern, "{spaceId}", f.user.space)
		for _, placeholder := range []string{"{sessionId}", "{accountId}", "{transactionId}", "{obligationId}", "{occurrenceId}", "{budgetId}", "{categoryId}", "{goalId}", "{contributionId}", "{memberId}", "{invitationId}", "{expenseId}", "{reimbursementId}", "{householdId}"} {
			path = strings.ReplaceAll(path, placeholder, dummyID)
		}
		return path
	}
	type route struct{ method, path string }
	type group struct {
		limit                            int
		exhaustMethod, exhaustPath, body string
		routes                           []route
	}
	cfg := contractConfig()
	cfg.AllowedOrigin = budgetOrigin
	cfg.Billing = config.Billing{Enabled: true, Simulator: true}
	cfg.PlanLimitsEnforced = true
	f.handler = newServerWithMovementClock(cfg, slog.New(slog.DiscardHandler), f.runtime, func() time.Time { return clock }).Handler
	groups := map[string]group{
		"checkout":       {limit: 6, exhaustMethod: "POST", exhaustPath: plusPath + "/checkout", body: "{}", routes: []route{{"POST", plusPath + "/checkout"}}},
		"payment-return": {limit: 15, exhaustMethod: "POST", exhaustPath: plusPath + "/return", body: "{}", routes: []route{{"POST", plusPath + "/return"}}},
		"ledger": {
			limit: 60, exhaustMethod: "POST", exhaustPath: "/api/v1/spaces/{spaceId}/transactions", body: "{}",
			routes: []route{
				{"POST", "/api/v1/spaces/{spaceId}/accounts"},
				{"PATCH", "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan/payments"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/loan/disbursements"},
				{"PATCH", "/api/v1/spaces/{spaceId}/accounts/{accountId}/receivable"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/collections"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/lendings"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/opening-balance-correction"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment"},
				{"POST", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/loan-payment"},
				{"POST", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/card-payment"},
				{"POST", "/api/v1/spaces/{spaceId}/transactions"},
				{"POST", "/api/v1/spaces/{spaceId}/shared-expenses"},
				{"POST", "/api/v1/spaces/{spaceId}/household-goals/{goalId}/uses"},
				{"POST", "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/commands"},
				{"POST", "/api/v1/spaces/{spaceId}/reimbursements"},
				{"POST", "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/gift"},
				{"POST", "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/adjustments"},
				{"POST", "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/replacements"},
				{"POST", "/api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-gift"},
				{"POST", "/api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-void"},
				{"POST", "/api/v1/spaces/{spaceId}/reimbursements/{reimbursementId}/commands"},
				{"POST", "/api/v1/me/household-balances/{householdId}/reimbursements"},
				{"POST", "/api/v1/me/household-balances/{householdId}/reimbursements/{reimbursementId}/commands"},
				{"POST", "/api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases"},
			},
		},
		"account-security": {
			limit: 10, exhaustMethod: "POST", exhaustPath: "/api/v1/me/password", body: "{}",
			routes: []route{
				{"POST", "/api/v1/me/export"},
				{"POST", "/api/v1/me/password"},
				{"POST", "/api/v1/me/deletion"},
				{"POST", "/api/v1/me/totp/setup"},
				{"POST", "/api/v1/me/totp/confirm"},
				{"POST", "/api/v1/me/totp/regenerate"},
				{"POST", "/api/v1/me/totp/disable"},

				{"POST", "/api/v1/me/email-change"},
				{"POST", "/api/v1/me/email-change/confirm"},
			},
		},
		"general": {
			limit: 60, exhaustMethod: "PATCH", exhaustPath: "/api/v1/me/profile", body: "{}",
			routes: []route{
				{"POST", "/api/v1/auth/logout-all"},
				{"POST", "/api/v1/me/legal-acceptance"},
				{"PATCH", "/api/v1/me/profile"},
				{"POST", "/api/v1/me/sessions/revoke-others"},
				{"DELETE", "/api/v1/me/sessions/{sessionId}"},
				{"POST", "/api/v1/households"},
				{"PUT", "/api/v1/spaces/{spaceId}/shared-expenses/default-split"},
				{"PATCH", "/api/v1/spaces/{spaceId}"},
				{"PATCH", "/api/v1/spaces/{spaceId}/members/{memberId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/members/{memberId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/membership"},
				{"PATCH", "/api/v1/spaces/{spaceId}/accounts/{accountId}"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/archive"},
				{"POST", "/api/v1/spaces/{spaceId}/accounts/{accountId}/reactivate"},
				{"PATCH", "/api/v1/spaces/{spaceId}/transactions/{transactionId}"},
				{"POST", "/api/v1/spaces/{spaceId}/goals"},
				{"POST", "/api/v1/spaces/{spaceId}/household-goals"},
				{"PUT", "/api/v1/spaces/{spaceId}/household-goals/{goalId}"},
				{"POST", "/api/v1/spaces/{spaceId}/household-goals/{goalId}/contributions"},
				{"PATCH", "/api/v1/spaces/{spaceId}/goals/{goalId}"},
				{"POST", "/api/v1/spaces/{spaceId}/goals/{goalId}/contributions"},
				{"POST", "/api/v1/spaces/{spaceId}/goals/{goalId}/uses"},
				{"POST", "/api/v1/spaces/{spaceId}/goals/{goalId}/contributions/{contributionId}/void"},
				{"POST", "/api/v1/spaces/{spaceId}/household-budgets"},
				{"PATCH", "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}"},
				{"PUT", "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}/allocations/{categoryId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}/allocations/{categoryId}"},
				{"PUT", "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}/expenses/{expenseId}"},
				{"POST", "/api/v1/spaces/{spaceId}/event-budgets"},
				{"PUT", "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}"},
				{"PUT", "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}/movements/{transactionId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/event-budgets/{budgetId}/movements/{transactionId}"},
				{"POST", "/api/v1/spaces/{spaceId}/budgets"},
				{"PATCH", "/api/v1/spaces/{spaceId}/budgets/{budgetId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/budgets/{budgetId}"},
				{"PUT", "/api/v1/spaces/{spaceId}/budgets/{budgetId}/allocations/{categoryId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/budgets/{budgetId}/allocations/{categoryId}"},
				{"POST", "/api/v1/spaces/{spaceId}/invitations"},
				{"POST", "/api/v1/spaces/{spaceId}/invitations/{invitationId}/resend"},
				{"DELETE", "/api/v1/spaces/{spaceId}/invitations/{invitationId}"},
				{"POST", "/api/v1/household-invitations/{invitationId}/accept"},
				{"POST", "/api/v1/household-invitations/{invitationId}/decline"},
			},
		},
		"obligations": {
			limit: 60, exhaustMethod: "POST", exhaustPath: "/api/v1/spaces/{spaceId}/obligations", body: "{}",
			routes: []route{
				{"POST", "/api/v1/spaces/{spaceId}/obligations"},
				{"PATCH", "/api/v1/spaces/{spaceId}/obligations/{obligationId}"},
				{"DELETE", "/api/v1/spaces/{spaceId}/obligations/{obligationId}"},
				{"PATCH", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}"},
				{"POST", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/link"},
				{"DELETE", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/link"},
				{"POST", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/pay"},
				{"POST", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/skip"},
				{"DELETE", "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/skip"},
			},
		},
		"reminders": {
			limit: 30, exhaustMethod: "POST", exhaustPath: "/api/v1/spaces/{spaceId}/reminders/{occurrenceId}/dismiss", body: "{}",
			routes: []route{
				{"POST", "/api/v1/spaces/{spaceId}/reminders/{occurrenceId}/dismiss"},
				{"POST", "/api/v1/spaces/{spaceId}/reminders/{occurrenceId}/snooze"},
				{"POST", "/api/v1/household-invitations/preview"},
				{"POST", "/api/v1/household-invitations/accept"},
				{"POST", "/api/v1/household-invitations/decline"},
			},
		},
	}
	// The route table must cover every session mutation from OpenAPI; the
	// resend route is checked separately because it keeps its identity limiter.
	const resendKey = "POST /api/v1/auth/email-verification/resend"
	covered := map[string]bool{resendKey: true}
	for name, g := range groups {
		for _, r := range g.routes {
			covered[r.method+" "+r.path] = true
		}
		for range g.limit {
			w := f.send(g.exhaustMethod, render(g.exhaustPath), f.user.token, "", g.body)
			if w.Code == 429 {
				t.Fatalf("%s group limited before %d requests: %s", name, g.limit+1, w.Body)
			}
		}
		limited := f.send(g.exhaustMethod, render(g.exhaustPath), f.user.token, "", g.body)
		f.check(limited, 429, "RATE_LIMITED")
		if limited.Header().Get("Retry-After") == "" {
			t.Fatalf("%s group 429 missing Retry-After", name)
		}
		for _, r := range g.routes {
			w := f.send(r.method, render(r.path), f.user.token, "", "{}")
			f.check(w, 429, "RATE_LIMITED")
			if w.Header().Get("Retry-After") == "" {
				t.Fatalf("%s %s 429 missing Retry-After", r.method, r.path)
			}
		}
	}
	for _, route := range readOpenAPISessionMutations(t, false) {
		key := route.Method + " " + route.Path
		if !covered[key] {
			t.Fatalf("session mutation %s is not covered by a rate-limit group", key)
		}
	}
	// The authenticated resend route keeps its existing identity session/IP limiter.
	for range 20 {
		w := f.send("POST", "/api/v1/auth/email-verification/resend", f.user.token, "", "{}")
		if w.Code != 202 {
			t.Fatalf("resend status = %d, want 202: %s", w.Code, w.Body)
		}
	}
	resendLimited := f.send("POST", "/api/v1/auth/email-verification/resend", f.user.token, "", "{}")
	f.check(resendLimited, 429, "RATE_LIMITED")
}

func TestSameOriginRunsBeforeUserRateLimit(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	const dummyID = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1"
	routes := []struct {
		name, method, path, body string
	}{
		{"profile", "PATCH", "/api/v1/me/profile", "{}"},
		{"household", "POST", "/api/v1/households", "{}"},
		{"household rename", "PATCH", f.user.path(), "{}"},
		{"obligations", "POST", f.user.path() + "/obligations", "{}"},
		{"transactions", "POST", f.user.path() + "/transactions", "{}"},
		{"installment", "POST", f.user.path() + "/accounts/" + dummyID + "/installment-purchases", "{}"},
		{"accounts", "PATCH", f.user.path() + "/accounts/" + dummyID, "{}"},
		{"receivable", "PATCH", f.user.path() + "/accounts/" + dummyID + "/receivable", "{}"},
		{"receivable-collection", "POST", f.user.path() + "/accounts/" + dummyID + "/receivable/collections", "{}"},
		{"receivable-lending", "POST", f.user.path() + "/accounts/" + dummyID + "/receivable/lendings", "{}"},
		{"loan-payment", "POST", f.user.path() + "/obligation-occurrences/" + dummyID + "/loan-payment", "{}"},
		{"card-payment", "POST", f.user.path() + "/obligation-occurrences/" + dummyID + "/card-payment", "{}"},
	}
	for _, tc := range routes {
		t.Run(tc.name, func(t *testing.T) {
			for range 10 {
				w := sendWithOrigin(base, tc.method, tc.path, f.user.token, "https://evil.example.test", "", tc.body)
				if w.Code != 403 || !strings.Contains(w.Body.String(), "FORBIDDEN_ORIGIN") {
					t.Fatalf("cross-origin status = %d: %s", w.Code, w.Body)
				}
			}
			for i := range 60 {
				w := f.send(tc.method, tc.path, f.user.token, "", tc.body)
				if w.Code == 429 {
					t.Fatalf("legitimate request %d rejected after cross-origin requests: %s", i+1, w.Body)
				}
			}
			w := f.send(tc.method, tc.path, f.user.token, "", tc.body)
			f.check(w, 429, "RATE_LIMITED")
			clock = clock.Add(time.Minute)
		})
	}
}

func TestLedgerMutationsRateLimitedWithoutWrites(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })

	t.Run("create transaction", func(t *testing.T) {
		f := obligationFixture{base, base.register()}
		bank := f.account(f.user, "BANK", "0")
		beforeLedger := f.ledgerSnapshot()
		auditsBefore := base.auditCount(f.user.space)
		// Account creation above used one ledger mutation slot.
		for range 59 {
			w := f.request("POST", "/transactions", "", "{}")
			if w.Code != 400 {
				t.Fatalf("invalid transaction status = %d, want 400: %s", w.Code, w.Body)
			}
		}
		body := fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"amount":"10","effectiveDate":"2026-12-10"}`, bank)
		w := f.request("POST", "/transactions", "tx-create-limit", body)
		f.check(w, 429, "RATE_LIMITED")
		if w.Header().Get("Retry-After") == "" {
			t.Fatal("429 missing Retry-After")
		}
		if after := f.ledgerSnapshot(); after != beforeLedger {
			t.Fatalf("rejected transaction wrote ledger: %v -> %v", beforeLedger, after)
		}
		if after := base.auditCount(f.user.space); after != auditsBefore {
			t.Fatalf("rejected transaction wrote audit: %d -> %d", auditsBefore, after)
		}
	})

	t.Run("reverse transaction", func(t *testing.T) {
		f := obligationFixture{base, base.register()}
		bank := f.account(f.user, "BANK", "100")
		movement := f.movement(f.user, "reversal-target", "EXPENSE", bank, "", "", "10", "2026-12-10")
		beforeLedger := f.ledgerSnapshot()
		auditsBefore := base.auditCount(f.user.space)
		// Account creation and movement creation used two ledger slots.
		for range 58 {
			w := f.request("POST", "/transactions", "", "{}")
			if w.Code != 400 {
				t.Fatalf("invalid transaction status = %d, want 400: %s", w.Code, w.Body)
			}
		}
		w := f.request("POST", "/transactions/"+movement.ID+"/reversal", "reverse-limit", "")
		f.check(w, 429, "RATE_LIMITED")
		if w.Header().Get("Retry-After") == "" {
			t.Fatal("429 missing Retry-After")
		}
		if after := f.ledgerSnapshot(); after != beforeLedger {
			t.Fatalf("rejected reversal wrote ledger: %v -> %v", beforeLedger, after)
		}
		if after := base.auditCount(f.user.space); after != auditsBefore {
			t.Fatalf("rejected reversal wrote audit: %d -> %d", auditsBefore, after)
		}
	})
}

func TestAccountSecurityIPLimitAndOwnership(t *testing.T) {
	f := newBudgetFixture(t)
	first, second, third := f.register(), f.register(), f.register()
	const path = "/api/v1/me/sessions"
	list := f.send("GET", path, first.token, "", "")
	f.check(list, 200, "")
	var sessions []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &sessions); err != nil || len(sessions) != 1 || sessions[0].ID == "" || strings.Contains(list.Body.String(), first.token) {
		t.Fatal("invalid session response")
	}
	target := path + "/" + sessions[0].ID
	f.check(f.send("DELETE", target, second.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", path, first.token, "", ""), 200, "")
	for _, user := range []budgetUser{first, second} {
		for range 10 {
			f.check(f.send("POST", "/api/v1/me/email-change/confirm", user.token, "", `{"token":"invalid"}`), 400, "INVALID_TOKEN")
		}
	}
	limited := f.send("POST", "/api/v1/me/password", third.token, "change", "{}")
	f.check(limited, 429, "RATE_LIMITED")
	if limited.Header().Get("Retry-After") == "" {
		t.Fatal("missing retry delay")
	}
	f.check(f.send("DELETE", target, first.token, "", ""), 204, "")
	f.check(f.send("GET", path, first.token, "", ""), 401, "UNAUTHENTICATED")
}
