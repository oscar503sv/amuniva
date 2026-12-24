//go:build integration

package main

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func inHome(u budgetUser, home string) budgetUser {
	u.space = home
	return u
}

func (h projectionHousehold) eventExpense(event string, pending bool) string {
	funding := ""
	if !pending {
		funding = fmt.Sprintf(`,"accountId":%q,"categoryId":%q`, h.payerCard, h.payerCat)
	}
	return fmt.Sprintf(`{"eventBudgetId":%q,"payerId":%q,"description":"Cena","expenseDate":"2026-11-01","totalMinor":"4000","splitMethod":"EQUAL","members":[{"userId":%q},{"userId":%q}]%s}`, event, h.payer.user, h.payer.user, h.participant.user, funding)
}

func TestHouseholdEventLifecycle(t *testing.T) {
	h := newProjectionHousehold(t, "events")
	f, a, b := h.f, inHome(h.payer, h.home.ID), inHome(h.participant, h.home.ID)
	x, y := f.createEvent(b, "x"), f.createEvent(a, "y")
	path := eventPath(a, x.ID)
	page := func(suffix string) planning.EventPage {
		t.Helper()
		r := f.send("GET", path+"/movements"+suffix, b.token, "", "")
		f.check(r, 200, "")
		checkPrivacySentinels(t, r, []string{a.user, b.user, h.payer.space, h.participant.space, h.payerCard, h.payerCat, h.partnerCat, "accountId", "categoryId", "payerId", "userId"})
		return decodeBudgetFixture[planning.EventPage](t, r)
	}
	if x != f.createEvent(b, "x") {
		t.Fatal("creation replay")
	}
	f.exec("UPDATE amuniva.users SET display_name='Payer' WHERE id=$1", a.user)
	body := h.eventExpense(x.ID, true)
	r := f.send("POST", h.path, b.token, "pending", body)
	f.check(r, 201, "")
	id := decodeBudgetFixture[struct{ ID string }](t, r).ID
	f.check(f.send("POST", h.path, b.token, "pending", h.eventExpense(y.ID, true)), 409, "IDEMPOTENCY_KEY_REUSED")
	rows := page("").Movements
	if len(rows) != 1 || rows[0].ID != id || rows[0].SharedStatus != "PENDING_PAYER" || rows[0].Contribution != "0.00" || rows[0].Payer.DisplayName != "Payer" || f.event(a, x.ID).Spent != "0.00" {
		t.Fatal("pending expense")
	}
	confirm := fmt.Sprintf(`{"action":"CONFIRM_PAYER","accountId":%q,"categoryId":%q}`, h.payerCard, h.payerCat)
	f.check(f.send("POST", h.path+"/"+id+"/commands", a.token, "approve", confirm), 200, "")
	f.check(f.send("POST", h.path+"/"+id+"/commands", b.token, "dispute", `{"action":"REJECT"}`), 200, "")
	if f.event(b, x.ID).Spent != "40.00" || page("").Movements[0].SharedStatus != "DISPUTED" {
		t.Fatal("disputed payment lost")
	}
	other := h.share(t, "outside", "2026-10-31")
	f.check(f.send("PUT", eventPath(a, y.ID)+"/movements/"+other, b.token, "", ""), 204, "")
	candidates := page("?candidates=true").Movements
	if len(candidates) != 1 || candidates[0].EventBudgetID != y.ID || candidates[0].ID != other {
		t.Fatal("candidate scope")
	}
	for range 2 {
		f.check(f.send("PUT", path+"/movements/"+other, b.token, "", ""), 204, "")
	}
	f.check(f.send("DELETE", eventPath(a, y.ID)+"/movements/"+other, b.token, "", ""), 204, "")
	first := page("?limit=1")
	if len(first.Movements) != 1 || first.NextCursor == nil || page("?cursor=" + *first.NextCursor).Movements[0].ID != other || f.event(a, y.ID).Spent != "0.00" || f.event(a, x.ID).Available != "-130.00" {
		t.Fatal("move or paging")
	}
	month := f.createHomeBudget(a, h.home.ID, "2026-11", false)
	if month.Totals.Spent != "40.00" {
		t.Fatal("monthly attribution changed")
	}
	f.check(f.editHomeBudget(b, "PUT", path, x.Version, eventUpdate("ARCHIVED")), 204, "")
	f.check(f.editHomeBudget(a, "DELETE", path, x.Version, ""), 409, "BUDGET_VERSION_CONFLICT")
	f.check(f.send("POST", h.path, a.token, "archived", h.eventExpense(x.ID, false)), 409, "EVENT_BUDGET_ARCHIVED")
	edit := f.send("POST", h.path+"/"+other+"/replacements", a.token, "edit", h.editBody())
	f.check(edit, 201, "")
	replacement := decodeBudgetFixture[struct{ ID string }](t, edit).ID
	rows = page("").Movements
	if len(rows) != 2 || rows[0].ID != replacement || f.event(b, x.ID).Spent != "160.00" {
		t.Fatal("replacement did not transfer link")
	}
	f.check(f.send("DELETE", path+"/movements/"+id, b.token, "", ""), 204, "")
	f.check(f.send("PUT", path+"/movements/"+id, a.token, "", ""), 409, "EVENT_BUDGET_ARCHIVED")
	f.check(f.send("POST", h.path+"/"+replacement+"/commands", a.token, "void", `{"action":"VOID"}`), 200, "")
	if f.event(a, x.ID).Spent != "0.00" || !page("").Movements[0].Reversed {
		t.Fatal("voided payment counted")
	}
	f.check(f.editHomeBudget(a, "DELETE", path, f.event(a, x.ID).Version, ""), 204, "")
	if replay := f.send("POST", h.path, b.token, "pending", body); replay.Code != 201 || replay.Body.String() != r.Body.String() {
		t.Fatal("registration replay after removal")
	}
	f.check(f.send("POST", b.path()+"/event-budgets", b.token, "x", eventBody), 404, "NOT_FOUND")
	rejected := f.send("POST", h.path, b.token, "reject", h.eventExpense(y.ID, true))
	f.check(rejected, 201, "")
	rejectedID := decodeBudgetFixture[struct{ ID string }](t, rejected).ID
	f.check(f.send("POST", h.path+"/"+rejectedID+"/commands", a.token, "reject-payer", `{"action":"REJECT_PAYER"}`), 200, "")
	if f.event(a, y.ID).Spent != "0.00" {
		t.Fatal("rejected expense counted")
	}
	f.check(f.send("DELETE", eventPath(a, y.ID)+"/movements/"+rejectedID, a.token, "", ""), 204, "")
	f.check(f.send("PUT", eventPath(a, y.ID)+"/movements/"+rejectedID, a.token, "", ""), 409, "EVENT_EXPENSE_INELIGIBLE")
	deletionAssert(t, f, `SELECT count(*) FILTER(WHERE action='EVENT_BUDGET_ASSIGNED')=3 AND count(*) FILTER(WHERE action='EVENT_BUDGET_DELETED')=1 FROM amuniva.audit_events WHERE space_id=$1 AND resource_id=$2`, h.home.ID, x.ID)
}

