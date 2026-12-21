//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

type supportFixture struct {
	budgetFixture
	origin string
	auth   *identity.Service
}

func newSupport(t *testing.T) supportFixture {
	f := newBudgetFixture(t)
	cfg := contractConfig()
	cfg.AllowedOrigin = budgetOrigin
	cfg.TOTPKey = [32]byte{23}
	f.handler = newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	return supportFixture{f, cfg.ConsoleOrigin, identity.NewWithTOTP(f.runtime, 0, cfg.TOTPKey)}
}

func (f supportFixture) staff(role string) (budgetUser, string, string) {
	f.t.Helper()
	u := f.register()
	var email string
	if err := f.owner.QueryRow(f.t.Context(), "UPDATE amuniva.users SET email_verified_at=now() WHERE id=$1 RETURNING email", u.user).Scan(&email); err != nil {
		f.t.Fatal(err)
	}
	f.exec("INSERT INTO amuniva.console_roles(user_id,role) VALUES ($1,$2)", u.user, role)
	f.t.Cleanup(func() {
		if _, err := f.owner.Exec(context.Background(), "DELETE FROM amuniva.console_roles WHERE user_id=$1", u.user); err != nil {
			f.t.Error(err)
		}
	})
	start, err := f.auth.BeginConsole(f.t.Context(), email, consolePassword)
	if err != nil {
		f.t.Fatal(err)
	}
	login, err := f.auth.CompleteConsole(f.t.Context(), start.Challenge, consoleOTP(f.t, start.Secret, 0), "")
	if err != nil {
		f.t.Fatal(err)
	}
	return u, email, login.Token
}

func (f supportFixture) request(token, path, body, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", f.origin+"/console/api/v1/"+path, strings.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", consoleSession+"="+token)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}
func (f supportFixture) post(token, path, body string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	w := f.request(token, path, body, f.origin)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		f.t.Fatalf("console response %d, want %d with no-store", w.Code, status)
	}
	return w
}
func searchBody(q string) string { return fmt.Sprintf(`{"query":%q}`, q) }

const supportReason = `{"reason":"Security review"}`

func TestConsoleSupportPermissions(t *testing.T) {
	for _, role := range []string{"Viewer", "Support", "Billing", "Admin", "Owner"} {
		t.Run(role, func(t *testing.T) {
			f := newSupport(t)
			actor, _, token := f.staff(role)
			u := f.register()
			home := createHouseholdFixture(t, f.budgetFixture, u, "create", `{"name":"Casa"}`)
			f.exec("DELETE FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_verification.requested'", u.user)
			path := "users/" + u.user + "/"
			read := role != "Viewer"
			support := read && role != "Billing"
			moderate := role == "Owner" || role == "Admin"
			for _, tc := range []struct {
				path, body, action, target string
				allowed                    bool
				status                     int
			}{
				{"users/search", searchBody(u.user), "USER_SEARCH", u.user, read, 200},
				{"households/search", searchBody(home.ID), "HOUSEHOLD_SEARCH", home.ID, read, 200},
				{path + "resend-verification", "", "RESEND_VERIFICATION", u.user, support, 204},
				{path + "revoke-sessions", "", "REVOKE_SESSIONS", u.user, support, 204},
				{path + "suspend", supportReason, "SUSPEND", u.user, moderate, 204},
				{path + "reactivate", supportReason, "REACTIVATE", u.user, moderate, 204},
			} {
				f.post(actor.token, tc.path, tc.body, 401)
				if f.request(token, tc.path, tc.body, budgetOrigin).Code != 403 {
					t.Fatal("origin accepted")
				}
				if !tc.allowed {
					f.post(token, tc.path, tc.body, 403)
					if tc.status == 204 {
						deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.console_events WHERE actor_id=$1 AND target_id=$2 AND action=$3 AND NOT success AND reason IS NULL`, actor.user, tc.target, tc.action)
					}
					continue
				}
				f.post(token, tc.path, tc.body, tc.status)
				deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.console_events
 WHERE actor_id=$1 AND target_id=$2 AND action=$3 AND success
 AND (action NOT IN ('SUSPEND','REACTIVATE') OR reason='Security review')`, actor.user, tc.target, tc.action)
			}
			if support {
				deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.user_sessions WHERE user_id=$1 AND revoked_at IS NULL)
 AND (SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_verification.requested'
 AND payload=jsonb_build_object('user_id',$1::uuid))=1`, u.user)
				w := f.post(token, path+"resend-verification", "", 429)
				if w.Header().Get("Retry-After") == "" {
					t.Fatal("no account cooldown")
				}
				deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 FROM amuniva.console_events WHERE actor_id=$1 AND target_id=$2 AND action='RESEND_VERIFICATION' AND NOT success`, actor.user, u.user)
				f.post(token, "users/"+actor.user+"/resend-verification", "", 404)
			} else {
				deletionAssert(t, f.budgetFixture, `SELECT EXISTS(SELECT FROM amuniva.user_sessions WHERE user_id=$1 AND revoked_at IS NULL)
 AND NOT EXISTS(SELECT FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_verification.requested')`, u.user)
			}
			if read {
				f.exec("UPDATE amuniva.console_roles SET role='Viewer' WHERE user_id=$1", actor.user)
				f.post(token, "users/search", searchBody(u.user), 403)
			}
		})
	}
}

