//go:build integration

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/platform"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func (f supportFixture) limits(on bool) supportFixture {
	cfg := contractConfig()
	cfg.AllowedOrigin = budgetOrigin
	cfg.TOTPKey = [32]byte{23}
	cfg.PlanLimitsEnforced = on
	f.handler = newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	return f
}

func (f supportFixture) plan(u budgetUser, id string) spaces.Plan {
	f.t.Helper()
	w := f.send("GET", "/api/v1/spaces/"+id+"/plan", u.token, "", "")
	f.check(w, 200, "")
	row := decodeBudgetFixture[map[string]any](f.t, w)
	supportKeys(f.t, row, "name", "version", "enforced", "usage")
	for _, item := range row["usage"].([]any) {
		supportKeys(f.t, item, "resource", "used", "limit")
	}
	return decodeBudgetFixture[spaces.Plan](f.t, w)
}

func (f supportFixture) limited(w *httptest.ResponseRecorder, resource string, max int) {
	f.t.Helper()
	f.check(w, 409, "PLAN_LIMIT_REACHED")
	row := decodeBudgetFixture[map[string]any](f.t, w)["error"].(map[string]any)["details"].(map[string]any)
	supportKeys(f.t, row, "resource", "limit")
	if row["resource"] != resource || row["limit"] != float64(max) {
		f.t.Fatal("unexpected limit")
	}
}

func planRace(t *testing.T, res [2]*httptest.ResponseRecorder, ok int) *httptest.ResponseRecorder {
	t.Helper()
	if res[1].Code == ok {
		res[0], res[1] = res[1], res[0]
	}
	if res[0].Code != ok || res[1].Code != 409 {
		t.Fatalf("expected one winner, got %d and %d", res[0].Code, res[1].Code)
	}
	return res[1]
}

func TestPlanPersonalLimits(t *testing.T) {
	for _, tc := range []struct {
		resource, body string
		max, updated   int
	}{
		{"accounts", `{"name":"A%d","type":"BANK","openingBalance":"0"}`, 5, 200},
		{"accounts", `{"name":"Card%d","type":"CREDIT_CARD","openingBalance":"0"}`, 5, 200},
		{"goals", `{"name":"G%d","target":"8"}`, 3, 200},
		{"obligations", `{"name":"O%d","expectedAmount":"15","recurrence":{"frequency":"WEEKLY","interval":1,"dayOfWeek":1},"startDate":"2026-11-30"}`, 10, 204},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			f := newSupport(t).limits(true)
			u := f.register()
			path := u.path() + "/" + tc.resource
			create := func(f supportFixture, i int) *httptest.ResponseRecorder {
				return f.send("POST", path, u.token, fmt.Sprintf("plan-%d", i), fmt.Sprintf(tc.body, i))
			}
			change := func(f supportFixture, id string, on bool) *httptest.ResponseRecorder {
				if tc.resource == "accounts" {
					action := "archive"
					if on {
						action = "reactivate"
					}
					return f.send("POST", path+"/"+id+"/"+action, u.token, "", "")
				}
				status := "ARCHIVED"
				if tc.resource == "obligations" {
					status = "PAUSED"
				}
				if on {
					status = "ACTIVE"
				}
				return f.send("PATCH", path+"/"+id, u.token, "", fmt.Sprintf(`{"status":%q}`, status))
			}
			ids := []string{}
			for i := 1; i < tc.max; i++ {
				w := create(f, i)
				f.check(w, 201, "")
				ids = append(ids, decodeBudgetFixture[struct{ ID string }](t, w).ID)
			}
			race := obligationRace(func() *httptest.ResponseRecorder { return create(f, tc.max) }, func() *httptest.ResponseRecorder { return create(f, tc.max+1) })
			f.limited(planRace(t, race, 201), tc.resource, tc.max)
			f.limited(create(f, 77), tc.resource, tc.max)
			replay := create(f, 1)
			f.check(replay, 201, "")
			if decodeBudgetFixture[struct{ ID string }](t, replay).ID != ids[0] {
				t.Fatal("replay changed ID")
			}
			f.check(change(f, ids[0], false), tc.updated, "")
			f.check(change(f, ids[0], true), tc.updated, "")
			f.check(change(f, ids[0], false), tc.updated, "")
			f.check(create(f, 77), 201, "")
			f.limited(change(f, ids[0], true), tc.resource, tc.max)
			beta := f.limits(false)
			beta.check(change(beta, ids[0], true), tc.updated, "")
			beta.check(create(beta, 78), 201, "")
			p := beta.plan(u, u.space)
			if p.Enforced || p.Name != "FREE" || len(p.Usage) != 4 {
				t.Fatal("wrong beta plan")
			}
			for _, usage := range p.Usage {
				if usage.Limit != nil {
					t.Fatal("unexpected beta limit")
				}
			}
			f.limited(create(f, 79), tc.resource, tc.max)
			f.check(change(f, ids[0], false), tc.updated, "")
			f.limited(create(f, 79), tc.resource, tc.max)
		})
	}
}

