package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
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
	"GET /event-budgets":                                         both,
	"POST /event-budgets":                                        both,
	"GET /event-budgets/{budgetId}":                              both,
	"PUT /event-budgets/{budgetId}":                              both,
	"DELETE /event-budgets/{budgetId}":                           both,
	"GET /event-budgets/{budgetId}/movements":                    both,
	"PUT /event-budgets/{budgetId}/movements/{transactionId}":    both,
	"DELETE /event-budgets/{budgetId}/movements/{transactionId}": both,

	"GET /household-budgets":                                        household,
	"POST /household-budgets":                                       household,
	"GET /household-budgets/{budgetId}":                             household,
	"PATCH /household-budgets/{budgetId}":                           household,
	"DELETE /household-budgets/{budgetId}":                          household,
	"PUT /household-budgets/{budgetId}/allocations/{categoryId}":    household,
	"DELETE /household-budgets/{budgetId}/allocations/{categoryId}": household,
	"PUT /household-budgets/{budgetId}/expenses/{expenseId}":        household,

	"GET /shared-expense-activity/{expenseId}/funding":         personal,
	"POST /shared-expenses/{expenseId}/replacements":           household,
	"GET /shared-expense-activity":                             personal,
	"GET /shared-expenses/balances":                            household,
	"GET /shared-expenses/contributions":                       household,
	"GET /shared-expenses":                                     household,
	"GET /shared-expenses/{expenseId}":                         household,
	"GET /shared-expenses/default-split":                       household,
	"PUT /shared-expenses/default-split":                       household,
	"GET /plan":                                                both,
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
	"GET /household-earmarks":                                  personal,
	"GET /household-goals":                                     household,
	"POST /household-goals":                                    household,
	"PUT /household-goals/{goalId}":                            household,
	"GET /household-goals/{goalId}/contributions":              household,
	"POST /household-goals/{goalId}/contributions":             household,
	"POST /household-goals/{goalId}/uses":                      household,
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

const (
	publicRoute  privacyScope = "PUBLIC"
	consoleRoute privacyScope = "CONSOLE"
	sessionRoute privacyScope = "SESSION"
)

