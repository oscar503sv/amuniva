//go:build integration

package main

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

const householdsPath = "/api/v1/households"

type householdResponse struct {
	ID, Kind, Name, CurrencyCode, Role string
}

func createHouseholdFixture(t *testing.T, f budgetFixture, actor budgetUser, key, body string) householdResponse {
	t.Helper()
	w := f.send("POST", householdsPath, actor.token, key, body)
	f.check(w, 201, "")
	row := decodeBudgetFixture[householdResponse](t, w)
	if !transactions.ParseID(row.ID).Valid || row.ID[14] != '7' || w.Header().Get("Location") != "/api/v1/spaces/"+row.ID {
		t.Fatalf("unexpected household ID or location: %s", w.Header().Get("Location"))
	}
	return row
}

func addHouseholdFixtureMember(f budgetFixture, spaceID, userID, role string) {
	f.exec(`INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		VALUES ($1, 'HOUSEHOLD', $2, $3)`, spaceID, userID, role)
}

func TestHouseholdRoutesAndPermissions(t *testing.T) {
	f := newBudgetFixture(t)
	admin, member, outsider := f.register(), f.register(), f.register()
	f.exec("UPDATE amuniva.users SET display_name = $1 WHERE id = $2", "Visible Member", member.user)
	for _, body := range []string{`{}`, `{"name":null}`, `{"name":"  "}`, `{"name":"a","kind":"PERSONAL"}`, `{"name":"a","name":"b"}`} {
		f.check(f.send("POST", householdsPath, admin.token, "invalid", body), 400, "VALIDATION_FAILED")
	}
	f.check(f.send("POST", householdsPath, admin.token, "", `{"name":"Casa"}`), 400, "VALIDATION_FAILED")

	home := createHouseholdFixture(t, f, admin, "create", `{"name":"  Casa privada  "}`)
	if home.Kind != "HOUSEHOLD" || home.Name != "Casa privada" || home.CurrencyCode != "USD" || home.Role != "ADMIN" {
		t.Fatalf("unexpected household response: %+v", home)
	}
	if replay := createHouseholdFixture(t, f, admin, "create", `{"name":"Casa privada"}`); replay != home {
		t.Fatalf("canonical replay differs: %+v", replay)
	}
	f.check(f.send("POST", householdsPath, admin.token, "create", `{"name":"Changed"}`), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("POST", householdsPath, admin.token, "second", `{"name":"Second"}`), 409, "HOUSEHOLD_LIMIT_REACHED")
	addHouseholdFixtureMember(f, home.ID, member.user, "MEMBER")
	otherHome := createHouseholdFixture(t, f, outsider, "create", `{"name":"Another home"}`)

	root := "/api/v1/spaces/" + home.ID
	list := root + "/members"
	adminPath := list + "/" + admin.user
	memberPath := list + "/" + member.user
	outsidePath := list + "/" + outsider.user

	for _, op := range []struct{ method, suffix, body string }{
		{"PATCH", "", `{"name":"Changed"}`},
		{"GET", "/members", ""},
		{"PATCH", "/members/" + member.user, `{"role":"ADMIN"}`},
		{"DELETE", "/members/" + member.user, ""},
	} {
		f.check(f.send(op.method, root+op.suffix, outsider.token, "", op.body), 404, "NOT_FOUND")
		f.check(f.send(op.method, admin.path()+op.suffix, admin.token, "", op.body), 404, "NOT_FOUND")
	}
	f.check(f.send("PATCH", root, member.token, "", `{"name":"Changed"}`), 403, "FORBIDDEN")
	f.check(f.send("PATCH", adminPath, member.token, "", `{"role":"MEMBER"}`), 403, "FORBIDDEN")
	f.check(f.send("DELETE", adminPath, member.token, "", ""), 403, "FORBIDDEN")
	f.check(f.send("PATCH", outsidePath, admin.token, "", `{"role":"ADMIN"}`), 404, "NOT_FOUND")
	f.check(f.send("DELETE", outsidePath, admin.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", "/api/v1/spaces/"+otherHome.ID+"/members", admin.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("PATCH", memberPath, admin.token, "", `{"role":"OWNER"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", adminPath, admin.token, "", `{"role":"MEMBER"}`), 409, "LAST_ADMIN")
	f.check(f.send("DELETE", adminPath, admin.token, "", ""), 409, "HOUSEHOLD_SELF_REMOVAL")

	w := f.send("GET", list, member.token, "", "")
	f.check(w, 200, "")
	members := decodeBudgetFixture[[]map[string]any](t, w)
	if len(members) != 2 {
		t.Fatalf("expected two active members, got %d", len(members))
	}
	for _, row := range members {
		if len(row) != 5 || row["joinedAt"] == nil {
			t.Fatalf("unexpected member fields: %v", row)
		}
		if row["id"] == member.user && (row["displayName"] != "Visible Member" || row["role"] != "MEMBER" || row["isSelf"] != true) {
			t.Fatalf("unexpected member display: %v", row)
		}
		if row["id"] == admin.user && (row["role"] != "ADMIN" || row["isSelf"] != false) {
			t.Fatalf("unexpected admin display: %v", row)
		}
	}

	const rename = `{"name":"  Renamed Household  "}`
	w = f.send("PATCH", root, admin.token, "", rename)
	f.check(w, 200, "")
	if got := decodeBudgetFixture[householdResponse](t, w); got.Name != "Renamed Household" {
		t.Fatalf("unexpected renamed household: %+v", got)
	}
	f.check(f.send("PATCH", root, admin.token, "", rename), 200, "")
	f.check(f.send("PATCH", memberPath, admin.token, "", `{"role":"ADMIN"}`), 204, "")
	authorization := spaces.New(f.runtime)
	principal, err := identity.New(f.runtime, 0).ValidateSession(t.Context(), member.token)
	if err != nil {
		t.Fatal(err)
	}
	spaceID := transactions.ParseID(home.ID)
	stale, err := authorization.Authorize(t.Context(), principal, spaceID)
	if err != nil || stale.Role() != spaces.RoleAdmin {
		t.Fatalf("member was not promoted: %v", err)
	}
	f.check(f.send("PATCH", memberPath, admin.token, "", `{"role":"MEMBER"}`), 204, "")
	f.check(f.send("PATCH", memberPath, admin.token, "", `{"role":"MEMBER"}`), 204, "")
	if current, err := authorization.Authorize(t.Context(), principal, spaceID); err != nil || current.Role() != spaces.RoleMember {
		t.Fatalf("demotion not reflected in Authorize: %v", err)
	}
	service := spaces.NewHouseholds(f.runtime)
	if _, err := service.Rename(t.Context(), stale, "Using stale grant"); !errors.Is(err, spaces.ErrHouseholdForbidden) {
		t.Fatalf("stale admin grant should fail, got %v", err)
	}

	f.check(f.send("DELETE", memberPath, admin.token, "", ""), 204, "")
	f.check(f.send("DELETE", memberPath, admin.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", root, member.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", list, member.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", member.path(), member.token, "", ""), 200, "")
	if _, err := authorization.Authorize(t.Context(), principal, spaceID); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("removal not reflected in Authorize: %v", err)
	}
	if _, err := service.ListMembers(t.Context(), stale); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatalf("removed actor could list through a stale grant: %v", err)
	}
	w = f.send("GET", list, admin.token, "", "")
	f.check(w, 200, "")
	if rows := decodeBudgetFixture[[]spaces.HouseholdMember](t, w); len(rows) != 1 || rows[0].ID != admin.user {
		t.Fatalf("removed member appears in the list: %+v", rows)
	}
	createHouseholdFixture(t, f, member, "after-removal", `{"name":"New household"}`)

	var auditCount, events int
	var auditJSON string
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*), jsonb_agg(to_jsonb(a))::text
		FROM amuniva.audit_events AS a WHERE space_id = $1`, home.ID).Scan(&auditCount, &auditJSON); err != nil {
		t.Fatal(err)
	}
	if auditCount != 5 {
		t.Fatalf("expected five effective changes in audit, got %d", auditCount)
	}
	for _, private := range []string{"Casa privada", "Renamed Household", "Visible Member", "@example.test", "Using stale grant"} {
		if strings.Contains(auditJSON, private) {
			t.Fatal("audit contains a private household or profile value")
		}
	}
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.space_membership_events
		WHERE space_id = $1 AND ((event_type = 'JOINED' AND user_id = $2)
			OR (event_type IN ('ROLE_CHANGED', 'REMOVED') AND user_id = $3))
			AND actor_user_id = $2`, home.ID, admin.user, member.user).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 4 {
		t.Fatalf("expected a join, two role changes and a removal, got %d events", events)
	}
}

