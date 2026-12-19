//go:build integration

package main

import (
	"fmt"
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const privacySpacePrefix = "/api/v1/spaces/"
const privacyMissingID = "00000000-0000-7000-8000-000000000001"

type privacyScope string

const (
	personal  privacyScope = "PERSONAL"
	household privacyScope = "HOUSEHOLD"
	both      privacyScope = "PERSONAL/HOUSEHOLD"
)

// Keep this inventory in sync with the contract and the matrix in docs/08.
var privacyRoutes = map[string]privacyScope{
	"GET ":                        both,
	"PATCH ":                      household,
	"GET /members":                household,
	"PATCH /members/{memberId}":   household,
	"DELETE /members/{memberId}":  household,
	"GET /categories":             personal,
	"GET /accounts":               personal,
	"POST /accounts":              personal,
	"GET /accounts/{accountId}":   personal,
	"PATCH /accounts/{accountId}": personal,
	"POST /accounts/{accountId}/opening-balance-correction": personal,
	"POST /accounts/{accountId}/balance-adjustment":         personal,
	"POST /accounts/{accountId}/archive":                    personal,
	"POST /accounts/{accountId}/reactivate":                 personal,
	"GET /accounts/{accountId}/installment-purchases":       personal,
	"POST /accounts/{accountId}/installment-purchases":      personal,
	"GET /accounts/{accountId}/loan":                        personal,
	"PATCH /accounts/{accountId}/loan":                      personal,
	"GET /accounts/{accountId}/loan/suggestion":             personal,
	"GET /accounts/{accountId}/loan/schedule":               personal,
	"POST /accounts/{accountId}/loan/payments":              personal,
	"POST /accounts/{accountId}/loan/disbursements":         personal,
	"GET /accounts/{accountId}/receivable":                  personal,
	"PATCH /accounts/{accountId}/receivable":                personal,
	"POST /accounts/{accountId}/receivable/collections":     personal,
	"POST /accounts/{accountId}/receivable/lendings":        personal,
	"GET /transactions":                                     personal,
	"POST /transactions":                                    personal,
	"GET /transactions/{transactionId}":                     personal,
	"PATCH /transactions/{transactionId}":                   personal,
	"POST /transactions/{transactionId}/reversal":           personal,
	"GET /budgets":                                             personal,
	"POST /budgets":                                            personal,
	"GET /budgets/{budgetId}":                                  personal,
	"PATCH /budgets/{budgetId}":                                personal,
	"DELETE /budgets/{budgetId}":                               personal,
	"PUT /budgets/{budgetId}/allocations/{categoryId}":         personal,
	"DELETE /budgets/{budgetId}/allocations/{categoryId}":      personal,
	"GET /obligations":                                         personal,
	"POST /obligations":                                        personal,
	"GET /obligations/{obligationId}":                          personal,
	"PATCH /obligations/{obligationId}":                        personal,
	"DELETE /obligations/{obligationId}":                       personal,
	"GET /obligation-occurrences":                              personal,
	"PATCH /obligation-occurrences/{occurrenceId}":             personal,
	"POST /obligation-occurrences/{occurrenceId}/link":         personal,
	"DELETE /obligation-occurrences/{occurrenceId}/link":       personal,
	"POST /obligation-occurrences/{occurrenceId}/pay":          personal,
	"POST /obligation-occurrences/{occurrenceId}/loan-payment": personal,
	"POST /obligation-occurrences/{occurrenceId}/card-payment": personal,
	"POST /obligation-occurrences/{occurrenceId}/skip":         personal,
	"DELETE /obligation-occurrences/{occurrenceId}/skip":       personal,
	"GET /reminders":                                           personal,
	"POST /reminders/{occurrenceId}/dismiss":                   personal,
	"POST /reminders/{occurrenceId}/snooze":                    personal,
	"GET /goals":                                               personal,
	"POST /goals":                                              personal,
	"GET /goals/{goalId}":                                      personal,
	"PATCH /goals/{goalId}":                                    personal,
	"GET /goals/{goalId}/contributions":                        personal,
	"POST /goals/{goalId}/contributions":                       personal,
	"POST /goals/{goalId}/contributions/{contributionId}/void": personal,
	"GET /invitations":                                         household,
	"POST /invitations":                                        household,
	"DELETE /invitations/{invitationId}":                       household,
	"POST /invitations/{invitationId}/resend":                  household,
}

type privacyData struct {
	user    budgetUser
	ids     map[string]string
	private []string
}

func seedPrivacyData(t *testing.T, f budgetFixture, user budgetUser, label, amount string) privacyData {
	t.Helper()
	data := privacyData{user: user, ids: make(map[string]string)}
	name, note := "Private account "+label, "Private movement note "+label
	data.private = []string{name, note, amount + ".00", "Private goal " + label, "Private creditor " + label, user.space}
	var email string
	if err := f.owner.QueryRow(t.Context(), "SELECT email FROM amuniva.users WHERE id = $1", user.user).Scan(&email); err != nil {
		t.Fatal(err)
	}
	data.private = append(data.private, email)
	create := func(path, key, body string) string {
		t.Helper()
		w := f.send("POST", user.path()+path, user.token, key, body)
		f.check(w, 201, "")
		return decodeBudgetFixture[struct{ ID string }](t, w).ID
	}
	data.ids["accountId"] = create("/accounts", "private-bank", fmt.Sprintf(`{"type":"BANK","name":%q,"openingBalance":"1000000"}`, name))
	data.ids["card"] = f.account(user, "CREDIT_CARD", "0")
	data.ids["loan"] = f.createLoanAccount(user, "private-loan", loanAccountBody("LOAN", "1200", "Private creditor "+label, "1200",
		`"annualRate":"12","termMonths":12,"installment":"110","paymentDay":15,"startDate":"2026-11-01"`)).ID
	data.ids["receivable"] = f.createReceivable(user, "private-receivable", receivableBody("Receivable "+label, "12", "Debtor "+label, "12")).ID
	data.ids["categoryId"] = f.category(user, "EXPENSE", 0)
	data.ids["transactionId"] = create("/transactions", "private-expense", fmt.Sprintf(
		`{"type":"EXPENSE","accountId":%q,"categoryId":%q,"amount":%q,"effectiveDate":"2026-11-30","description":%q}`,
		data.ids["accountId"], data.ids["categoryId"], amount, note))
	data.ids["budgetId"] = f.create(user, "private-budget", `{"period":"2026-11","totalLimit":"990000"}`).ID
	data.ids["goalId"] = create("/goals", "private-goal", fmt.Sprintf(`{"name":%q,"target":"100","note":%q}`, "Private goal "+label, "Private goal note "+label))
	data.ids["contributionId"] = create("/goals/"+data.ids["goalId"]+"/contributions", "private-contribution", goalContributionBody("CONTRIBUTION", "7"))
	obligations := obligationFixture{budgetFixture: f, user: user}
	data.ids["obligationId"] = obligations.createWeekly("private-obligation").ID
	occurrences := obligations.occurrences()
	if len(occurrences) == 0 {
		t.Fatal("fixture lacks occurrences")
	}
	data.ids["occurrenceId"] = occurrences[0].ID
	for _, id := range data.ids {
		data.private = append(data.private, id)
	}
	return data
}

func privacySuffix(path string, ids map[string]string) string {
	account := ids["accountId"]
	switch {
	case strings.Contains(path, "/loan"):
		if strings.HasPrefix(path, "/accounts/") {
			account = ids["loan"]
		}
	case strings.Contains(path, "/receivable"):
		account = ids["receivable"]
	case strings.Contains(path, "/installment-purchases"):
		account = ids["card"]
	}
	path = strings.ReplaceAll(path, "{accountId}", account)
	for key, id := range ids {
		path = strings.ReplaceAll(path, "{"+key+"}", id)
	}
	switch {
	case path == "/budgets":
		return path + "?from=2026-11&to=2026-12"
	case path == "/obligation-occurrences":
		return occurrenceRange
	case strings.HasSuffix(path, "/loan/suggestion"):
		return path + "?date=2026-12-10"
	default:
		return path
	}
}

func privacyBody(route string) string {
	switch route {
	case "PATCH ", "PATCH /accounts/{accountId}", "PATCH /goals/{goalId}", "PATCH /obligations/{obligationId}":
		return `{"name":"Denied change"}`
	case "PATCH /transactions/{transactionId}":
		return `{"description":"Denied change"}`
	case "PATCH /budgets/{budgetId}":
		return `{"totalLimit":"123"}`
	case "PATCH /members/{memberId}":
		return `{"role":"MEMBER"}`
	case "POST /invitations":
		return `{"email":"invitations-privacy@example.test"}`
	case "POST /accounts":
		return `{"type":"BANK","name":"Denied account","openingBalance":"123"}`
	case "POST /budgets":
		return `{"period":"2027-01","totalLimit":"123"}`
	case "POST /goals":
		return `{"name":"Denied goal","target":"123"}`
	case "POST /obligations":
		return `{"name":"Denied obligation","expectedAmount":"123","recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":1},"startDate":"2026-11-30"}`
	default:
		return ""
	}
}

func checkPrivacySentinels(t *testing.T, w *httptest.ResponseRecorder, private []string) {
	t.Helper()
	for _, sentinel := range private {
		if strings.Contains(w.Body.String(), sentinel) {
			t.Errorf("HTTP %d exposed private fixture value %q", w.Code, sentinel)
		}
	}
}

func checkPrivacy404(t *testing.T, f budgetFixture, actual, missing *httptest.ResponseRecorder) {
	t.Helper()
	f.check(missing, 404, "NOT_FOUND")
	f.check(actual, 404, "NOT_FOUND")
	if actual.Body.String() != missing.Body.String() {
		t.Errorf("404 body differs from missing resource: %q vs %q", actual.Body, missing.Body)
	}
}

func checkPrivacySpaces(t *testing.T, f budgetFixture, member privacyData, private, wantIDs []string) {
	t.Helper()
	w := f.send("GET", "/api/v1/spaces", member.user.token, "", "")
	f.check(w, 200, "")
	checkPrivacySentinels(t, w, private)
	var ids []string
	for _, space := range decodeBudgetFixture[[]struct{ ID string }](t, w) {
		ids = append(ids, space.ID)
	}
	slices.Sort(ids)
	slices.Sort(wantIDs)
	if !slices.Equal(ids, wantIDs) {
		t.Errorf("active spaces: got %v, want %v", ids, wantIDs)
	}
}

func TestHouseholdPrivacyMatrix(t *testing.T) {
	// The unit contract test separately checks OpenAPI against the router.
	var routes []string
	for _, route := range readOpenAPIRoutes(t) {
		method, path, _ := strings.Cut(route, " ")
		suffix, scoped := strings.CutPrefix(path, privacySpacePrefix+"{spaceId}")
		if scoped {
			routes = append(routes, method+" "+suffix)
		}
	}
	slices.Sort(routes)
	if len(routes) != len(privacyRoutes) {
		t.Fatalf("privacy matrix has %d operations, OpenAPI has %d", len(privacyRoutes), len(routes))
	}
	for _, route := range routes {
		if _, ok := privacyRoutes[route]; !ok {
			t.Fatalf("unclassified operation %s", route)
		}
	}

	f := newBudgetFixture(t)
	a := seedPrivacyData(t, f, f.register(), "Alpha", "712345")
	b := seedPrivacyData(t, f, f.register(), "Bravo", "612345")
	c := f.register()
	home := createHouseholdFixture(t, f, a.user, "privacy-home", `{"name":"Privacy household"}`)
	addHouseholdFixtureMember(f, home.ID, b.user.user, "MEMBER")
	createHouseholdFixture(t, f, c, "privacy-other-home", `{"name":"Other household"}`)
	const inviteEmail = "invitations-privacy@example.test"
	invitation := createInvitationFixture(t, f, a.user, home.ID, "privacy-invite", inviteEmail)
	a.ids["memberId"], a.ids["invitationId"] = a.user.user, invitation["id"].(string)
	private := append(slices.Clone(a.private), b.private...)
	checkPrivacySpaces(t, f, b, a.private, []string{b.user.space, home.ID})

	summaryA := privacyReadPersonal(t, f, routes, a, b.private)
	summaryB := privacyReadPersonal(t, f, routes, b, a.private)
	recordExpense := func(actor privacyData, amount string) {
		f.movement(actor.user, "additional-expense", "EXPENSE", actor.ids["accountId"], "", actor.ids["categoryId"], amount, "2026-11-30")
	}
	recordExpense(b, "2345")
	assertPrivacySummary(t, privacyReadPersonal(t, f, routes, a, b.private), summaryA)
	changedB := privacyReadPersonal(t, f, routes, b, a.private)
	assertPrivacyTotalsChanged(t, changedB, summaryB, b)
	recordExpense(a, "3456")
	assertPrivacySummary(t, privacyReadPersonal(t, f, routes, b, a.private), changedB)
	assertPrivacyTotalsChanged(t, privacyReadPersonal(t, f, routes, a, b.private), summaryA, a)

	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			f := f
			f.t = t
			method, path, _ := strings.Cut(route, " ")
			suffix, body := privacySuffix(path, a.ids), privacyBody(route)
			send := func(actor budgetUser, spaceID string) *httptest.ResponseRecorder {
				w := f.send(method, privacySpacePrefix+spaceID+suffix, actor.token, "privacy-denied", body)
				if actor == b.user {
					checkPrivacySentinels(t, w, a.private)
				}
				return w
			}
			denied := func(actor budgetUser, spaceID string) {
				checkPrivacy404(t, f, send(actor, spaceID), send(actor, privacyMissingID))
			}
			switch privacyRoutes[route] {
			case personal:
				denied(b.user, a.user.space)
				denied(a.user, home.ID)
				denied(b.user, home.ID)
				denied(c, home.ID)
				denied(c, a.user.space)
				denied(c, b.user.space)
			case household, both:
				denied(c, home.ID)
				if privacyRoutes[route] == household {
					denied(a.user, a.user.space)
				}
				switch route {
				case "GET ", "GET /members":
					w := send(b.user, home.ID)
					f.check(w, 200, "")
					checkPrivacySentinels(t, w, private)
					checkPrivacyHouseholdFields(t, w, path)
				default:
					f.check(send(b.user, home.ID), 403, "FORBIDDEN")
				}
			}
		})
	}

	testPrivacyChildIDs(t, f, a, b)
	testPrivacyRemoval(t, f, routes, a, b, home.ID)
	checkPrivacySpaces(t, f, b, append(slices.Clone(a.private), home.ID), []string{b.user.space})
	testPrivacyAdminResponses(t, f, a.user, home.ID, a.ids["invitationId"], inviteEmail, private)
}