func TestHouseholdEventIsolation(t *testing.T) {
	h := newProjectionHousehold(t, "isolated")
	f, a, b := h.f, inHome(h.payer, h.home.ID), inHome(h.participant, h.home.ID)
	other, outsider := f.register(), f.register()
	second := createHouseholdFixture(t, f, other, "second", `{"name":"Second"}`)
	foreign := f.createEvent(inHome(other, second.ID), "other")
	x := f.createEvent(b, "home")
	private := f.createEvent(h.payer, "private")
	path := eventPath(a, x.ID)
	for _, actor := range []budgetUser{other, outsider} {
		checkPrivacy404(t, f, f.send("GET", path, actor.token, "", ""), f.send("GET", eventPath(a, privacyMissingID), actor.token, "", ""))
	}
	f.check(f.send("GET", eventPath(h.payer, x.ID), a.token, "", ""), 404, "NOT_FOUND")
	for _, event := range []string{private.ID, foreign.ID, privacyMissingID} {
		f.check(f.send("GET", eventPath(a, event), a.token, "", ""), 404, "NOT_FOUND")
		f.check(f.send("POST", h.path, a.token, "denied", h.eventExpense(event, false)), 404, "NOT_FOUND")
	}
	personal := f.movement(h.payer, "personal", "EXPENSE", h.payerCard, "", h.payerCat, "23", "2026-11-01")
	f.check(f.send("PUT", path+"/movements/"+personal.ID, a.token, "", ""), 404, "NOT_FOUND")
	f.exec("UPDATE amuniva.users SET display_name='Former payer' WHERE id=$1", b.user)
	h.payer, h.participant = h.participant, h.payer
	h.payerCat, h.partnerCat = h.partnerCat, h.payerCat
	h.payerCard = f.account(h.payer, "CREDIT_CARD", "0")
	expense := h.share(t, "former", "2026-11-01")
	foreignPath := eventPath(inHome(other, second.ID), foreign.ID) + "/movements/"
	for _, method := range []string{"PUT", "DELETE"} {
		checkPrivacy404(t, f, f.send(method, foreignPath+expense, other.token, "", ""), f.send(method, foreignPath+privacyMissingID, other.token, "", ""))
	}
	_, err := f.runtime.Exec(t.Context(), `INSERT INTO amuniva.household_event_expenses(space_id,budget_id,expense_id)
 SELECT space_id,$1,id FROM amuniva.shared_expenses WHERE public_id=$2`, foreign.ID, expense)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("cross-household FK: %v", err)
	}
	f.check(f.send("PUT", path+"/movements/"+expense, a.token, "", ""), 204, "")
	principal, err := identity.New(f.runtime, 0).ValidateSession(t.Context(), b.token)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := spaces.New(f.runtime).Authorize(t.Context(), principal, planning.ParseID(h.home.ID))
	if err != nil {
		t.Fatal(err)
	}
	f.check(f.send("DELETE", a.path()+"/members/"+b.user, a.token, "", ""), 204, "")
	svc := planning.New(f.runtime, time.Now)
	if _, err := svc.GetEvent(t.Context(), stale, planning.ParseID(x.ID)); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatal("stale authorization")
	}
	if err := svc.SetEventMovement(t.Context(), stale, planning.ParseID(x.ID), planning.ParseID(expense), false); !errors.Is(err, spaces.ErrSpaceNotFound) {
		t.Fatal("stale write")
	}
	f.check(f.send("POST", b.path()+"/event-budgets", b.token, "home", eventBody), 404, "NOT_FOUND")
	w := f.send("GET", path+"/movements", a.token, "", "")
	f.check(w, 200, "")
	checkPrivacySentinels(t, w, []string{"Former payer", "memberKey", "displayName", b.user, h.payerCard, h.payerCat})
	if !strings.Contains(w.Body.String(), `"former":true`) {
		t.Fatal("former payer exposed")
	}
}