func TestHouseholdConcurrentCreation(t *testing.T) {
	f := newBudgetFixture(t)
	actor := f.register()
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, key := range []string{"first", "second"} {
		go func() {
			<-start
			responses <- f.send("POST", householdsPath, actor.token, key, `{"name":"Concurrent House"}`)
		}()
	}
	close(start)
	success, conflict := 0, 0
	for range 2 {
		w := <-responses
		switch w.Code {
		case 201:
			success++
		case 409:
			f.check(w, 409, "HOUSEHOLD_LIMIT_REACHED")
			conflict++
		default:
			t.Fatalf("unexpected status %d: %s", w.Code, w.Body)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("expected exactly one creation and conflict, got %d/%d", success, conflict)
	}
	var count int
	if err := f.owner.QueryRow(t.Context(), "SELECT count(*) FROM amuniva.households WHERE created_by_user_id = $1", actor.user).Scan(&count); err != nil || count != 1 {
		t.Fatalf("failed creation left a household behind: count=%d err=%v", count, err)
	}
}

func TestHouseholdConcurrentAdminDemotions(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	home := createHouseholdFixture(t, f, a, "create", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, b.user, "ADMIN")
	root := "/api/v1/spaces/" + home.ID + "/members/"
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for _, pair := range [][2]budgetUser{{a, b}, {b, a}} {
		go func() {
			<-start
			responses <- f.send("PATCH", root+pair[1].user, pair[0].token, "", `{"role":"MEMBER"}`)
		}()
	}
	close(start)
	success, forbidden := 0, 0
	for range 2 {
		w := <-responses
		switch w.Code {
		case 204:
			success++
		case 403:
			f.check(w, 403, "FORBIDDEN")
			forbidden++
		default:
			t.Fatalf("unexpected status %d: %s", w.Code, w.Body)
		}
	}
	var admins int
	if err := f.owner.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.space_memberships
		WHERE space_id = $1 AND status = 'ACTIVE' AND role = 'ADMIN'`, home.ID).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	if success != 1 || forbidden != 1 || admins != 1 {
		t.Fatalf("expected one success, one forbidden and one active admin, got %d/%d/%d", success, forbidden, admins)
	}
}

func TestHouseholdConcurrentRemovalAndRoleChange(t *testing.T) {
	f := newBudgetFixture(t)
	actor, target := f.register(), f.register()
	home := createHouseholdFixture(t, f, actor, "create", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, target.user, "ADMIN")
	root := "/api/v1/spaces/" + home.ID + "/members/" + target.user
	start := make(chan struct{})
	removed := make(chan *httptest.ResponseRecorder, 1)
	changed := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		<-start
		removed <- f.send("DELETE", root, actor.token, "", "")
	}()
	go func() {
		<-start
		changed <- f.send("PATCH", root, actor.token, "", `{"role":"MEMBER"}`)
	}()
	close(start)
	removeResponse, roleResponse := <-removed, <-changed
	f.check(removeResponse, 204, "")
	roleChanged := roleResponse.Code == 204
	if roleChanged {
		f.check(roleResponse, 204, "")
	} else {
		f.check(roleResponse, 404, "NOT_FOUND")
	}
	var status, role string
	var leftAtSet bool
	var removedEvents, roleEvents int
	if err := f.owner.QueryRow(t.Context(), `
		SELECT m.status, m.role, m.left_at IS NOT NULL,
			(SELECT count(*) FROM amuniva.space_membership_events AS e
				WHERE e.space_id = m.space_id AND e.user_id = m.user_id AND e.event_type = 'REMOVED'),
			(SELECT count(*) FROM amuniva.space_membership_events AS e
				WHERE e.space_id = m.space_id AND e.user_id = m.user_id AND e.event_type = 'ROLE_CHANGED')
		FROM amuniva.space_memberships AS m
		WHERE m.space_id = $1 AND m.space_kind = 'HOUSEHOLD' AND m.user_id = $2`,
		home.ID, target.user).Scan(&status, &role, &leftAtSet, &removedEvents, &roleEvents); err != nil {
		t.Fatal(err)
	}
	wantRole, wantRoleEvents := "ADMIN", 0
	if roleChanged {
		wantRole, wantRoleEvents = "MEMBER", 1
	}
	if status != "REMOVED" || !leftAtSet || role != wantRole || removedEvents != 1 || roleEvents != wantRoleEvents {
		t.Fatalf("incoherent final membership: status=%s leftAt=%t role=%s events=%d/%d", status, leftAtSet, role, removedEvents, roleEvents)
	}
}

func TestHouseholdIdempotencyKeyReusableAfterLimitConflict(t *testing.T) {
	f := newBudgetFixture(t)
	admin, blocked := f.register(), f.register()
	home := createHouseholdFixture(t, f, admin, "create", `{"name":"Casa"}`)
	addHouseholdFixtureMember(f, home.ID, blocked.user, "MEMBER")
	const (
		key  = "retry-after-limit"
		body = `{"name":"Casa propia"}`
	)
	f.check(f.send("POST", householdsPath, blocked.token, key, body), 409, "HOUSEHOLD_LIMIT_REACHED")
	f.check(f.send("DELETE", "/api/v1/spaces/"+home.ID+"/members/"+blocked.user, admin.token, "", ""), 204, "")
	created := createHouseholdFixture(t, f, blocked, key, body)
	if created.Name != "Casa propia" || created.Kind != "HOUSEHOLD" || created.Role != "ADMIN" {
		t.Fatalf("unexpected household after retry: %+v", created)
	}
}

func TestHouseholdCapacityAndLockPrivileges(t *testing.T) {
	f := newBudgetFixture(t)
	actor := f.register()
	home := createHouseholdFixture(t, f, actor, "create", `{"name":"Casa"}`)
	for range spaces.MaxActiveHouseholdMembers - 1 {
		f.exec(`WITH fixture AS (
			INSERT INTO amuniva.users (email) VALUES (uuidv7()::text || '@example.test') RETURNING id
		) INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		  SELECT $1, 'HOUSEHOLD', id, 'MEMBER' FROM fixture`, home.ID)
	}
	ctx := t.Context()
	checkCapacity := func() error {
		return pgx.BeginTxFunc(ctx, f.runtime, pgx.TxOptions{}, func(tx pgx.Tx) error {
			return spaces.CheckHouseholdCapacity(ctx, tx, transactions.ParseID(home.ID))
		})
	}
	if err := checkCapacity(); !errors.Is(err, spaces.ErrHouseholdFull) {
		t.Fatalf("expected a full household, got %v", err)
	}
	f.exec(`UPDATE amuniva.space_memberships SET status = 'REMOVED', left_at = now()
		WHERE id = (SELECT min(id) FROM amuniva.space_memberships WHERE space_id = $1 AND role = 'MEMBER')`, home.ID)
	if err := checkCapacity(); err != nil {
		t.Fatalf("removed member counted toward capacity: %v", err)
	}

	var publicCanLock, runtimeCanUpdate bool
	if err := f.owner.QueryRow(ctx, `SELECT
		has_function_privilege('public', 'amuniva.lock_household(uuid)', 'EXECUTE'),
		has_table_privilege('app_runtime', 'amuniva.households', 'UPDATE')`).Scan(&publicCanLock, &runtimeCanUpdate); err != nil {
		t.Fatal(err)
	}
	if publicCanLock || runtimeCanUpdate {
		t.Fatal("household lock broadened database privileges")
	}
}