func privacyReadPersonal(t *testing.T, f budgetFixture, routes []string, actor privacyData, private []string) map[string]string {
	t.Helper()
	responses := make(map[string]string)
	for _, route := range routes {
		method, path, _ := strings.Cut(route, " ")
		if method != "GET" || privacyRoutes[route] == household {
			continue
		}
		w := f.send(method, actor.user.path()+privacySuffix(path, actor.ids), actor.user.token, "", "")
		if w.Code != 200 {
			t.Fatalf("%s own space: got %d %s", route, w.Code, w.Body)
		}
		f.check(w, 200, "")
		checkPrivacySentinels(t, w, private)
		responses[route] = w.Body.String()
	}
	return responses
}

func assertPrivacySummary(t *testing.T, now, before map[string]string) {
	t.Helper()
	for route, body := range before {
		if now[route] != body {
			t.Errorf("%s changed after a movement in another member's space", route)
		}
	}
}

func assertPrivacyTotalsChanged(t *testing.T, now, before map[string]string, actor privacyData) {
	t.Helper()
	for _, route := range []string{"GET /accounts", "GET /transactions", "GET /budgets/{budgetId}"} {
		if now[route] == before[route] {
			t.Errorf("%s did not change after a movement in the space", route)
		}
	}
	if !strings.Contains(now["GET /accounts"], actor.private[0]) || !strings.Contains(now["GET /transactions"], actor.private[1]) {
		t.Error("own data did not appear in the reads used by the dashboard")
	}
}

