//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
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
		{"goals", `{"name":"G%d","target":"8"}`, 4, 200},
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
			if p.Enforced || p.Name != "FREE" || len(p.Usage) != 4 || p.Usage[3].Resource != spaces.EventBudgets {
				t.Fatal("wrong beta plan")
			}
			for _, usage := range p.Usage {
				if usage.Limit != nil || usage.Resource == "movements" {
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
	for _, server := range []supportFixture{f, beta} {
		if p := server.plan(winner, home.ID); len(p.Usage) != 3 || p.Usage[0].Used != 2 {
			t.Error("member usage must not reveal pending invitations")
		}
		if p := server.plan(admin, home.ID); len(p.Usage) != 3 || p.Usage[0].Used != 3 {
			t.Error("admin usage must include the remaining pending invitation")
		}
	}
	aged := email()
	hash := sha256.Sum256([]byte(aged))
	old := insertAgedInvitation(t, f.budgetFixture, home.ID, admin.user, aged, "2 minutes", "7 days", hash[:])
	resend := invitationPath(home.ID) + "/" + old + "/resend"
	f.limited(f.send("POST", resend, admin.token, "", ""), "members", 2)
	resent := beta.send("POST", resend, admin.token, "", "")
	beta.check(resent, 201, "")
	resentID := decodeBudgetFixture[struct{ ID string }](t, resent).ID
	f.check(f.send("DELETE", invitationPath(home.ID)+"/"+resentID, admin.token, "", ""), 204, "")
	beta.check(beta.send("POST", "/api/v1/household-invitations/"+pending+"/accept", loser.token, "", ""), 204, "")
	if f.plan(admin, home.ID).Usage[0].Used != 3 {
		t.Fatal("existing members lost")
	}
	path := "users/" + winner.user + "/"
	f.post(token, path+"suspend", supportReason, 204)
	f.post(token, path+"reactivate", supportReason, 204)
	f.post(token, path+"suspend", supportReason, 204)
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
	f.post(token, path+"suspend", supportReason, 204)
	f.post(token, path+"reactivate", supportReason, 204)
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

func TestConsolePlanSelf(t *testing.T) {
	for _, role := range []string{"Owner", "Admin"} {
		for _, kind := range []string{"users", "households"} {
			t.Run(role+"/"+kind, func(t *testing.T) {
				f := newSupport(t).limits(true)
				actor, _, token := f.staff(role)
				id, prefix := actor.user, "SELF_USER_PLUS_"
				if kind == "households" {
					id = createHouseholdFixture(t, f.budgetFixture, actor, "own-home", `{"name":"Own"}`).ID
					prefix = "SELF_HOUSEHOLD_PLUS_"
				}
				path := kind + "/" + id + "/"
				want := 204
				if role == "Admin" {
					want = 403
				}
				f.post(token, path+"grant-plus", supportReason, want)
				if role == "Admin" {
					_, _, other := f.staff("Owner")
					f.post(other, path+"grant-plus", supportReason, 204)
				}
				p := decodeBudgetFixture[struct{ Plan platform.Plan }](t, f.post(token, kind+"/search", searchBody(id), 200)).Plan
				body := fmt.Sprintf(`{"grantId":%q,"reason":"End trial"}`, p.GrantID)
				f.post(token, path+"revoke-plus", body, want)
				deletionAssert(t, f.budgetFixture, `SELECT count(*)=2 AND count(DISTINCT action)=2 AND bool_and(success=$5 AND (reason IS NOT NULL)=$5)
FROM amuniva.console_events WHERE actor_id=$1 AND target_id=$2 AND action IN ($3,$4)`, actor.user, id, prefix+"GRANT", prefix+"REVOKE", role == "Owner")
			})
		}
	}
}

func TestPlanGrantExpiryBounds(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Admin")
	u := f.register()
	for _, expiry := range []string{"9999-12-31T23:00:00-02:00", time.Now().UTC().AddDate(10, 0, 1).Format(time.RFC3339)} {
		w := f.request(token, "users/"+u.user+"/grant-plus", fmt.Sprintf(`{"reason":"Security review","expiresAt":%q}`, expiry), f.origin)
		if w.Code != 400 {
			t.Errorf("invalid expiry: got %d, expected 400", w.Code)
		}
	}
	w := f.request(token, "users/search", searchBody(u.user), f.origin)
	if w.Code != 200 || w.Body.Len() == 0 {
		t.Errorf("search returned %d with %d bytes", w.Code, w.Body.Len())
	}
	_, err := f.owner.Exec(t.Context(), `INSERT INTO amuniva.plan_grants(space_id,version,granted_by,expires_at) VALUES($1,1,$2,statement_timestamp()+interval '11 years')`, actor.space, actor.user)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "plan_grants_check" {
		t.Error("missing expiry check")
	}
}

func TestPlanInviteCapacityPrivacy(t *testing.T) {
	beta := newSupport(t)
	f := beta.limits(true)
	admin := f.register()
	home := createHouseholdFixture(t, f.budgetFixture, admin, "privacy-home", `{"name":"Home"}`)
	email := "capacity-" + strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f.budgetFixture, email, true)
	id, raw := inviteAndIssue(t, f.budgetFixture, spaceTestPool(t, "DB_TEST_WORKER_URL"), admin, home.ID, "invite", email)
	for i := range 5 {
		f.exec(`WITH fixture AS (INSERT INTO amuniva.users(email) VALUES (uuidv7()::text||'@example.test') RETURNING id)
 INSERT INTO amuniva.space_memberships(space_id,space_kind,user_id,role) SELECT $1,'HOUSEHOLD',id,'MEMBER' FROM fixture`, home.ID)
		if i == 0 || i == 4 {
			for _, w := range []*httptest.ResponseRecorder{
				f.send("POST", "/api/v1/household-invitations/"+id+"/accept", target.token, "", ""),
				f.send("POST", "/api/v1/household-invitations/accept", target.token, "", fmt.Sprintf(`{"token":%q}`, raw)),
			} {
				f.check(w, 409, "INVITATION_UNAVAILABLE")
				supportKeys(t, decodeBudgetFixture[map[string]any](t, w)["error"].(map[string]any)["details"])
			}
		}
	}
	beta.check(beta.send("POST", "/api/v1/household-invitations/"+id+"/accept", target.token, "", ""), 409, "HOUSEHOLD_FULL")
}

func TestConsolePlanSerializationFailure(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Admin")
	u := f.register()
	f.exec(`INSERT INTO amuniva.auth_events(user_id,event_type,occurred_at) VALUES($1,'LOGIN_SUCCEEDED','10000-01-01 00:00:00+00')`, u.user)
	var logs strings.Builder
	f.handler = newServer(contractConfig(), slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError})), f.runtime).Handler
	f.check(f.post(token, "users/search", searchBody(u.user), 500), 500, "INTERNAL_ERROR")
	if !strings.Contains(logs.String(), "console response encoding failed") {
		t.Error("missing serialization log")
	}
	for _, private := range []string{token, u.user, u.space, "@", "10000-01-01", "lastLogin", "users/search"} {
		if strings.Contains(logs.String(), private) {
			t.Error("private data in serialization log")
		}
	}
}