func TestConsolePlanPermissions(t *testing.T) {
	for _, role := range []string{"Owner", "Admin", "Billing", "Support", "Viewer"} {
		t.Run(role, func(t *testing.T) {
			f := newSupport(t).limits(true)
			actor, _, token := f.staff(role)
			u := f.register()
			h := createHouseholdFixture(t, f.budgetFixture, u, "plan-home", `{"name":"H"}`)
			manage := role == "Owner" || role == "Admin"
			for _, target := range []struct{ kind, id, space string }{{"users", u.user, u.space}, {"households", h.ID, h.ID}} {
				path := target.kind + "/" + target.id + "/"
				for _, action := range []string{"grant-plus", "revoke-plus"} {
					body := supportReason
					if action == "revoke-plus" && manage {
						w := f.post(token, target.kind+"/search", searchBody(target.id), 200)
						if strings.Contains(w.Body.String(), u.space) {
							t.Fatal("private space ID in console")
						}
						p := decodeBudgetFixture[struct{ Plan platform.Plan }](t, w).Plan
						if p.Name != "PLUS" || p.GrantID == "" || !p.Enforced {
							t.Fatal("missing manual grant")
						}
						body = fmt.Sprintf(`{"reason":"Security review","grantId":%q}`, p.GrantID)
					}
					f.post(actor.token, path+action, body, 401)
					if f.request(token, path+action, body, budgetOrigin).Code != 403 {
						t.Fatal("unexpected origin accepted")
					}
					if !manage {
						f.post(token, path+action, body, 403)
						continue
					}
					f.post(token, path+action, body, 204)
					if (f.plan(u, target.space).Name == "PLUS") != (action == "grant-plus") {
						t.Fatal("plan not applied")
					}
				}
				deletionAssert(t, f.budgetFixture, `SELECT count(*)=2 AND bool_and(success=$3 AND (reason IS NOT NULL)=$3)
 FROM amuniva.console_events WHERE actor_id=$1 AND target_id=$2 AND action LIKE '%PLUS%'`, actor.user, target.id, manage)
				if role == "Viewer" {
					f.post(token, target.kind+"/search", searchBody(target.id), 403)
				} else {
					w := f.post(token, target.kind+"/search", searchBody(target.id), 200)
					supportKeys(t, decodeBudgetFixture[map[string]any](t, w)["plan"], "name", "version", "enforced")
				}
			}
			if manage {
				f.post(token, "users/"+actor.user+"/grant-plus", supportReason, 403)
				own := createHouseholdFixture(t, f.budgetFixture, actor, "own-home", `{"name":"Own"}`)
				f.post(token, "households/"+own.ID+"/grant-plus", supportReason, 403)
				f.post(token, "users/"+u.space+"/grant-plus", supportReason, 404)
				f.post(token, "households/"+u.space+"/grant-plus", supportReason, 404)
			}
		})
	}
}