func supportKeys(t *testing.T, v any, keys ...string) {
	t.Helper()
	row := v.(map[string]any)
	for key := range row {
		if !slices.Contains(keys, key) {
			t.Fatalf("unexpected field %q", key)
		}
	}
	if len(row) != len(keys) {
		t.Fatal("incomplete metadata")
	}
}

func TestConsoleSupportPrivacy(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Billing")
	u, former := f.register(), f.register()
	home := createHouseholdFixture(t, f.budgetFixture, u, "create", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f.budgetFixture, home.ID, former.user, "MEMBER")
	f.exec("INSERT INTO amuniva.plan_grants(space_id,version,granted_by) VALUES ($1,1,$2),($3,1,$2)", former.space, actor.user, home.ID)
	f.account(u, "BANK", "12345")
	var email string
	if err := f.owner.QueryRow(t.Context(), "SELECT email FROM amuniva.users WHERE id=$1", u.user).Scan(&email); err != nil {
		t.Fatal(err)
	}
	f.check(f.send("POST", deletePath, former.token, "close", deleteBody), 202, "")
	closed := decodeBudgetFixture[map[string]any](t, f.post(token, "users/search", searchBody(former.user), 200))
	if closed["status"] != "CLOSED" || closed["deletionScheduledAt"] == nil {
		t.Fatal("missing scheduled deletion")
	}
	f.exec("UPDATE amuniva.users SET deletion_scheduled_at=now()-interval '1 day' WHERE id=$1", former.user)
	if done, err := db.NewOutboxStore(spaceTestPool(t, "DB_TEST_WORKER_URL")).PurgeDueAccount(t.Context()); err != nil || !done {
		t.Fatal("purge failed", err)
	}
	f.post(token, "users/search", searchBody(former.user), 404)
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.plan_grants WHERE space_id=$1) AND EXISTS(SELECT FROM amuniva.plan_grants WHERE space_id=$2)", former.space, home.ID)
	for _, q := range []string{" " + strings.ToUpper(email) + " ", u.user} {
		row := decodeBudgetFixture[map[string]any](t, f.post(token, "users/search", searchBody(q), 200))
		supportKeys(t, row, "plan", "userId", "email", "status", "createdAt", "verified", "totp", "lastLogin", "sessions", "legalVersion", "acceptedAt", "households")
		if row["userId"] != u.user || row["sessions"] != float64(1) || row["legalVersion"] != identity.LegalVersion || row["verified"] != false || row["totp"] != false {
			t.Fatal("wrong user metadata")
		}
		homes := row["households"].([]any)
		if len(homes) != 1 || homes[0].(map[string]any)["householdId"] != home.ID {
			t.Fatal("unexpected membership")
		}
		supportKeys(t, homes[0], "householdId", "name")
	}
	f.post(token, "households/search", searchBody(u.space), 404)
	w := f.post(token, "households/search", searchBody(home.ID), 200)
	row := decodeBudgetFixture[map[string]any](t, w)
	supportKeys(t, row, "plan", "householdId", "name", "createdAt", "members")
	members := row["members"].([]any)
	if len(members) != 2 || strings.Contains(w.Body.String(), former.user) || strings.Contains(w.Body.String(), "@") {
		t.Fatal("member privacy")
	}
	supportKeys(t, members[0], "userId", "status", "role", "joinedAt")
	supportKeys(t, members[1], "status", "role", "joinedAt")
	f.post(token, "users/search", searchBody("budget-"), 400)
	f.post(token, "users/search", searchBody("missing@example.test"), 404)
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=8 AND count(*) FILTER(WHERE target_id IS NULL AND NOT success)=4
 AND NOT bool_or(to_jsonb(e)::text LIKE '%@%') FROM amuniva.console_events e WHERE actor_id=$1 AND action IN ('USER_SEARCH','HOUSEHOLD_SEARCH')`, actor.user)
	for range 6 {
		f.post(token, "users/search", searchBody("missing@example.test"), 404)
	}
	// Two concurrent requests for the same actor must share the final slot.
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- f.request(token, "users/search", searchBody(u.user), f.origin).Code }()
	}
	codes := []int{<-results, <-results}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 429}) {
		t.Fatal("actor quota race", codes)
	}
	if f.post(token, "households/search", searchBody(home.ID), 429).Header().Get("Retry-After") == "" {
		t.Fatal("missing actor quota")
	}
}

func TestConsoleSupportSuspension(t *testing.T) {
	f := newSupport(t)
	owner, _, _ := f.staff("Owner")
	actor, _, token := f.staff("Admin")
	target, email, session := f.staff("Support")
	path := "users/" + target.user + "/"
	f.post(token, "users/"+actor.user+"/suspend", supportReason, 403)
	profile := decodeBudgetFixture[map[string]any](t, f.post(token, "users/search", searchBody(owner.user), 200))
	if profile["consoleOwner"] != true {
		t.Fatal("missing Owner protection")
	}
	limited := decodeBudgetFixture[map[string]any](t, f.post(session, "users/search", searchBody(owner.user), 200))
	if _, exists := limited["consoleOwner"]; exists {
		t.Fatal("exposed Owner role to support")
	}
	f.post(token, "users/"+owner.user+"/suspend", supportReason, 403)
	for _, body := range []string{`{}`, `{"reason":" "}`, `{"reason":"a@example.test"}`, fmt.Sprintf(`{"reason":%q}`, strings.Repeat("a", 121))} {
		f.post(token, path+"suspend", body, 400)
	}
	f.post(token, path+"revoke-sessions", "", 204)
	f.post(session, "users/search", searchBody(target.user), 200)
	f.check(f.send("GET", "/api/v1/me/profile", target.token, "", ""), 401, "UNAUTHENTICATED")
	login, err := f.auth.Login(t.Context(), email, consolePassword)
	if err != nil {
		t.Fatal(err)
	}
	f.post(token, path+"suspend", supportReason, 204)
	f.post(session, "users/search", searchBody(target.user), 401)
	f.check(f.send("GET", "/api/v1/me/profile", login.Token, "", ""), 401, "UNAUTHENTICATED")
	deletionAssert(t, f.budgetFixture, "SELECT NOT EXISTS(SELECT FROM amuniva.user_sessions WHERE user_id=$1 AND revoked_at IS NULL)", target.user)
	credentials := fmt.Sprintf(`{"email":%q,"password":%q}`, email, consolePassword)
	f.check(f.send("POST", "/api/v1/auth/login", "", "", credentials), 401, "INVALID_CREDENTIALS")
	f.check(f.post("", "login", credentials, 401), 401, "INVALID_CREDENTIALS")
	f.post(token, path+"reactivate", `{"reason":""}`, 400)
	f.post(token, path+"reactivate", supportReason, 204)
	if _, err := f.auth.Login(t.Context(), email, consolePassword); err != nil {
		t.Fatal(err)
	}
	f.post(session, "users/search", searchBody(target.user), 401)
	closed := f.register()
	f.check(f.send("POST", deletePath, closed.token, "close", deleteBody), 202, "")
	for _, action := range []string{"suspend", "reactivate"} {
		f.post(token, "users/"+closed.user+"/"+action, supportReason, 404)
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(DISTINCT action)=2 FROM amuniva.console_events
 WHERE actor_id=$1 AND target_id=$2 AND action IN ('SUSPEND','REACTIVATE') AND NOT success AND reason IS NULL`, actor.user, closed.user)
	racer := f.register()
	result := make(chan int, 1)
	go func() { result <- f.send("POST", deletePath, racer.token, "race", deleteBody).Code }()
	status := f.request(token, "users/"+racer.user+"/suspend", supportReason, f.origin).Code
	closeStatus := <-result
	suspended := status == 204 && closeStatus == 401
	closedFirst := status == 404 && closeStatus == 202
	if !suspended && !closedFirst {
		t.Fatalf("suspend %d vs closure %d", status, closeStatus)
	}
}