func TestPlanSuspensionPreservesMembership(t *testing.T) {
	f := newSupport(t).limits(true)
	_, _, token := f.staff("Admin")
	admin := f.register()
	home := createHouseholdFixture(t, f.budgetFixture, admin, "home", `{"name":"Home"}`)
	memberEmail := "member-" + strings.ToLower(rand.Text()) + "@example.test"
	member := verifiedInvitationUser(t, f.budgetFixture, memberEmail, true)
	addHouseholdFixtureMember(f.budgetFixture, home.ID, member.user, "MEMBER")
	path := "users/" + member.user + "/"
	f.post(token, path+"suspend", supportReason, 204)
	email := "new-" + strings.ToLower(rand.Text()) + "@example.test"
	target := verifiedInvitationUser(t, f.budgetFixture, email, true)
	id, _ := inviteAndIssue(t, f.budgetFixture, spaceTestPool(t, "DB_TEST_WORKER_URL"), admin, home.ID, "invite", email)
	f.check(f.send("POST", "/api/v1/household-invitations/"+id+"/accept", target.token, "", ""), 204, "")
	f.post(token, path+"reactivate", supportReason, 204)
	session, err := f.auth.Login(t.Context(), memberEmail, "invitation-long-test-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	member.token = session.Token
	if f.plan(member, home.ID).Usage[0].Used != 3 || f.plan(member, member.space).Name != "FREE" {
		t.Fatal("reactivation failed to restore both spaces")
	}
}

func TestPlanHouseholdListPolicy(t *testing.T) {
	beta := newSupport(t)
	u := beta.register()
	h := createHouseholdFixture(t, beta.budgetFixture, u, "home", `{"name":"Home"}`)
	for _, on := range []bool{true, false} {
		server := beta.limits(on)
		w := server.send("GET", "/api/v1/spaces", u.token, "", "")
		server.check(w, 200, "")
		rows := decodeBudgetFixture[[]map[string]any](t, w)
		if len(rows) != 2 {
			t.Fatal("unexpected membership count")
		}
		for _, r := range rows {
			if on && r["id"] == h.ID {
				if r["planLimitsEnforced"] != true {
					t.Error("missing commercial limits marker")
				}
				supportKeys(t, r, "id", "kind", "name", "currencyCode", "role", "planLimitsEnforced")
			} else {
				supportKeys(t, r, "id", "kind", "name", "currencyCode", "role")
			}
		}
	}
}

func TestConsolePlanInvalidSelfReason(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Admin")
	own := createHouseholdFixture(t, f.budgetFixture, actor, "own-home", `{"name":"Own"}`)
	for _, target := range []struct{ kind, id, prefix string }{{"users", actor.user, "SELF_USER_PLUS_"}, {"households", own.ID, "SELF_HOUSEHOLD_PLUS_"}} {
		t.Run(target.kind, func(t *testing.T) {
			path := target.kind + "/" + target.id + "/"
			f.post(token, path+"grant-plus", `{"reason":"x"}`, 400)
			f.post(token, path+"revoke-plus", fmt.Sprintf(`{"reason":"x","grantId":%q}`, own.ID), 400)
			deletionAssert(t, f.budgetFixture, `SELECT count(*)=2 AND count(DISTINCT action)=2 AND bool_and(NOT success AND reason IS NULL)
FROM amuniva.console_events WHERE actor_id=$1 AND target_id=$2 AND action IN ($3,$4)`, actor.user, target.id, target.prefix+"GRANT", target.prefix+"REVOKE")
		})
	}
}

// Replace a validated parameter immediately before the actual PostgreSQL
// insert to exercise database-only rejections without changing either clock.
type planCheckPool struct {
	databasePool
	expiry bool
}
type planCheckTx struct {
	pgx.Tx
	expiry bool
}

func (p planCheckPool) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := p.databasePool.BeginTx(ctx, opts)
	return planCheckTx{tx, p.expiry}, err
}
func (tx planCheckTx) Begin(ctx context.Context) (pgx.Tx, error) {
	child, err := tx.Tx.Begin(ctx)
	return planCheckTx{child, tx.expiry}, err
}
func (tx planCheckTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.HasPrefix(sql, "-- name: GrantPlus ") {
		if tx.expiry {
			args[3] = pgtype.Timestamptz{Time: time.Now().AddDate(11, 0, 0), Valid: true}
		} else {
			args[1] = int32(999)
		}
	}
	return tx.Tx.Exec(ctx, sql, args...)
}
func TestConsolePlanDatabaseCheck(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Admin")
	u := f.register()
	body := fmt.Sprintf(`{"reason":"Beta trial","expiresAt":%q}`, time.Now().UTC().AddDate(1, 0, 0).Format(time.RFC3339))
	for _, expiry := range []bool{false, true} {
		f.handler = newServer(contractConfig(), slog.New(slog.DiscardHandler), planCheckPool{f.runtime, expiry}).Handler
		w := f.request(token, "users/"+u.user+"/grant-plus", body, f.origin)
		if expiry {
			f.check(w, 400, "VALIDATION_FAILED")
			if !strings.Contains(w.Body.String(), `"fields":["expiresAt"]`) {
				t.Error("wrong validation field")
			}
		} else {
			f.check(w, 500, "INTERNAL_ERROR")
		}
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 AND bool_and(NOT success AND reason IS NULL) FROM amuniva.console_events
 WHERE actor_id=$1 AND target_id=$2 AND action='USER_PLUS_GRANT'`, actor.user, u.user)
	if f.plan(u, u.space).Name != "FREE" {
		t.Fatal("failed insert granted benefits")
	}
}

func TestPlanHouseholdGoals(t *testing.T) {
	f := newSupport(t).limits(true)
	a, b := f.register(), f.register()
	h := createHouseholdFixture(t, f.budgetFixture, a, "home", `{"name":"Home"}`)
	addHouseholdFixtureMember(f.budgetFixture, h.ID, b.user, "MEMBER")
	root := privacySpacePrefix + h.ID
	path := root + "/household-goals"
	create := func(server supportFixture, u budgetUser, i int) *httptest.ResponseRecorder {
		return server.send("POST", path, u.token, fmt.Sprintf("h%d", i), fmt.Sprintf(`{"name":"H%d","target":"10"}`, i))
	}
	for i := range 4 {
		f.check(f.send("POST", a.path()+"/goals", a.token, fmt.Sprintf("p%d", i), fmt.Sprintf(`{"name":"P%d","target":"10"}`, i)), 201, "")
	}
	for i := range 3 {
		f.check(create(f, a, i), 201, "")
	}
	results := obligationRace(func() *httptest.ResponseRecorder { return create(f, a, 3) }, func() *httptest.ResponseRecorder { return create(f, b, 4) })
	f.limited(planRace(t, results, 201), "goals", 4)
	replay := create(f, a, 0)
	f.check(replay, 201, "")
	checkUsage := func(server supportFixture, used int64, limited bool) {
		t.Helper()
		p := server.plan(b, h.ID)
		if len(p.Usage) != 3 || p.Usage[1].Resource != spaces.Goals || p.Usage[1].Used != used || (p.Usage[1].Limit != nil) != limited || (limited && *p.Usage[1].Limit != 4) {
			t.Fatal("unexpected household goal count or limit")
		}
	}
	checkUsage(f, 4, true)
	f.limited(create(f, b, 5), "goals", 4)
	beta := f.limits(false)
	f.check(create(beta, b, 5), 201, "")
	checkUsage(beta, 5, false)
	checkUsage(f, 5, true)
	bank := f.account(a, "BANK", "10")
	g := commonGoal{budgetFixture: f.budgetFixture, home: root, path: path, a: a, b: b, bank: bank, goal: path + "/" + decodeBudgetFixture[struct{ ID string }](t, replay).ID}
	g.pay = fmt.Sprintf(`{"accountId":%q,"categoryId":%q,"description":"Trip","expenseDate":"2026-11-30","totalMinor":"100000"}`, bank, f.category(a, "EXPENSE", 0))
	g.fund(a, bank, "CONTRIBUTION", "5", "fund", 201, "")
	g.fund(a, bank, "WITHDRAWAL", "2", "withdraw", 201, "")
	g.spend("300")
	change := func(status string) *httptest.ResponseRecorder {
		return f.send("PUT", g.goal, a.token, "", fmt.Sprintf(`{"name":"H0","target":"10","status":%q}`, status))
	}
	f.check(change("ARCHIVED"), 200, "")
	checkUsage(f, 4, true)
	f.limited(change("ACTIVE"), "goals", 4)
	_, _, token := f.staff("Admin")
	f.post(token, "households/"+h.ID+"/grant-plus", supportReason, 204)
	f.check(change("ACTIVE"), 200, "")
	f.check(create(f, b, 6), 201, "")
	checkUsage(f, 6, false)
	f.limited(f.send("POST", a.path()+"/goals", a.token, "p5", `{"name":"P5","target":"10"}`), "goals", 4)
}