func TestPlanDowngrade(t *testing.T) {
	f := newSupport(t).limits(true)
	actor, _, token := f.staff("Admin")
	u := f.register()
	path := "users/" + u.user + "/"
	for _, body := range []string{`{"reason":"  x "}`, `{"reason":"a@b"}`, `{"reason":"test","expiresAt":"2020-01-01T00:00:00Z"}`} {
		f.post(token, path+"grant-plus", body, 400)
	}
	grant := func() *httptest.ResponseRecorder { return f.request(token, path+"grant-plus", supportReason, f.origin) }
	f.check(planRace(t, obligationRace(grant, grant), 204), 409, "PLAN_GRANT_CONFLICT")
	p := decodeBudgetFixture[platform.User](t, f.post(token, "users/search", searchBody(u.user), 200)).Plan
	revokeBody := fmt.Sprintf(`{"grantId":%q,"reason":"End of trial"}`, p.GrantID)
	revoke := func() *httptest.ResponseRecorder { return f.request(token, path+"revoke-plus", revokeBody, f.origin) }
	account := func(i int) *httptest.ResponseRecorder {
		return f.send("POST", u.path()+"/accounts", u.token, fmt.Sprintf("acc%d", i), fmt.Sprintf(`{"type":"BANK","name":"A%d","openingBalance":"10"}`, i))
	}
	var ids []string
	for i := range 6 {
		w := account(i)
		f.check(w, 201, "")
		ids = append(ids, decodeBudgetFixture[struct{ ID string }](t, w).ID)
	}
	snapshot := func() string {
		w := f.send("GET", u.path()+"/accounts", u.token, "", "")
		f.check(w, 200, "")
		deletionAssert(t, f.budgetFixture, `SELECT count(*)=6 AND bool_and(kind='OPENING') FROM amuniva.journal_entries WHERE space_id=$1`, u.space)
		return w.Body.String()
	}
	before := snapshot()
	f.check(planRace(t, obligationRace(revoke, revoke), 204), 409, "PLAN_GRANT_CONFLICT")
	if snapshot() != before {
		t.Fatal("downgrade affected accounts")
	}
	f.limited(account(6), "accounts", 5)
	f.exec(`INSERT INTO amuniva.plan_grants(space_id,version,granted_by,starts_at,expires_at) VALUES($1,1,$2,now()-interval '2 days',now()-interval '1 day')`, u.space, actor.user)
	if f.plan(u, u.space).Name != "FREE" || snapshot() != before {
		t.Fatal("expired grant")
	}
	f.limited(account(6), "accounts", 5)
	f.post(token, path+"grant-plus", fmt.Sprintf(`{"reason":"Again","expiresAt":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339)), 204)
	f.post(token, path+"revoke-plus", revokeBody, 409)
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=3 AND count(*) FILTER(WHERE expired)=1 FROM amuniva.plan_grants WHERE space_id=$1`, u.space)
	p = decodeBudgetFixture[platform.User](t, f.post(token, "users/search", searchBody(u.user), 200)).Plan
	revokeBody = fmt.Sprintf(`{"grantId":%q,"reason":"Finish"}`, p.GrantID)
	f.check(revoke(), 204, "")
	f.movement(u, "income", "INCOME", ids[0], "", "", "1", "2026-11-30")
	for i := range 2 {
		f.limited(account(6), "accounts", 5)
		f.check(f.send("POST", u.path()+"/accounts/"+ids[i]+"/archive", u.token, "", ""), 200, "")
	}
	f.check(account(6), 201, "")
}

func TestPlanHouseholdLimits(t *testing.T) {
	beta := newSupport(t)
	f := beta.limits(true)
	_, _, token := f.staff("Admin")
	admin := f.register()
	home := createHouseholdFixture(t, f.budgetFixture, admin, "plan-home", `{"name":"Home"}`)
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	email := func() string { return "plan-" + strings.ToLower(rand.Text()) + "@example.test" }
	e1, e2 := email(), email()
	a, b := verifiedInvitationUser(t, f.budgetFixture, e1, true), verifiedInvitationUser(t, f.budgetFixture, e2, true)
	id, raw := inviteAndIssue(t, f.budgetFixture, worker, admin, home.ID, "one", e1)
	createInvitationFixture(t, f.budgetFixture, admin, home.ID, "one", e1)
	f.limited(f.send("POST", invitationPath(home.ID), admin.token, "two", fmt.Sprintf(`{"email":%q}`, e2)), "members", 2)
	other, _ := inviteAndIssue(t, beta.budgetFixture, worker, admin, home.ID, "two", e2)
	acceptA := func() *httptest.ResponseRecorder {
		return f.send("POST", "/api/v1/household-invitations/accept", a.token, "", fmt.Sprintf(`{"token":%q}`, raw))
	}
	acceptB := func() *httptest.ResponseRecorder {
		return f.send("POST", "/api/v1/household-invitations/"+other+"/accept", b.token, "", "")
	}
	results := obligationRace(acceptA, acceptB)
	denied := planRace(t, results, 204)
	f.check(denied, 409, "INVITATION_UNAVAILABLE")
	supportKeys(t, decodeBudgetFixture[map[string]any](t, denied)["error"].(map[string]any)["details"])
	winner, loser := a, b
	pending := other
	if results[1].Code == 204 {
		winner, loser = b, a
		pending = id
	}
	f.check(f.send("GET", "/api/v1/spaces/"+home.ID+"/plan", loser.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", admin.path()+"/plan", winner.token, "", ""), 404, "NOT_FOUND")
	if p := f.plan(winner, home.ID); len(p.Usage) != 1 || p.Usage[0].Used != 2 {
		t.Fatal("wrong household usage")
	}
	aged := email()
	hash := sha256.Sum256([]byte(aged))
	old := insertAgedInvitation(t, f.budgetFixture, home.ID, admin.user, aged, "2 minutes", "7 days", hash[:])
	resend := invitationPath(home.ID) + "/" + old + "/resend"
	f.limited(f.send("POST", resend, admin.token, "", ""), "members", 2)
	beta.check(beta.send("POST", resend, admin.token, "", ""), 201, "")
	beta.check(beta.send("POST", "/api/v1/household-invitations/"+pending+"/accept", loser.token, "", ""), 204, "")
	if f.plan(admin, home.ID).Usage[0].Used != 3 {
		t.Fatal("existing members lost")
	}
	path := "users/" + winner.user + "/"
	f.post(token, path+"suspend", supportReason, 204)
	f.limited(f.post(token, path+"reactivate", supportReason, 409), "members", 2)
	beta.post(token, path+"reactivate", supportReason, 204)
	f.post(token, "households/"+home.ID+"/grant-plus", supportReason, 204)
	if f.plan(admin, home.ID).Name != "PLUS" || f.plan(admin, admin.space).Name != "FREE" {
		t.Fatal("beneficiary mixup")
	}
	f.post(token, path+"suspend", supportReason, 204)
	f.post(token, path+"reactivate", supportReason, 204)
	grant := decodeBudgetFixture[platform.Household](t, f.post(token, "households/search", searchBody(home.ID), 200)).Plan
	if grant.GrantID == "" {
		t.Fatal("missing household grant")
	}
	panel := decodeBudgetFixture[platform.Operations](t, f.get(token, "operations", 200))
	if panel.ManualPlus == nil || *panel.ManualPlus < 1 {
		t.Fatal("missing manual Plus in panel")
	}
	f.post(token, "households/"+home.ID+"/revoke-plus", fmt.Sprintf(`{"grantId":%q,"reason":"Trial ended"}`, grant.GrantID), 204)
	for _, member := range []budgetUser{admin, loser} {
		p := f.plan(member, home.ID)
		if p.Name != "FREE" || p.Usage[0].Used != 3 || p.Usage[0].Limit == nil || *p.Usage[0].Limit != 2 {
			t.Fatal("household downgrade lost existing members")
		}
	}
	f.limited(f.send("POST", invitationPath(home.ID), admin.token, "three", fmt.Sprintf(`{"email":%q}`, email())), "members", 2)
	f.check(f.send("DELETE", "/api/v1/spaces/"+home.ID+"/membership", loser.token, "", ""), 204, "")
	f.check(f.send("GET", "/api/v1/spaces/"+home.ID+"/plan", loser.token, "", ""), 404, "NOT_FOUND")
}

func TestPlanAccountKinds(t *testing.T) {
	f := newSupport(t).limits(true)
	u := f.register()
	for _, kind := range []string{"CASH", "OTHER_ASSET", "BANK", "CREDIT_CARD"} {
		f.account(u, kind, "0")
	}
	f.check(f.send("POST", u.path()+"/accounts", u.token, "last", `{"name":"Last","type":"BANK","openingBalance":"0"}`), 201, "")
	f.limited(f.send("POST", u.path()+"/accounts", u.token, "card", `{"name":"Card","type":"CREDIT_CARD","openingBalance":"0"}`), "accounts", 5)
	loan := f.createLoanAccount(u, "loan", loanAccountBody("LOAN", "0", "Bank", "100", `"annualRate":"1","termMonths":12,"paymentDay":15,"startDate":"2026-12-01"`))
	due := f.createReceivable(u, "due", receivableBody("Due", "0", "Contact", "100"))
	for _, id := range []string{loan.ID, due.ID} {
		for _, action := range []string{"archive", "reactivate"} {
			f.check(f.send("POST", u.path()+"/accounts/"+id+"/"+action, u.token, "", ""), 200, "")
		}
	}
	if f.plan(u, u.space).Usage[0].Used != 5 {
		t.Fatal("unexpected account count")
	}
}

func TestPlanConcurrentGrantRevoke(t *testing.T) {
	f := newSupport(t)
	_, _, one := f.staff("Owner")
	_, _, two := f.staff("Admin")
	u := f.register()
	path := "users/" + u.user + "/"
	f.post(one, path+"grant-plus", supportReason, 204)
	p := decodeBudgetFixture[platform.User](t, f.post(one, "users/search", searchBody(u.user), 200)).Plan
	body := fmt.Sprintf(`{"grantId":%q,"reason":"Replace grant"}`, p.GrantID)
	pair := obligationRace(func() *httptest.ResponseRecorder { return f.request(one, path+"revoke-plus", body, f.origin) }, func() *httptest.ResponseRecorder { return f.request(two, path+"grant-plus", supportReason, f.origin) })
	f.check(pair[0], 204, "")
	if pair[1].Code != 204 {
		f.check(pair[1], 409, "PLAN_GRANT_CONFLICT")
	}
	plan := f.plan(u, u.space)
	if plan.Enforced || (plan.Name == "PLUS") != (pair[1].Code == 204) {
		t.Fatal("inconsistent grant result")
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(*) FILTER(WHERE revoked_at IS NULL)<=1 AND count(*) FILTER(WHERE revoked_at IS NOT NULL)=1 FROM amuniva.plan_grants WHERE space_id=$1`, u.space)
}