var unscopedRoutes = map[string]privacyScope{
	"POST /console/api/v1/login":            publicRoute,
	"POST /console/api/v1/verify":           publicRoute,
	"POST /console/api/v1/logout":           consoleRoute,
	"GET /console/api/v1/me":                consoleRoute,
	"GET /console/api/v1/roles":             consoleRoute,
	"PUT /console/api/v1/roles":             consoleRoute,
	"DELETE /console/api/v1/roles/{userId}": consoleRoute,

	"POST /console/api/v1/users/{userId}/grant-plus":            consoleRoute,
	"POST /console/api/v1/users/{userId}/revoke-plus":           consoleRoute,
	"POST /console/api/v1/households/{householdId}/grant-plus":  consoleRoute,
	"POST /console/api/v1/households/{householdId}/revoke-plus": consoleRoute,
	"POST /console/api/v1/users/search":                         consoleRoute,
	"POST /console/api/v1/households/search":                    consoleRoute,
	"POST /console/api/v1/users/{userId}/suspend":               consoleRoute,
	"POST /console/api/v1/users/{userId}/reactivate":            consoleRoute,
	"POST /console/api/v1/users/{userId}/revoke-sessions":       consoleRoute,
	"POST /console/api/v1/users/{userId}/resend-verification":   consoleRoute,

	"POST /console/api/v1/payments/search":             consoleRoute,
	"GET /console/api/v1/payments/{paymentId}":         consoleRoute,
	"POST /console/api/v1/payments/{paymentId}/refund": consoleRoute,
	"GET /console/api/v1/operations":                   consoleRoute,
	"GET /console/api/v1/ticket-staff":                 consoleRoute,
	"GET /console/api/v1/tickets":                      consoleRoute,
	"POST /console/api/v1/tickets":                     consoleRoute,
	"GET /console/api/v1/tickets/{ticketId}":           consoleRoute,
	"POST /console/api/v1/tickets/{ticketId}/status":   consoleRoute,
	"POST /console/api/v1/tickets/{ticketId}/assignee": consoleRoute,
	"POST /console/api/v1/tickets/{ticketId}/note":     consoleRoute,

	"GET /console/api/v1/beta-invitations":                        consoleRoute,
	"POST /console/api/v1/beta-invitations":                       consoleRoute,
	"POST /console/api/v1/beta-invitations/{invitationId}/resend": consoleRoute,
	"POST /console/api/v1/beta-invitations/{invitationId}/cancel": consoleRoute,

	"GET /console/api/v1/audit":                    consoleRoute,
	"GET /monitoring/admit":                        publicRoute,
	"GET /health/live":                             publicRoute,
	"GET /health/ready":                            publicRoute,
	"GET /api/v1/ping":                             publicRoute,
	"GET /api/v1/auth/registration":                publicRoute,
	"POST /api/v1/auth/register":                   publicRoute,
	"POST /api/v1/auth/login/verify":               publicRoute,
	"GET /api/v1/me/deletion":                      sessionRoute,
	"POST /api/v1/me/deletion":                     sessionRoute,
	"GET /api/v1/me/totp":                          sessionRoute,
	"POST /api/v1/me/totp/setup":                   sessionRoute,
	"POST /api/v1/me/totp/confirm":                 sessionRoute,
	"POST /api/v1/me/totp/regenerate":              sessionRoute,
	"POST /api/v1/me/totp/disable":                 sessionRoute,
	"POST /api/v1/auth/login":                      publicRoute,
	"GET /api/v1/auth/session":                     sessionRoute,
	"POST /api/v1/auth/logout":                     publicRoute,
	"POST /api/v1/auth/logout-all":                 sessionRoute,
	"POST /api/v1/auth/email-verification/request": publicRoute,
	"POST /api/v1/auth/email-verification/resend":  sessionRoute,
	"POST /api/v1/auth/email-verification/confirm": publicRoute,
	"POST /api/v1/auth/password-reset/request":     publicRoute,
	"POST /api/v1/auth/password-reset/confirm":     publicRoute,
	"GET /email/unsubscribe":                       publicRoute,
	"POST /email/unsubscribe":                      publicRoute,
	"GET /api/v1/me/sessions":                      sessionRoute,
	"DELETE /api/v1/me/sessions/{sessionId}":       sessionRoute,
	"POST /api/v1/me/sessions/revoke-others":       sessionRoute,
	"POST /api/v1/me/legal-acceptance":             sessionRoute,
	"POST /api/v1/me/export":                       sessionRoute,
	"POST /api/v1/me/password":                     sessionRoute,
	"POST /api/v1/me/email-change":                 sessionRoute,
	"POST /api/v1/me/email-change/confirm":         sessionRoute,
	"GET /api/v1/me/plus":                          sessionRoute,
	"POST /api/v1/me/plus/checkout":                sessionRoute,
	"POST /api/v1/me/plus/return":                  sessionRoute,
	"POST /api/v1/billing/wompi/webhook":           publicRoute,
	"GET /api/v1/me/profile":                       sessionRoute,
	"PATCH /api/v1/me/profile":                     sessionRoute,
	"POST /api/v1/households":                      sessionRoute,
	"GET /api/v1/spaces":                           sessionRoute,
	"GET /api/v1/me/shared-expense-inbox":          sessionRoute,
	"POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-gift":                sessionRoute,
	"POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-void":                sessionRoute,
	"GET /api/v1/me/household-balances":                                                          sessionRoute,
	"POST /api/v1/me/household-balances/{householdId}/reimbursements":                            sessionRoute,
	"POST /api/v1/me/household-balances/{householdId}/reimbursements/{reimbursementId}/commands": sessionRoute,
	"GET /api/v1/household-invitations":                                                          sessionRoute,
	"POST /api/v1/household-invitations/preview":                                                 sessionRoute,
	"POST /api/v1/household-invitations/accept":                                                  sessionRoute,
	"POST /api/v1/household-invitations/decline":                                                 sessionRoute,
	"POST /api/v1/household-invitations/{invitationId}/accept":                                   sessionRoute,
	"POST /api/v1/household-invitations/{invitationId}/decline":                                  sessionRoute,
}

func routeScope(pattern string) (privacyScope, bool) {
	method, path, _ := strings.Cut(pattern, " ")
	if suffix, scoped := strings.CutPrefix(path, privacySpacePrefix+"{spaceId}"); scoped {
		scope, ok := privacyRoutes[method+" "+suffix]
		return scope, ok
	}
	scope, ok := unscopedRoutes[pattern]
	return scope, ok
}

func TestRegisteredRoutePrivacy(t *testing.T) {
	mux := registeredRouter()
	if len(mux.patterns) != len(unscopedRoutes)+len(privacyRoutes) {
		t.Errorf("privacy inventory contains %d operations for %d registered routes", len(unscopedRoutes)+len(privacyRoutes), len(mux.patterns))
	}
	parameter := regexp.MustCompile(`\{[^}]+\}`)
	for _, pattern := range mux.patterns {
		scope, ok := routeScope(pattern)
		if !ok {
			t.Errorf("unclassified route %s", pattern)
			continue
		}
		if scope == publicRoute {
			continue
		}
		t.Run(pattern, func(t *testing.T) {
			method, path, _ := strings.Cut(pattern, " ")
			req := httptest.NewRequest(method, parameter.ReplaceAllString(path, privacyMissingID), strings.NewReader("{}"))
			req.Header.Set("Origin", "https://app.amuniva.test")
			if scope == consoleRoute {
				req.Host = "console.amuniva.test"
				req.Header.Set("Origin", "https://console.amuniva.test")
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "anonymous")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"code":"UNAUTHENTICATED"`) || w.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("expected uncached UNAUTHENTICATED response, got %d", w.Code)
			}
		})
	}
}