func privacyDBSnapshot(t *testing.T, f budgetFixture, a, b budgetUser) string {
	t.Helper()
	var snapshot string
	err := f.owner.QueryRow(t.Context(), `
		WITH rows AS (
			SELECT 'account' AS kind, to_jsonb(r) AS data FROM amuniva.financial_accounts r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'movement', to_jsonb(r) FROM amuniva.financial_transactions r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'journal', to_jsonb(r) FROM amuniva.journal_entries r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'posting', to_jsonb(r) FROM amuniva.journal_postings r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'balance', to_jsonb(r) FROM amuniva.ledger_account_balances r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'budget', to_jsonb(r) FROM amuniva.budgets r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'goal', to_jsonb(r) FROM amuniva.goals r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'obligation', to_jsonb(r) FROM amuniva.obligations r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'audit', to_jsonb(r) FROM amuniva.audit_events r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'idempotency', to_jsonb(r) FROM amuniva.idempotency_records r WHERE actor_user_id = ANY($2::uuid[])
		)
		SELECT jsonb_agg(jsonb_build_array(kind, data) ORDER BY kind, data)::text FROM rows`,
		[]string{a.space, b.space}, []string{a.user, b.user}).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func testPrivacyChildIDs(t *testing.T, f budgetFixture, a, b privacyData) {
	t.Helper()
	before := privacyDBSnapshot(t, f, a.user, b.user)
	for _, path := range []string{"/accounts/{accountId}", "/transactions/{transactionId}", "/goals/{goalId}", "/obligations/{obligationId}", "/budgets/{budgetId}"} {
		foreign := privacySuffix(path, a.ids)
		missing := foreign[:strings.LastIndex(foreign, "/")+1] + privacyMissingID
		for _, method := range []string{"GET", "PATCH"} {
			body := privacyBody(method + " " + path)
			w := f.send(method, b.user.path()+foreign, b.user.token, "privacy-child", body)
			checkPrivacySentinels(t, w, a.private)
			checkPrivacy404(t, f, w, f.send(method, b.user.path()+missing, b.user.token, "privacy-child", body))
		}
	}
	transfer := func(account string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"type":"TRANSFER","accountId":%q,"counterAccountId":%q,"amount":"1","effectiveDate":"2026-11-30"}`, b.ids["accountId"], account)
		return f.send("POST", b.user.path()+"/transactions", b.user.token, "privacy-child-transfer", body)
	}
	w := transfer(a.ids["accountId"])
	checkPrivacySentinels(t, w, a.private)
	checkPrivacy404(t, f, w, transfer(privacyMissingID))

	// The movement contract uses field validation for accounts in ordinary
	// expenses. Both an unknown and a foreign account must yield the same 400.
	expense := func(account string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"type":"EXPENSE","accountId":%q,"amount":"1","effectiveDate":"2026-11-30"}`, account)
		return f.send("POST", b.user.path()+"/transactions", b.user.token, "privacy-child-expense", body)
	}
	foreign, missing := expense(a.ids["accountId"]), expense(privacyMissingID)
	checkPrivacySentinels(t, foreign, a.private)
	f.check(foreign, 400, "VALIDATION_FAILED")
	f.check(missing, 400, "VALIDATION_FAILED")
	if foreign.Body.String() != missing.Body.String() {
		t.Error("expense validation disclosed whether the account exists")
	}
	if privacyDBSnapshot(t, f, a.user, b.user) != before {
		t.Error("cross-space child requests changed database state")
	}
}

