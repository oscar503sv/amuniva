//go:build integration

package main

import (
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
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
	"GET /shared-expense-activity":                             personal,
	"GET /shared-expenses/balances":                            household,
	"GET /shared-expenses/contributions":                       household,
	"GET /shared-expenses":                                     household,
	"GET /shared-expenses/{expenseId}":                         household,
	"GET /shared-expenses/default-split":                       household,
	"PUT /shared-expenses/default-split":                       household,
	"GET ":                                                     both,
	"PATCH ":                                                   household,
	"GET /reimbursements":                                      household,
	"POST /reimbursements":                                     household,
	"POST /reimbursements/{reimbursementId}/commands":          household,
	"DELETE /membership":                                       household,
	"POST /shared-expenses/{expenseId}/gift":                   household,
	"POST /shared-expenses/{expenseId}/adjustments":            household,
	"POST /shared-expenses":                                    household,
	"POST /shared-expenses/{expenseId}/commands":               household,
	"GET /members":                                             household,
	"PATCH /members/{memberId}":                                household,
	"DELETE /members/{memberId}":                               household,
	"GET /categories":                                          personal,
	"GET /accounts":                                            personal,
	"POST /accounts":                                           personal,
	"GET /accounts/{accountId}":                                personal,
	"PATCH /accounts/{accountId}":                              personal,
	"POST /accounts/{accountId}/opening-balance-correction":    personal,
	"POST /accounts/{accountId}/balance-adjustment":            personal,
	"POST /accounts/{accountId}/archive":                       personal,
	"POST /accounts/{accountId}/reactivate":                    personal,
	"GET /accounts/{accountId}/installment-purchases":          personal,
	"POST /accounts/{accountId}/installment-purchases":         personal,
	"GET /accounts/{accountId}/loan":                           personal,
	"PATCH /accounts/{accountId}/loan":                         personal,
	"GET /accounts/{accountId}/loan/suggestion":                personal,
	"GET /accounts/{accountId}/loan/schedule":                  personal,
	"POST /accounts/{accountId}/loan/payments":                 personal,
	"POST /accounts/{accountId}/loan/disbursements":            personal,
	"GET /accounts/{accountId}/receivable":                     personal,
	"PATCH /accounts/{accountId}/receivable":                   personal,
	"POST /accounts/{accountId}/receivable/collections":        personal,
	"POST /accounts/{accountId}/receivable/lendings":           personal,
	"GET /transactions":                                        personal,
	"POST /transactions":                                       personal,
	"GET /transactions/{transactionId}":                        personal,
	"PATCH /transactions/{transactionId}":                      personal,
	"POST /transactions/{transactionId}/reversal":              personal,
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
	"GET /obligation-occurrences/summary":                      personal,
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
	"POST /goals/{goalId}/uses":                                personal,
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
	f.exec("UPDATE amuniva.users SET display_name = $1 WHERE id = $2", "Member "+label, user.user)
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
	data.ids["contributionId"] = create("/goals/"+data.ids["goalId"]+"/contributions", "private-contribution", goalContributionBody(data.ids["accountId"], "CONTRIBUTION", "7"))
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
	path = strings.ReplaceAll(path, "{expenseId}", privacyMissingID)
	path = strings.ReplaceAll(path, "{reimbursementId}", privacyMissingID)
	for key, id := range ids {
		path = strings.ReplaceAll(path, "{"+key+"}", id)
	}
	switch {
	case path == "/budgets":
		return path + "?from=2026-11&to=2026-12"
	case path == summaryPath:
		return summaryRange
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
	case "PUT /shared-expenses/default-split":
		return `{"splitMethod":"EQUAL","weights":[]}`
	case "POST /shared-expenses", "POST /reimbursements", "POST /shared-expenses/{expenseId}/adjustments":
		return `{}`
	case "POST /reimbursements/{reimbursementId}/commands":
		return `{"action":"DISPUTE","reason":"NOT_RECEIVED","counterpartyId":"` + privacyMissingID + `"}`
	case "POST /shared-expenses/{expenseId}/gift":
		return `{"participantId":"` + privacyMissingID + `"}`
	case "POST /shared-expenses/{expenseId}/commands":
		return `{"action":"VOID"}`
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

	clock := time.Date(2026, 12, 1, 0, 30, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	a := seedPrivacyData(t, f, f.register(), "Alpha", "712345")
	b := seedPrivacyData(t, f, f.register(), "Bravo", "612345")
	c := f.register()
	f.exec("UPDATE amuniva.users SET display_name = $1 WHERE id = $2", "Member Charlie", c.user)
	home := createHouseholdFixture(t, f, a.user, "privacy-home", `{"name":"Privacy household"}`)
	addHouseholdFixtureMember(f, home.ID, b.user.user, "MEMBER")
	otherHome := createHouseholdFixture(t, f, c, "privacy-other-home", `{"name":"Other household"}`)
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

	actors := []budgetUser{a.user, b.user, c}
	homes := []string{home.ID, otherHome.ID}
	before := privacyDBSnapshot(t, f, actors, homes)
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			f := f
			f.t = t
			method, path, _ := strings.Cut(route, " ")
			body := privacyBody(route)
			send := func(actor budgetUser, spaceID, suffix string) *httptest.ResponseRecorder {
				w := f.send(method, privacySpacePrefix+spaceID+suffix, actor.token, "privacy-denied", body)
				switch actor {
				case b.user:
					checkPrivacySentinels(t, w, a.private)
				case a.user:
					checkPrivacySentinels(t, w, b.private)
				case c:
					checkPrivacySentinels(t, w, private)
				}
				return w
			}
			denied := func(actor budgetUser, spaceID string) {
				ids := a.ids
				if privacyRoutes[route] == personal && spaceID == b.user.space {
					ids = b.ids
				}
				suffix := privacySuffix(path, ids)
				checkPrivacy404(t, f, send(actor, spaceID, suffix), send(actor, privacyMissingID, suffix))
			}
			if route == "DELETE /membership" {
				denied(c, home.ID)
				denied(b.user, a.user.space)
				return
			}
			switch privacyRoutes[route] {
			case personal:
				denied(b.user, a.user.space)
				denied(a.user, b.user.space)
				denied(a.user, home.ID)
				denied(b.user, home.ID)
				denied(c, home.ID)
				denied(c, a.user.space)
				denied(c, b.user.space)
			case household, both:
				denied(c, home.ID)
				denied(b.user, a.user.space)
				denied(c, a.user.space)
				denied(c, b.user.space)
				if privacyRoutes[route] == household {
					denied(a.user, a.user.space)
				}
				switch route {
				case "GET ", "GET /members":
					w := send(b.user, home.ID, privacySuffix(path, a.ids))
					f.check(w, 200, "")
					checkPrivacySentinels(t, w, private)
					checkPrivacyHouseholdFields(t, w, path)
					if route == "GET /members" && (!strings.Contains(w.Body.String(), "Member Alpha") || !strings.Contains(w.Body.String(), "Member Bravo")) {
						t.Error("member listing did not expose the fixture display names")
					}
				case "GET /shared-expenses/default-split", "GET /shared-expenses", "GET /shared-expenses/contributions", "GET /shared-expenses/balances", "GET /reimbursements":
					w := send(b.user, home.ID, privacySuffix(path, a.ids))
					f.check(w, 200, "")
					checkPrivacySentinels(t, w, private)
				case "POST /shared-expenses", "POST /reimbursements", "POST /shared-expenses/{expenseId}/adjustments":
					f.check(send(b.user, home.ID, privacySuffix(path, a.ids)), 400, "VALIDATION_FAILED")
				case "POST /shared-expenses/{expenseId}/commands", "GET /shared-expenses/{expenseId}", "POST /reimbursements/{reimbursementId}/commands", "POST /shared-expenses/{expenseId}/gift":
					checkPrivacy404(t, f, send(b.user, home.ID, privacySuffix(path, a.ids)), send(b.user, privacyMissingID, privacySuffix(path, a.ids)))
				default:
					f.check(send(b.user, home.ID, privacySuffix(path, a.ids)), 403, "FORBIDDEN")
				}
			}
		})
	}

	assertPrivacyDBUnchanged(t, before, privacyDBSnapshot(t, f, actors, homes))
	// These independent authorization phases share identities but are not
	// intended to share a request-rate window.
	clock = clock.Add(time.Minute)
	testPrivacyChildIDs(t, f, a, b)
	clock = clock.Add(time.Minute)
	testPrivacyBodyReferences(t, f, a, b)
	clock = clock.Add(time.Minute)
	testPrivacyRemoval(t, f, routes, a, b, home.ID)
	checkPrivacySpaces(t, f, b, append(slices.Clone(a.private), home.ID), []string{b.user.space})
	clock = clock.Add(time.Minute)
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