func TestConsoleSupportHouseholdLimits(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Admin")
	admin, member := f.register(), f.register()
	home := createHouseholdFixture(t, f.budgetFixture, admin, "create", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f.budgetFixture, home.ID, member.user, "MEMBER")
	f.post(token, "users/"+admin.user+"/suspend", supportReason, 409)
	f.check(f.send("GET", "/api/v1/me/profile", admin.token, "", ""), 200, "")
	f.post(token, "users/"+member.user+"/suspend", supportReason, 204)
	for range 5 {
		addHouseholdFixtureMember(f.budgetFixture, home.ID, f.register().user, "MEMBER")
	}
	f.post(token, "users/"+member.user+"/reactivate", supportReason, 409)
	deletionAssert(t, f.budgetFixture, `SELECT status='SUSPENDED' FROM amuniva.users WHERE id=$1`, member.user)
}

func TestConsoleSupportHourlyLimit(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Support")
	u := f.register()
	f.exec("DELETE FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_verification.requested'", u.user)
	for _, age := range []string{"30 minutes", "15 minutes", "5 minutes"} {
		f.exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at)
 VALUES('identity.email_verification.requested','user',$1,jsonb_build_object('user_id',$1::uuid),now()-$2::interval)`, u.user, age)
	}
	w := f.post(token, "users/"+u.user+"/resend-verification", "", 429)
	seconds, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || seconds <= 900 || seconds > 1800 {
		t.Fatal("incorrect hourly delay")
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=3 FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_verification.requested'`, u.user)
}