func testPrivacyRemoval(t *testing.T, f budgetFixture, routes []string, a, b privacyData, home string) {
	t.Helper()
	root := privacySpacePrefix + home
	activeRead := make(chan *httptest.ResponseRecorder, 1)
	committed := make(chan struct{})
	after := make(chan []*httptest.ResponseRecorder, 1)
	var householdRoutes []string
	for _, route := range routes {
		if privacyRoutes[route] != personal {
			householdRoutes = append(householdRoutes, route)
		}
	}
	go func() {
		activeRead <- f.send("GET", root+"/members", b.user.token, "", "")
		<-committed
		responses := make([]*httptest.ResponseRecorder, 0, len(householdRoutes))
		for _, route := range householdRoutes {
			method, path, _ := strings.Cut(route, " ")
			responses = append(responses, f.send(method, root+privacySuffix(path, a.ids), b.user.token, "after-removal", privacyBody(route)))
		}
		after <- responses
	}()
	active := <-activeRead
	removal := f.send("DELETE", root+"/members/"+b.user.user, a.user.token, "", "")
	close(committed)
	responses := <-after
	f.check(active, 200, "")
	checkPrivacySentinels(t, active, a.private)
	f.check(removal, 204, "")
	var status string
	if err := f.owner.QueryRow(t.Context(), `SELECT status FROM amuniva.space_memberships WHERE space_id = $1 AND user_id = $2`, home, b.user.user).Scan(&status); err != nil || status != "REMOVED" {
		t.Fatalf("membership after removal: %q, %v", status, err)
	}
	for i, route := range householdRoutes {
		method, path, _ := strings.Cut(route, " ")
		checkPrivacySentinels(t, responses[i], a.private)
		checkPrivacy404(t, f, responses[i], f.send(method, privacySpacePrefix+privacyMissingID+privacySuffix(path, a.ids), b.user.token, "after-removal", privacyBody(route)))
	}
}