// Scope the snapshot to the fixtures so other integration packages can use
// PostgreSQL concurrently. Sessions and auth throttles are operational state.
func privacyDBSnapshot(t *testing.T, f budgetFixture, actors []budgetUser, homes []string) map[string]string {
	t.Helper()
	spaces := slices.Clone(homes)
	users := make([]string, 0, len(actors))
	for _, actor := range actors {
		spaces = append(spaces, actor.space)
		users = append(users, actor.user)
	}
	rows, err := f.owner.Query(t.Context(), `
		WITH rows AS (
			SELECT 'account' AS kind, to_jsonb(r) AS data FROM amuniva.financial_accounts r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'movement', to_jsonb(r) FROM amuniva.financial_transactions r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'journal', to_jsonb(r) FROM amuniva.journal_entries r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'posting', to_jsonb(r) FROM amuniva.journal_postings r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'balance', to_jsonb(r) FROM amuniva.ledger_account_balances r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'budget', to_jsonb(r) FROM amuniva.budgets r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'goal', to_jsonb(r) FROM amuniva.goals r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'obligation', to_jsonb(r) FROM amuniva.obligations r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'audit', to_jsonb(r) FROM amuniva.audit_events r WHERE space_id = ANY($1::uuid[]) OR actor_user_id = ANY($2::uuid[])
			UNION ALL SELECT 'space', to_jsonb(r) FROM amuniva.spaces r WHERE id = ANY($1::uuid[]) OR personal_owner_user_id = ANY($2::uuid[])
			UNION ALL SELECT 'user', to_jsonb(r) FROM amuniva.users r WHERE id = ANY($2::uuid[])
			UNION ALL SELECT 'household', to_jsonb(r) FROM amuniva.households r WHERE space_id = ANY($1::uuid[]) OR created_by_user_id = ANY($2::uuid[])
			UNION ALL SELECT 'shared_expense', to_jsonb(r) FROM amuniva.shared_expenses r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_allocation', to_jsonb(r) FROM amuniva.shared_expense_allocations r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_payment', to_jsonb(r) FROM amuniva.shared_expense_payments r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_event', to_jsonb(r) FROM amuniva.shared_expense_events r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_posting', to_jsonb(r) FROM amuniva.shared_expense_postings r
				WHERE household_id = ANY($1::uuid[]) OR personal_space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_gift', to_jsonb(g) FROM amuniva.shared_expense_gifts g
				JOIN amuniva.shared_expenses e ON e.id = g.expense_id WHERE e.space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_admin_closure', to_jsonb(c) FROM amuniva.shared_expense_admin_closures c
				JOIN amuniva.shared_expenses e ON e.id = c.expense_id WHERE e.space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_admin_reversal', to_jsonb(r) FROM amuniva.shared_expense_admin_reversals r
				JOIN amuniva.shared_expenses e ON e.id = r.expense_id WHERE e.space_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_adjustment', to_jsonb(a) FROM amuniva.shared_expense_adjustments a
				JOIN amuniva.shared_expenses e ON e.id = a.expense_id WHERE e.space_id = ANY($1::uuid[])
			UNION ALL SELECT 'reimbursement', to_jsonb(r) FROM amuniva.household_reimbursements r
				WHERE household_id = ANY($1::uuid[])
			UNION ALL SELECT 'reimbursement_event', to_jsonb(e) FROM amuniva.household_reimbursement_events e
				JOIN amuniva.household_reimbursements r ON r.id = e.reimbursement_id
				WHERE r.household_id = ANY($1::uuid[])
			UNION ALL SELECT 'reimbursement_application', to_jsonb(a) FROM amuniva.household_reimbursement_applications a
				JOIN amuniva.household_reimbursements r ON r.id = a.reimbursement_id
				WHERE r.household_id = ANY($1::uuid[])
			UNION ALL SELECT 'shared_split_weight', to_jsonb(r) FROM amuniva.household_split_rule_weights r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'membership', to_jsonb(r) FROM amuniva.space_memberships r WHERE space_id = ANY($1::uuid[]) OR user_id = ANY($2::uuid[])
			UNION ALL SELECT 'membership_event', to_jsonb(r) FROM amuniva.space_membership_events r WHERE space_id = ANY($1::uuid[]) OR actor_user_id = ANY($2::uuid[])
			UNION ALL SELECT 'invitation', to_jsonb(r) FROM amuniva.household_invitations r WHERE household_space_id = ANY($1::uuid[]) OR invited_by_user_id = ANY($2::uuid[])
			-- DB worker tests can claim and retry our events even though the
			-- API requests under test cannot. Compare event identity and
			-- contents while leaving delivery bookkeeping to worker tests.
			UNION ALL SELECT 'outbox',
				to_jsonb(r) - ARRAY['available_at', 'attempts', 'last_error', 'claimed_until', 'claim_token', 'processed_at', 'dead_at']
				FROM amuniva.outbox_events r
				WHERE aggregate_public_id = ANY($1::uuid[]) OR aggregate_public_id = ANY($2::uuid[])
				OR aggregate_public_id IN (SELECT id FROM amuniva.household_invitations WHERE household_space_id = ANY($1::uuid[]) OR invited_by_user_id = ANY($2::uuid[]))
				OR aggregate_public_id IN (SELECT public_id FROM amuniva.financial_transactions WHERE space_id = ANY($1::uuid[]))
				OR aggregate_public_id IN (SELECT public_id FROM amuniva.shared_expenses WHERE space_id = ANY($1::uuid[]))
				OR aggregate_public_id IN (SELECT id FROM amuniva.household_reimbursements WHERE household_id = ANY($1::uuid[]))
			UNION ALL SELECT 'ledger_account', to_jsonb(r) FROM amuniva.ledger_accounts r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'ledger_repair', to_jsonb(r) FROM amuniva.ledger_balance_repairs r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'allocation', to_jsonb(r) FROM amuniva.budget_allocations r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'contribution', to_jsonb(r) FROM amuniva.goal_contributions r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'occurrence', to_jsonb(r) FROM amuniva.obligation_occurrences r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'category', to_jsonb(r) FROM amuniva.transaction_categories r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'card', to_jsonb(r) FROM amuniva.credit_card_details r JOIN amuniva.financial_accounts a ON a.id = r.financial_account_id WHERE a.space_id = ANY($1::uuid[])
			UNION ALL SELECT 'installment', to_jsonb(r) FROM amuniva.card_installment_plans r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'loan', to_jsonb(r) FROM amuniva.loan_details r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'loan_payment', to_jsonb(r) FROM amuniva.loan_payment_details r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'receivable', to_jsonb(r) FROM amuniva.receivable_details r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'receivable_collection', to_jsonb(r) FROM amuniva.receivable_collection_details r WHERE space_id = ANY($1::uuid[])
			UNION ALL SELECT 'idempotency', to_jsonb(r) FROM amuniva.idempotency_records r WHERE actor_user_id = ANY($2::uuid[])
		)
		SELECT kind, jsonb_agg(data ORDER BY data)::text FROM rows GROUP BY kind`, spaces, users)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	snapshot := make(map[string]string)
	for rows.Next() {
		var kind, data string
		if err := rows.Scan(&kind, &data); err != nil {
			t.Fatal(err)
		}
		snapshot[kind] = data
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func assertPrivacyDBUnchanged(t *testing.T, before, after map[string]string) {
	t.Helper()
	for _, kind := range slices.Sorted(maps.Keys(before)) {
		if before[kind] != after[kind] {
			t.Errorf("denied request changed database rows for %s", kind)
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(after)) {
		if _, existed := before[kind]; !existed {
			t.Errorf("denied request added database rows for %s", kind)
		}
	}
}

func testPrivacyChildIDs(t *testing.T, f budgetFixture, a, b privacyData) {
	t.Helper()
	before := privacyDBSnapshot(t, f, []budgetUser{a.user, b.user}, nil)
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
	assertPrivacyDBUnchanged(t, before, privacyDBSnapshot(t, f, []budgetUser{a.user, b.user}, nil))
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

func TestBudgetRequiresPersonalSpaceInDatabase(t *testing.T) {
	f := newBudgetFixture(t)
	admin := f.register()
	home := createHouseholdFixture(t, f, admin, "budget-kind-home", `{"name":"Budget constraint fixture"}`)
	_, err := f.owner.Exec(t.Context(), `
		INSERT INTO amuniva.budgets (space_id, space_kind, currency_code, period)
		VALUES ($1, 'HOUSEHOLD', $2, DATE '2026-11-01')`, home.ID, home.CurrencyCode)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "budgets_space_kind_check" {
		t.Fatalf("expected budgets_space_kind_check (23514), got %v", err)
	}
}

func testPrivacyBodyReferences(t *testing.T, f budgetFixture, a, b privacyData) {
	t.Helper()
	const ref = "@ref@"
	const day = "2026-11-30"
	bank, food, loan, card := b.ids["accountId"], b.ids["categoryId"], b.ids["loan"], b.ids["card"]
	income := f.category(b.user, "INCOME", 0)
	foreignIncome := f.category(a.user, "INCOME", 0)
	otherFood := f.category(b.user, "EXPENSE", 1)
	receivable := "/accounts/" + b.ids["receivable"] + "/receivable"
	loanPath := "/accounts/" + loan + "/loan"
	cardPath := "/accounts/" + card
	budgetAllocations := "/budgets/" + b.ids["budgetId"] + "/allocations/"
	const obligationBody = `{"name":"Privacy reference test","expectedAmount":"15","recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":1},"startDate":"2026-11-30"`
	refObligation := func(field string) string { return obligationBody + fmt.Sprintf(`,%q:%q}`, field, ref) }

	// Allocate distinct payable occurrences for the successful control and the
	// denied requests so a settled occurrence cannot mask authorization.
	occurrences := func(key, extra string) [2]string {
		t.Helper()
		w := f.send("POST", b.user.path()+"/obligations", b.user.token, key, obligationBody+extra+"}")
		f.check(w, 201, "")
		id := decodeBudgetFixture[struct{ ID string }](t, w).ID
		var paths []string
		for _, occurrence := range (obligationFixture{budgetFixture: f, user: b.user}).occurrences() {
			if occurrence.ObligationID == id {
				paths = append(paths, occurrenceRoute(occurrence.ID))
			}
		}
		if len(paths) < 2 {
			t.Fatalf("expected two occurrences for %s, got %d", key, len(paths))
		}
		return [2]string{paths[0], paths[1]}
	}
	cashPaymentAccount := occurrences("privacy-pay-account", "")
	cashPaymentCategory := occurrences("privacy-pay-category", "")
	link := occurrences("privacy-link", "")
	loanPaymentAccount := occurrences("privacy-loan-pay-account", fmt.Sprintf(`,"loanAccountId":%q`, loan))
	loanPaymentCategory := occurrences("privacy-loan-pay-category", fmt.Sprintf(`,"loanAccountId":%q`, loan))
	cardPayment := occurrences("privacy-card-pay", fmt.Sprintf(`,"cardAccountId":%q`, card))
	f.movement(b.user, "privacy-card-charge", "EXPENSE", card, "", food, "50", day)
	linked := f.movement(b.user, "privacy-link-expense", "EXPENSE", bank, "", food, "15", day).ID

	post, patch, put := "POST", "PATCH", "PUT"
	pay := func(account, category string) string {
		return fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"amount":"3","effectiveDate":%q}`, account, category, day)
	}
	for _, tc := range []struct {
		name, method, path, deniedPath, payload, own, foreign string
		success                                               int
	}{
		{"obligation-category", post, "/obligations", "", refObligation("categoryId"), food, a.ids["categoryId"], 201},
		{"obligation-loan", post, "/obligations", "", refObligation("loanAccountId"), loan, a.ids["loan"], 201},
		{"obligation-card", post, "/obligations", "", refObligation("cardAccountId"), card, a.ids["card"], 201},
		{"pay-account", post, cashPaymentAccount[0] + "/pay", cashPaymentAccount[1] + "/pay", pay(ref, food), bank, a.ids["accountId"], 204},
		{"pay-category", post, cashPaymentCategory[0] + "/pay", cashPaymentCategory[1] + "/pay", pay(bank, ref), food, a.ids["categoryId"], 204},
		{"pay-transaction", post, link[0] + "/link", link[1] + "/link", fmt.Sprintf(`{"transactionId":%q}`, ref), linked, a.ids["transactionId"], 204},
		{"occurrence-loan-account", post, loanPaymentAccount[0] + "/loan-payment", loanPaymentAccount[1] + "/loan-payment", loanPaymentBody(ref, "3", "1", "0", food, day, ""), bank, a.ids["accountId"], 204},
		{"occurrence-loan-category", post, loanPaymentCategory[0] + "/loan-payment", loanPaymentCategory[1] + "/loan-payment", loanPaymentBody(bank, "3", "1", "0", ref, day, ""), food, a.ids["categoryId"], 204},
		{"occurrence-card-account", post, cardPayment[0] + "/card-payment", cardPayment[1] + "/card-payment", fmt.Sprintf(`{"accountId":%q,"amount":"3","effectiveDate":%q}`, ref, day), bank, a.ids["accountId"], 204},
		{"loan-payment-account", post, loanPath + "/payments", "", loanPaymentBody(ref, "3", "1", "0", food, day, ""), bank, a.ids["accountId"], 201},
		{"loan-payment-category", post, loanPath + "/payments", "", loanPaymentBody(bank, "3", "1", "0", ref, day, ""), food, a.ids["categoryId"], 201},
		{"loan-disbursement-account", post, loanPath + "/disbursements", "", lendingBody(ref, "3", day, ""), bank, a.ids["accountId"], 201},
		{"collection-account", post, receivable + "/collections", "", collectionBody(ref, "1", "1", income, day, ""), bank, a.ids["accountId"], 201},
		{"collection-category", post, receivable + "/collections", "", collectionBody(bank, "1", "1", ref, day, ""), income, foreignIncome, 201},
		{"lending-account", post, receivable + "/lendings", "", lendingBody(ref, "3", day, ""), bank, a.ids["accountId"], 201},
		{"installment-category", post, cardPath + "/installment-purchases", "", fmt.Sprintf(`{"amount":"24","installments":2,"categoryId":%q}`, ref), food, a.ids["categoryId"], 201},
		{"allocation-category", put, budgetAllocations + ref, "", `{"amount":"24"}`, food, a.ids["categoryId"], 204},
		{"transaction-category", patch, "/transactions/" + b.ids["transactionId"], "", fmt.Sprintf(`{"categoryId":%q}`, ref), otherFood, a.ids["categoryId"], 200},
		{"balance-adjustment-account", post, "/accounts/" + ref + "/balance-adjustment", "", `{"actualBalance":"200000"}`, bank, a.ids["accountId"], 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := f
			f.t = t
			send := func(path, id, key string) *httptest.ResponseRecorder {
				return f.send(tc.method, b.user.path()+strings.ReplaceAll(path, ref, id), b.user.token, key,
					strings.ReplaceAll(tc.payload, ref, id))
			}
			control := send(tc.path, tc.own, "privacy-control-"+tc.name)
			f.check(control, tc.success, "")
			checkPrivacySentinels(t, control, a.private)
			actors := []budgetUser{a.user, b.user}
			before := privacyDBSnapshot(t, f, actors, nil)
			deniedPath := tc.deniedPath
			if deniedPath == "" {
				deniedPath = tc.path
			}
			key := "privacy-reference-" + tc.name
			foreign := send(deniedPath, tc.foreign, key)
			missing := send(deniedPath, privacyMissingID, key)
			checkPrivacySentinels(t, foreign, a.private)
			switch missing.Code {
			case 400:
				f.check(missing, 400, "VALIDATION_FAILED")
				f.check(foreign, 400, "VALIDATION_FAILED")
				if foreign.Body.String() != missing.Body.String() {
					t.Error("validation disclosed whether the reference exists")
				}
			case 404:
				checkPrivacy404(t, f, foreign, missing)
			default:
				t.Fatalf("expected missing reference to get 400 or 404, got %d: %s", missing.Code, missing.Body)
			}
			assertPrivacyDBUnchanged(t, before, privacyDBSnapshot(t, f, actors, nil))
		})
	}
}

func TestPrivacySnapshotIgnoresWorkerDelivery(t *testing.T) {
	f := newBudgetFixture(t)
	admin := f.register()
	home := createHouseholdFixture(t, f, admin, "snapshot-home", `{"name":"Snapshot fixture"}`)
	invitation := createInvitationFixture(t, f, admin, home.ID, "snapshot-invite", "snapshot@example.test")
	actors, homes := []budgetUser{admin}, []string{home.ID}
	before := privacyDBSnapshot(t, f, actors, homes)
	f.exec(`UPDATE amuniva.outbox_events SET attempts = attempts + 1, available_at = now() + interval '1 hour'
		WHERE aggregate_public_id = $1 AND aggregate_type = 'household_invitation'`, invitation["id"])
	assertPrivacyDBUnchanged(t, before, privacyDBSnapshot(t, f, actors, homes))

	// An extra event for the same invitation must still change the snapshot.
	f.exec(`INSERT INTO amuniva.outbox_events (event_type, aggregate_type, aggregate_public_id, payload, available_at)
		SELECT event_type, aggregate_type, aggregate_public_id, payload, available_at FROM amuniva.outbox_events
		WHERE aggregate_public_id = $1 AND aggregate_type = 'household_invitation'`, invitation["id"])
	if after := privacyDBSnapshot(t, f, actors, homes); after["outbox"] == before["outbox"] {
		t.Error("snapshot did not detect a new event for the fixture invitation")
	}
}