// The production user lock and deletion constraint normally prevent a stale
// status. Force a mismatched predicate without weakening either protection.
type staleStatusPool struct{ databasePool }
type staleStatusTx struct{ pgx.Tx }

func (p staleStatusPool) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := p.databasePool.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return staleStatusTx{tx}, nil
}

func (tx staleStatusTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.HasPrefix(sql, "-- name: ConsoleChangeStatus ") {
		args[2] = "CLOSED" // previous_status
	}
	return tx.Tx.Exec(ctx, sql, args...)
}

func TestConsoleSupportStaleStatus(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Admin")
	target := f.register()
	f.handler = newServer(contractConfig(), slog.New(slog.DiscardHandler), staleStatusPool{f.runtime}).Handler
	f.post(token, "users/"+target.user+"/suspend", supportReason, 404)
	deletionAssert(t, f.budgetFixture, `SELECT (SELECT count(*) FROM amuniva.console_events
 WHERE actor_id=$1 AND target_id=$2 AND action='SUSPEND' AND NOT success AND reason IS NULL)=1
 AND EXISTS(SELECT FROM amuniva.user_sessions WHERE user_id=$2 AND kind='USER' AND revoked_at IS NULL)
 AND EXISTS(SELECT FROM amuniva.users WHERE id=$2 AND status='ACTIVE')`, actor.user, target.user)
	f.post(token, "users/search", searchBody(target.user), 200)
}

func TestConsoleSupportQueryLength(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Billing")
	u := f.register()
	home := createHouseholdFixture(t, f.budgetFixture, u, "create", `{"name":"Casa"}`)
	for path, id := range map[string]string{"users/search": u.user, "households/search": home.ID} {
		padded := strings.Repeat(" ", 254-len(id)) + id
		f.post(token, path, searchBody(padded), 200)
		f.post(token, path, searchBody(padded+" "), 400)
	}
	deletionAssert(t, f.budgetFixture, `SELECT count(*)=2 FROM amuniva.console_events WHERE actor_id=$1
 AND action IN ('USER_SEARCH','HOUSEHOLD_SEARCH') AND NOT success AND target_id IS NULL`, actor.user)
}

func TestConsoleSupportOwnerVisibilityAfterRoleChange(t *testing.T) {
	f := newSupport(t)
	owner, _, _ := f.staff("Owner")
	admin, _, token := f.staff("Admin")
	service := platform.New(f.runtime)
	actor, err := service.Authorize(t.Context(), token, platform.Directory)
	if err != nil {
		t.Fatal(err)
	}
	// Both roles can search. Simulate a downgrade between the initial check
	// and the locked read, independent of the normal session revocation.
	f.exec("UPDATE amuniva.console_roles SET role='Billing' WHERE user_id=$1", admin.user)
	if _, err := service.SearchUser(t.Context(), actor, owner.user); !errors.Is(err, identity.ErrConsoleDenied) {
		t.Fatal("stale role used for user details", err)
	}
	row := decodeBudgetFixture[map[string]any](t, f.post(token, "users/search", searchBody(owner.user), 200))
	if _, ok := row["consoleOwner"]; ok {
		t.Fatal("exposed Owner role to billing")
	}
}