func TestHouseholdEventLimits(t *testing.T) {
	f := newSupport(t).limits(true)
	a, b := f.register(), f.register()
	h := createHouseholdFixture(t, f.budgetFixture, a, "limits", `{"name":"Home"}`)
	addHouseholdFixtureMember(f.budgetFixture, h.ID, b.user, "MEMBER")
	f.createEvent(a, "personal")
	f.createEvent(b, "personal")
	a, b = inHome(a, h.ID), inHome(b, h.ID)
	path := a.path() + "/event-budgets"
	results := obligationRace(func() *httptest.ResponseRecorder { return f.send("POST", path, a.token, "one", eventBody) }, func() *httptest.ResponseRecorder { return f.send("POST", path, b.token, "two", eventBody) })
	f.limited(planRace(t, results, 201), "eventBudgets", 1)
	winner := results[0]
	if winner.Code != 201 {
		winner = results[1]
	}
	first := decodeBudgetFixture[planning.EventBudget](t, winner)
	item := eventPath(a, first.ID)
	f.check(f.editHomeBudget(a, "PUT", item, first.Version, eventUpdate("ARCHIVED")), 204, "")
	f.createEvent(b, "next")
	current := f.event(a, first.ID)
	f.limited(f.editHomeBudget(b, "PUT", item, current.Version, eventUpdate("ACTIVE")), "eventBudgets", 1)
	plan := f.plan(b, h.ID)
	if usage := plan.Usage[2]; usage.Resource != spaces.EventBudgets || usage.Used != 1 || *usage.Limit != 1 {
		t.Fatal("household plan")
	}
	f.exec("INSERT INTO amuniva.plan_grants(space_id,version,granted_by) VALUES ($1,1,$2)", h.ID, a.user)
	f.check(f.editHomeBudget(b, "PUT", item, current.Version, eventUpdate("ACTIVE")), 204, "")
	f.createEvent(a, "plus")
	if usage := f.plan(b, h.ID).Usage[2]; usage.Used != 3 || usage.Limit != nil {
		t.Fatal("Plus count")
	}
}

func TestHouseholdEventLockOrder(t *testing.T) {
	for round := range 5 {
		t.Run(fmt.Sprint(round), func(t *testing.T) {
			h := newProjectionHousehold(t, "race")
			f, a, b := h.f, inHome(h.payer, h.home.ID), inHome(h.participant, h.home.ID)
			// Keep the new split valid even if b leaves before registration.
			// b still owns the concurrent assignment and the original share.
			third := f.register()
			addHouseholdFixtureMember(f, h.home.ID, third.user, "MEMBER")
			registration := h
			registration.participant = third
			event := f.createEvent(b, "race")
			path := eventPath(a, event.ID)
			expense := h.share(t, "race", "2026-11-01")
			actions := []struct {
				call    func() *httptest.ResponseRecorder
				allowed []int
			}{
				{func() *httptest.ResponseRecorder {
					return f.send("POST", h.path, a.token, "new", registration.eventExpense(event.ID, false))
				}, []int{201, 404, 409}},
				{func() *httptest.ResponseRecorder { return f.send("PUT", path+"/movements/"+expense, b.token, "", "") }, []int{204, 404, 409}},
				{func() *httptest.ResponseRecorder {
					return f.editHomeBudget(a, "PUT", path, event.Version, eventUpdate("ARCHIVED"))
				}, []int{204, 404}},
				{func() *httptest.ResponseRecorder { return f.editHomeBudget(a, "DELETE", path, event.Version, "") }, []int{204, 409}},
				{func() *httptest.ResponseRecorder {
					return f.send("POST", h.path+"/"+expense+"/commands", a.token, "void", `{"action":"VOID"}`)
				}, []int{200}},
				{func() *httptest.ResponseRecorder { return f.send("DELETE", b.path()+"/membership", b.token, "", "") }, []int{204}},
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i, action := range actions {
				wg.Go(func() {
					<-start
					w := action.call()
					if !slices.Contains(action.allowed, w.Code) {
						t.Errorf("action %d returned %d", i, w.Code)
					}
				})
			}
			close(start)
			wg.Wait()
			f.check(f.send("GET", path, b.token, "", ""), 404, "NOT_FOUND")
		})
	}
}