func testPrivacyAdminResponses(t *testing.T, f budgetFixture, admin budgetUser, home, invitation, email string, private []string) {
	t.Helper()
	root := privacySpacePrefix + home
	const resendEmail = "privacy-resend@example.test"
	aged := insertAgedInvitation(t, f, home, admin.user, resendEmail, "2 minutes", "7 days", nil)
	for _, op := range []struct {
		method, path, body string
		status             int
		email              string
	}{
		{"GET", "", "", 200, ""},
		{"GET", "/members", "", 200, ""},
		{"PATCH", "", privacyBody("PATCH "), 200, ""},
		{"POST", "/invitations", privacyBody("POST /invitations"), 201, email},
		{"GET", "/invitations", "", 200, email},
		{"POST", "/invitations/" + aged + "/resend", "", 201, resendEmail},
		{"DELETE", "/invitations/" + invitation, "", 204, ""},
	} {
		w := f.send(op.method, root+op.path, admin.token, "privacy-invite", op.body)
		f.check(w, op.status, "")
		checkPrivacySentinels(t, w, private)
		if op.status != 204 {
			checkPrivacyHouseholdFields(t, w, op.path)
		}
		if op.email != "" && !strings.Contains(w.Body.String(), op.email) {
			t.Errorf("%s %s omitted the email supplied by the admin", op.method, op.path)
		}
	}
}

// Permit only the fields the household DTOs are meant to expose.
func checkPrivacyHouseholdFields(t *testing.T, w *httptest.ResponseRecorder, path string) {
	t.Helper()
	fields := []string{"currencyCode", "id", "kind", "name", "role"}
	switch {
	case path == "/members":
		fields = []string{"displayName", "id", "isSelf", "joinedAt", "role"}
	case strings.HasPrefix(path, "/invitations"):
		fields = []string{"createdAt", "email", "expiresAt", "id"}
	}
	var rows []map[string]any
	if strings.HasPrefix(w.Body.String(), "[") {
		rows = decodeBudgetFixture[[]map[string]any](t, w)
	} else {
		rows = []map[string]any{decodeBudgetFixture[map[string]any](t, w)}
	}
	for _, row := range rows {
		keys := slices.Sorted(maps.Keys(row))
		if !slices.Equal(keys, fields) {
			t.Errorf("%s response fields: got %v, want %v", path, keys, fields)
		}
	}
}
