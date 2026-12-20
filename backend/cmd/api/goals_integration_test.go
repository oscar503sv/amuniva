//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

func createTestGoal(t *testing.T, f budgetFixture, user budgetUser, key, body string) (planning.Goal, string) {
	t.Helper()
	w := f.send("POST", user.path()+"/goals", user.token, key, body)
	f.check(w, 201, "")
	goal := decodeBudgetFixture[planning.Goal](t, w)
	path := user.path() + "/goals/" + goal.ID
	if !planning.ParseID(goal.ID).Valid || goal.ID[14] != '7' || w.Header().Get("Location") != path {
		t.Fatalf("unexpected goal identifier or location: %s", w.Header().Get("Location"))
	}
	return goal, path
}

func goalContributionBody(accountID, kind, amount string) string {
	return fmt.Sprintf(`{"accountId":%q,"kind":%q,"amount":%q,"contributionDate":"2026-11-30","note":"Private contribution"}`, accountID, kind, amount)
}

func TestGoalRoutesAndProgress(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	account := f.account(a, "BANK", "10")
	const createBody = `{"name":"  Private goal  ","target":"3","targetDate":"2027-02-01","note":"Private goal note"}`
	goal, path := createTestGoal(t, f, a, "create", createBody)
	if goal.Name != "Private goal" || goal.Target != "3.00" || goal.Progress != "0.00" || goal.Percentage != "0.00" ||
		goal.Achieved || goal.TargetDate == nil || *goal.TargetDate != "2027-02-01" || goal.Status != "ACTIVE" {
		t.Fatalf("unexpected goal: %+v", goal)
	}
	replay, _ := createTestGoal(t, f, a, "create", createBody)
	if replay.ID != goal.ID {
		t.Fatal("goal replay created a different ID")
	}
	f.check(f.send("POST", a.path()+"/goals", a.token, "create", `{"name":"Different","target":"3"}`), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("PATCH", path, a.token, "", `{"name":"Private goal"}`), 200, "")
	for _, body := range []string{
		`{"name":"","target":"1"}`, `{"name":"  ","target":"1"}`,
		`{"name":"bad\tname","target":"1"}`,
		fmt.Sprintf(`{"name":%q,"target":"1"}`, strings.Repeat("á", 61)),
		`{"name":"test","target":"0"}`, `{"name":"test","target":"-1"}`, `{"name":"test","target":"1000000000000.01"}`,
		`{"name":"test","target":"1.001"}`, `{"name":"test","target":1}`, `{"name":"test","target":"1."}`,
		`{"name":"test","target":"1","targetDate":"2026-02-29"}`, `{"name":"test","target":"1","targetDate":"1899-12-31"}`,
		`{"name":"test","target":"1","targetDate":"2026-1-01"}`, `{"name":"test","target":"1","other":true}`,
		`{"name":"test","target":"1","target":"2"}`,
	} {
		f.check(f.send("POST", a.path()+"/goals", a.token, "invalid", body), 400, "VALIDATION_FAILED")
	}
	for _, body := range []string{`{}`, `{"name":null}`, `{"featured":"yes"}`, `{"target":"0"}`, `{"status":"ACHIEVED"}`, `{"note":"a","note":"b"}`} {
		f.check(f.send("PATCH", path, a.token, "", body), 400, "VALIDATION_FAILED")
	}
	f.check(f.send("POST", a.path()+"/goals", a.token, "", createBody), 400, "VALIDATION_FAILED")
	history := path + "/contributions"
	f.check(f.send("POST", history, a.token, "", goalContributionBody(account, "CONTRIBUTION", "1")), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", history, a.token, "invalid", `{"kind":"CONTRIBUTION","amount":"1","contributionDate":"2026-02-30"}`), 400, "VALIDATION_FAILED")
	add := func(key, kind, amount string) planning.GoalContribution {
		t.Helper()
		w := f.send("POST", history, a.token, key, goalContributionBody(account, kind, amount))
		f.check(w, 201, "")
		contribution := decodeBudgetFixture[planning.GoalContribution](t, w)
		if !planning.ParseID(contribution.ID).Valid || contribution.ID[14] != '7' {
			t.Fatal("invalid contribution ID")
		}
		return contribution
	}
	checkProgress := func(amount, percentage string, achieved bool) {
		t.Helper()
		w := f.send("GET", path, a.token, "", "")
		f.check(w, 200, "")
		got := decodeBudgetFixture[planning.Goal](t, w)
		if got.Progress != amount || got.Percentage != percentage || got.Achieved != achieved {
			t.Fatalf("progress: got %+v, want %s / %s / %t", got, amount, percentage, achieved)
		}
	}
	first := add("first", "CONTRIBUTION", "1")
	if again := add("first", "CONTRIBUTION", "1.00"); first.ID != again.ID {
		t.Fatal("contribution replay created another record")
	}
	f.check(f.send("POST", history, a.token, "first", goalContributionBody(account, "CONTRIBUTION", "2")), 409, "IDEMPOTENCY_KEY_REUSED")
	checkProgress("1.00", "33.33", false)
	f.check(f.send("POST", history, a.token, "excess", goalContributionBody(account, "WITHDRAWAL", "1.01")), 422, "INSUFFICIENT_EARMARK")
	withdrawal := add("withdrawal", "WITHDRAWAL", "0.90")
	firstVoid := history + "/" + first.ID + "/void"
	f.check(f.send("POST", firstVoid, a.token, "", "{}"), 422, "INSUFFICIENT_EARMARK")
	withdrawalVoid := history + "/" + withdrawal.ID + "/void"
	f.check(f.send("POST", withdrawalVoid, a.token, "", "{}"), 204, "")
	f.check(f.send("POST", withdrawalVoid, a.token, "", ""), 204, "")
	checkProgress("1.00", "33.33", false)
	add("second", "CONTRIBUTION", "1")
	checkProgress("2.00", "66.67", false)
	add("third", "CONTRIBUTION", "2")
	checkProgress("4.00", "100.00", true)
	w := f.send("PATCH", path, a.token, "", `{"name":"Renamed","target":"4.50","targetDate":null,"note":null}`)
	f.check(w, 200, "")
	updated := decodeBudgetFixture[planning.Goal](t, w)
	if updated.Name != "Renamed" || updated.TargetDate != nil || updated.Note != nil {
		t.Fatalf("patch: %+v", updated)
	}
	checkProgress("4.00", "88.89", false)
	f.check(f.send("PATCH", path, a.token, "", `{"target":"4.00"}`), 200, "")
	checkProgress("4.00", "100.00", true)

	w = f.send("GET", history+"?pageSize=2", a.token, "", "")
	f.check(w, 200, "")
	page := decodeBudgetFixture[planning.GoalContributionPage](t, w)
	if len(page.Contributions) != 2 || page.NextCursor == nil {
		t.Fatalf("first page: %+v", page)
	}
	w = f.send("GET", history+"?pageSize=2&cursor="+*page.NextCursor, a.token, "", "")
	f.check(w, 200, "")
	rest := decodeBudgetFixture[planning.GoalContributionPage](t, w)
	if len(rest.Contributions) != 2 || rest.NextCursor != nil || rest.Contributions[0].ID != withdrawal.ID || rest.Contributions[0].VoidedAt == nil ||
		rest.Contributions[1].ID != first.ID {
		t.Fatalf("second page: %+v", rest)
	}

	f.check(f.send("PATCH", path, a.token, "", `{"status":"ARCHIVED"}`), 409, "GOAL_HAS_EARMARKS")
	released := add("release", "WITHDRAWAL", "4")
	f.check(f.send("PATCH", path, a.token, "", `{"status":"ARCHIVED"}`), 200, "")
	checkProgress("0.00", "0.00", false)
	f.check(f.send("POST", history, a.token, "archived", goalContributionBody(account, "CONTRIBUTION", "1")), 409, "GOAL_STATE_CONFLICT")
	f.check(f.send("POST", firstVoid, a.token, "", ""), 409, "GOAL_STATE_CONFLICT")
	f.check(f.send("POST", withdrawalVoid, a.token, "", ""), 409, "GOAL_STATE_CONFLICT")
	f.check(f.send("POST", history+"/"+goal.ID+"/void", a.token, "", ""), 404, "NOT_FOUND")
	for _, filter := range []struct {
		query string
		want  int
	}{{"", 0}, {"?status=ARCHIVED", 1}} {
		w = f.send("GET", a.path()+"/goals"+filter.query, a.token, "", "")
		f.check(w, 200, "")
		if got := decodeBudgetFixture[struct{ Goals []planning.Goal }](t, w); len(got.Goals) != filter.want {
			t.Fatalf("list %q: got %d", filter.query, len(got.Goals))
		}
	}
	f.check(f.send("GET", a.path()+"/goals?status=ACTIVE&status=ARCHIVED", a.token, "", ""), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", path, a.token, "", `{"status":"ACTIVE"}`), 200, "")
	f.check(f.send("POST", history+"/"+released.ID+"/void", a.token, "", ""), 204, "")
	f.check(f.send("POST", firstVoid, a.token, "", ""), 204, "")
	checkProgress("3.00", "75.00", false)

	var householdID string
	if err := f.owner.QueryRow(t.Context(), `
		INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Goal fixture household') RETURNING id::text`).Scan(&householdID); err != nil {
		t.Fatal(err)
	}
	f.exec("INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", householdID, a.user)
	f.exec(`INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN')`, householdID, a.user)
	household := budgetUser{space: householdID, token: a.token}

	for _, operation := range []struct{ method, path, body string }{
		{"GET", "/goals", ""}, {"POST", "/goals", createBody},
		{"GET", "/goals/" + goal.ID, ""}, {"PATCH", "/goals/" + goal.ID, `{"name":"Forbidden"}`},
		{"PATCH", "/goals/" + goal.ID, `{"featured":true}`},
		{"GET", "/goals/" + goal.ID + "/contributions", ""},
		{"POST", "/goals/" + goal.ID + "/contributions", goalContributionBody(account, "CONTRIBUTION", "1")},
		{"POST", "/goals/" + goal.ID + "/contributions/" + first.ID + "/void", ""},
	} {
		f.check(f.send(operation.method, a.path()+operation.path, b.token, "cross", operation.body), 404, "NOT_FOUND")
		f.check(f.send(operation.method, household.path()+operation.path, household.token, "cross", operation.body), 404, "NOT_FOUND")
		if operation.path != "/goals" {
			f.check(f.send(operation.method, b.path()+operation.path, b.token, "cross", operation.body), 404, "NOT_FOUND")
		}
	}
	_, otherPath := createTestGoal(t, f, a, "other", `{"name":"Other","target":"1"}`)
	f.check(f.send("POST", otherPath+"/contributions", a.token, "first", goalContributionBody(account, "CONTRIBUTION", "1")), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("POST", otherPath+"/contributions/"+first.ID+"/void", a.token, "", ""), 404, "NOT_FOUND")
	f.check(f.send("GET", otherPath+"/contributions?cursor="+*page.NextCursor, a.token, "", ""), 400, "VALIDATION_FAILED")

	rows, err := f.owner.Query(t.Context(), `
		SELECT action, to_jsonb(e)::text FROM amuniva.audit_events e
		WHERE resource_id::text = ANY($1) AND space_id = $2 ORDER BY id`,
		[]string{goal.ID, first.ID, withdrawal.ID}, a.space)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var action, payload string
		if err := rows.Scan(&action, &payload); err != nil {
			t.Fatal(err)
		}
		counts[action]++
		for _, private := range []string{"Private", "Renamed", "target_minor", "amount_minor", "note"} {
			if strings.Contains(payload, private) {
				t.Fatalf("audit leaked %q", private)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for action, count := range map[string]int{
		"GOAL_CREATED": 1, "GOAL_UPDATED": 2, "GOAL_ARCHIVED": 1, "GOAL_REACTIVATED": 1, "GOAL_CONTRIBUTION_VOIDED": 2,
	} {
		if counts[action] != count {
			t.Fatalf("audit counts: %v", counts)
		}
	}

	for _, statement := range []string{
		"UPDATE amuniva.goal_contributions SET amount_minor = 1 WHERE false",
		"DELETE FROM amuniva.goal_contributions WHERE false",
	} {
		if _, err := f.runtime.Exec(t.Context(), statement); err == nil {
			t.Fatal("runtime mutated an append-only field")
		}
	}
	if _, err := f.runtime.Exec(t.Context(), `
		UPDATE amuniva.goal_contributions SET voided_at = now() WHERE public_id = $1`, first.ID); err == nil {
		t.Fatal("runtime voided a contribution twice")
	}
}

func TestGoalConcurrentWithdrawals(t *testing.T) {
	f := newBudgetFixture(t)
	users := [2]budgetUser{f.register(), f.register()}
	for i := range 20 {
		user := users[i%len(users)]
		account := f.account(user, "BANK", "100")
		_, path := createTestGoal(t, f, user, fmt.Sprintf("goal-%d", i), `{"name":"Concurrent","target":"1"}`)
		history := path + "/contributions"
		f.check(f.send("POST", history, user.token, fmt.Sprintf("seed-%d", i), goalContributionBody(account, "CONTRIBUTION", "1")), 201, "")
		var responses [2]*httptest.ResponseRecorder
		var wg sync.WaitGroup
		for j := range responses {
			wg.Go(func() {
				responses[j] = f.send("POST", history, user.token, fmt.Sprintf("withdraw-%d-%d", i, j), goalContributionBody(account, "WITHDRAWAL", "0.60"))
			})
		}
		wg.Wait()
		if responses[0].Code == 422 {
			responses[0], responses[1] = responses[1], responses[0]
		}
		f.check(responses[0], 201, "")
		f.check(responses[1], 422, "INSUFFICIENT_EARMARK")
		w := f.send("GET", path, user.token, "", "")
		f.check(w, 200, "")
		if goal := decodeBudgetFixture[planning.Goal](t, w); goal.Progress != "0.40" || goal.Percentage != "40.00" {
			t.Fatalf("iteration %d: %+v", i, goal)
		}
	}
}

func TestGoalFeatured(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	firstGoal, first := createTestGoal(t, f, user, "first", `{"name":"First","target":"1"}`)
	_, second := createTestGoal(t, f, user, "second", `{"name":"Second","target":"1"}`)

	assertFeatured := func(w *httptest.ResponseRecorder, want bool) {
		t.Helper()
		f.check(w, 200, "")
		if got := decodeBudgetFixture[planning.Goal](t, w); got.Featured != want {
			t.Fatalf("featured = %v, want %v", got.Featured, want)
		}
	}
	patch := func(path, body string) *httptest.ResponseRecorder {
		return f.send("PATCH", path, user.token, "", body)
	}
	const pin = `{"featured":true}`
	f.check(patch(first, `{"featured":null}`), 400, "VALIDATION_FAILED")
	assertFeatured(patch(first, pin), true)
	assertFeatured(patch(first, pin), true)
	assertFeatured(patch(second, pin), true)
	assertFeatured(f.send("GET", first, user.token, "", ""), false)
	var updates int
	if err := f.owner.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_id = $2 AND action = 'GOAL_UPDATED'`,
		user.space, firstGoal.ID).Scan(&updates); err != nil {
		t.Fatal(err)
	}
	if updates != 2 {
		t.Fatalf("got %d audit events, want one for pinning and one for automatic unpinning", updates)
	}
	assertFeatured(patch(second, `{"status":"ARCHIVED"}`), false)
	f.check(patch(second, pin), 409, "GOAL_STATE_CONFLICT")
	assertFeatured(patch(second, `{"status":"ACTIVE"}`), false)
	assertFeatured(patch(first, pin), true)
	assertFeatured(patch(first, `{"featured":false}`), false)

	for iteration := range 20 {
		start := make(chan struct{})
		responses := make(chan *httptest.ResponseRecorder, 2)
		for _, path := range []string{first, second} {
			go func() {
				<-start
				responses <- patch(path, pin)
			}()
		}
		close(start)
		for range 2 {
			assertFeatured(<-responses, true)
		}
		w := f.send("GET", user.path()+"/goals", user.token, "", "")
		f.check(w, 200, "")
		page := decodeBudgetFixture[struct{ Goals []planning.Goal }](t, w)
		featured := 0
		for _, goal := range page.Goals {
			if goal.Featured {
				featured++
			}
		}
		if len(page.Goals) != 2 || featured != 1 {
			t.Fatalf("iteration %d: got %d goals, %d featured", iteration, len(page.Goals), featured)
		}
	}
}

func TestGoalTargetDateValidation(t *testing.T) {
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	user := f.register()
	f.exec("UPDATE amuniva.users SET time_zone = 'UTC' WHERE id = $1", user.user)
	goals := user.path() + "/goals"
	goalBody := func(date string) string {
		return fmt.Sprintf(`{"name":"Target","target":"10","targetDate":%q}`, date)
	}

	w := f.send("POST", goals, user.token, "past", goalBody("2026-12-18"))
	f.check(w, 400, "VALIDATION_FAILED")
	if !strings.Contains(w.Body.String(), `"targetDate"`) {
		t.Fatalf("missing targetDate field: %s", w.Body)
	}
	goal, path := createTestGoal(t, f, user, "today", goalBody("2026-12-19"))
	if goal.TargetDate == nil || *goal.TargetDate != "2026-12-19" {
		t.Fatalf("unexpected target date: %+v", goal)
	}

	clock = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	replay, _ := createTestGoal(t, f, user, "today", goalBody("2026-12-19"))
	if replay.ID != goal.ID || replay.TargetDate == nil || *replay.TargetDate != "2026-12-19" {
		t.Fatalf("replay: %+v", replay)
	}
	f.check(f.send("POST", goals, user.token, "past-again", goalBody("2026-12-20")), 400, "VALIDATION_FAILED")

	w = f.send("PATCH", path, user.token, "", `{"name":"Renamed"}`)
	f.check(w, 200, "")
	updated := decodeBudgetFixture[planning.Goal](t, w)
	if updated.Name != "Renamed" || updated.TargetDate == nil || *updated.TargetDate != "2026-12-19" {
		t.Fatalf("editing expired goal: %+v", updated)
	}
	f.check(f.send("PATCH", path, user.token, "", `{"targetDate":"2026-12-19"}`), 200, "")
	f.check(f.send("PATCH", path, user.token, "", `{"targetDate":"2026-12-18"}`), 400, "VALIDATION_FAILED")
	f.check(f.send("PATCH", path, user.token, "", `{"targetDate":"2026-12-21"}`), 200, "")
	w = f.send("PATCH", path, user.token, "", `{"targetDate":null}`)
	f.check(w, 200, "")
	if cleared := decodeBudgetFixture[planning.Goal](t, w); cleared.TargetDate != nil {
		t.Fatalf("target date was not cleared: %+v", cleared)
	}
}

func TestGoalTargetDateTimeZone(t *testing.T) {
	f := newBudgetFixtureWithClock(t, func() time.Time {
		return time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	})
	kiritimati := f.register()
	f.exec("UPDATE amuniva.users SET time_zone = 'Pacific/Kiritimati' WHERE id = $1", kiritimati.user)
	pagoPago := f.register()
	f.exec("UPDATE amuniva.users SET time_zone = 'Pacific/Pago_Pago' WHERE id = $1", pagoPago.user)
	body := `{"name":"Zone","target":"1","targetDate":"2026-12-19"}`
	f.check(f.send("POST", kiritimati.path()+"/goals", kiritimati.token, "zone", body), 400, "VALIDATION_FAILED")
	goal, _ := createTestGoal(t, f, pagoPago, "zone", body)
	if goal.TargetDate == nil || *goal.TargetDate != "2026-12-19" {
		t.Fatalf("unexpected target date: %+v", goal)
	}
}

func TestGoalContributionDateValidation(t *testing.T) {
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	f := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	user := f.register()
	f.exec("UPDATE amuniva.users SET time_zone = 'UTC' WHERE id = $1", user.user)
	_, path := createTestGoal(t, f, user, "goal", `{"name":"Contributions","target":"10"}`)
	history := path + "/contributions"
	account := f.account(user, "BANK", "10")
	body := func(kind, date string) string {
		return fmt.Sprintf(`{"accountId":%q,"kind":%q,"amount":"1","contributionDate":%q}`, account, kind, date)
	}

	w := f.send("POST", history, user.token, "tomorrow", body("CONTRIBUTION", "2026-12-20"))
	f.check(w, 400, "VALIDATION_FAILED")
	if !strings.Contains(w.Body.String(), `"contributionDate"`) {
		t.Fatalf("missing contributionDate field: %s", w.Body)
	}
	f.check(f.send("POST", history, user.token, "tomorrow-withdrawal", body("WITHDRAWAL", "2026-12-20")), 400, "VALIDATION_FAILED")
	f.check(f.send("POST", history, user.token, "yesterday", body("CONTRIBUTION", "2026-12-18")), 201, "")
	w = f.send("POST", history, user.token, "today", body("CONTRIBUTION", "2026-12-19"))
	f.check(w, 201, "")
	first := decodeBudgetFixture[planning.GoalContribution](t, w)
	if first.Date != "2026-12-19" {
		t.Fatalf("unexpected contribution date: %+v", first)
	}
	w = f.send("POST", history, user.token, "today", body("CONTRIBUTION", "2026-12-19"))
	f.check(w, 201, "")
	replay := decodeBudgetFixture[planning.GoalContribution](t, w)
	if replay.ID != first.ID {
		t.Fatal("contribution replay created another record")
	}
}

func TestGoalContributionDateTimezone(t *testing.T) {
	f := newBudgetFixtureWithClock(t, func() time.Time {
		return time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	})
	kiritimati := f.register()
	f.exec("UPDATE amuniva.users SET time_zone = 'Pacific/Kiritimati' WHERE id = $1", kiritimati.user)
	pagoPago := f.register()
	f.exec("UPDATE amuniva.users SET time_zone = 'Pacific/Pago_Pago' WHERE id = $1", pagoPago.user)
	_, kiritimatiPath := createTestGoal(t, f, kiritimati, "zone", `{"name":"Zone","target":"1"}`)
	_, pagoPagoPath := createTestGoal(t, f, pagoPago, "zone", `{"name":"Zone","target":"1"}`)
	body := func(user budgetUser) string {
		return fmt.Sprintf(`{"accountId":%q,"kind":"CONTRIBUTION","amount":"1","contributionDate":"2026-12-20"}`, f.account(user, "BANK", "10"))
	}
	f.check(f.send("POST", kiritimatiPath+"/contributions", kiritimati.token, "zone", body(kiritimati)), 201, "")
	w := f.send("POST", pagoPagoPath+"/contributions", pagoPago.token, "zone", body(pagoPago))
	f.check(w, 400, "VALIDATION_FAILED")
	if !strings.Contains(w.Body.String(), `"contributionDate"`) {
		t.Fatalf("missing contributionDate field: %s", w.Body)
	}
}

func TestGoalEarmarksAcrossGoalsAndAccounts(t *testing.T) {
	f := newBudgetFixture(t)
	user, other := f.register(), f.register()
	account := f.account(user, "BANK", "10")
	cash := f.account(user, "CASH", "10")
	card := f.account(user, "CREDIT_CARD", "0")
	foreign := f.account(other, "BANK", "10")
	_, first := createTestGoal(t, f, user, "first", `{"name":"First","target":"10"}`)
	_, second := createTestGoal(t, f, user, "second", `{"name":"Second","target":"10"}`)
	paths := []string{first, second}
	contribute := func(path, key, from string) *httptest.ResponseRecorder {
		return f.send("POST", path+"/contributions", user.token, key, goalContributionBody(from, "CONTRIBUTION", "7"))
	}
	f.check(contribute(first, "foreign", foreign), 404, "NOT_FOUND")
	f.check(contribute(first, "card", card), 400, "VALIDATION_FAILED")

	var responses [2]*httptest.ResponseRecorder
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() { responses[i] = contribute(path, fmt.Sprintf("race-%d", i), account) })
	}
	wg.Wait()
	winner := 0
	if responses[1].Code == 201 {
		winner = 1
	}
	f.check(responses[winner], 201, "")
	f.check(responses[1-winner], 422, "INSUFFICIENT_AVAILABLE")
	goalPath := paths[winner]
	key := fmt.Sprintf("race-%d", winner)
	f.check(contribute(goalPath, key, account), 201, "")
	f.check(contribute(goalPath, key, cash), 409, "IDEMPOTENCY_KEY_REUSED")
	f.check(f.send("POST", goalPath+"/contributions", user.token, "wrong-account", goalContributionBody(cash, "WITHDRAWAL", "1")), 422, "INSUFFICIENT_EARMARK")

	accountPath := user.path() + "/accounts/" + account
	assertAccount := func(balance, available string, overdrawn bool) {
		t.Helper()
		got := decodeBudgetFixture[ledger.Account](t, f.send("GET", accountPath, user.token, "", ""))
		if got.Balance != balance || got.Available == nil || *got.Available != available || got.Earmarked == nil || *got.Earmarked != "7.00" || got.EarmarksOverdrawn != overdrawn {
			t.Fatalf("unexpected account funds: %+v", got)
		}
	}
	assertAccount("10.00", "3.00", false)
	f.check(f.send("POST", accountPath+"/archive", user.token, "", ""), 409, "ACCOUNT_HAS_EARMARKS")
	f.check(f.send("PATCH", goalPath, user.token, "", `{"status":"ARCHIVED"}`), 409, "GOAL_HAS_EARMARKS")
	f.movement(user, "spend", "EXPENSE", account, "", f.category(user, "EXPENSE", 0), "5", "2026-11-30")
	assertAccount("5.00", "-2.00", true)
	goal := decodeBudgetFixture[planning.Goal](t, f.send("GET", goalPath, user.token, "", ""))
	if len(goal.Earmarks) != 1 || !goal.Earmarks[0].Overdrawn || goal.Earmarks[0].AccountID != account || goal.Progress != "7.00" {
		t.Fatalf("unexpected goal earmarks: %+v", goal)
	}
	f.check(f.send("POST", goalPath+"/contributions", user.token, "release", goalContributionBody(account, "WITHDRAWAL", "7")), 201, "")
	f.check(f.send("POST", accountPath+"/archive", user.token, "", ""), 200, "")
}

func TestLegacyGoalContributionCanBeVoidedWhenArchived(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	goal, path := createTestGoal(t, f, user, "legacy", `{"name":"Legacy","target":"10"}`)
	var contributionID string
	if err := f.owner.QueryRow(t.Context(), `
  INSERT INTO amuniva.goal_contributions (goal_id, space_id, kind, amount_minor, contribution_date)
  SELECT id, space_id, 'CONTRIBUTION', 500, DATE '2026-11-30' FROM amuniva.goals WHERE public_id = $1
  RETURNING public_id::text`, goal.ID).Scan(&contributionID); err != nil {
		t.Fatal(err)
	}
	f.check(f.send("PATCH", path, user.token, "", `{"status":"ARCHIVED"}`), 200, "")
	history := decodeBudgetFixture[planning.GoalContributionPage](t, f.send("GET", path+"/contributions", user.token, "", ""))
	if len(history.Contributions) != 1 || history.Contributions[0].AccountID != nil {
		t.Fatalf("unexpected legacy history: %+v", history)
	}
	f.check(f.send("POST", path+"/contributions/"+contributionID+"/void", user.token, "", ""), 204, "")
	got := decodeBudgetFixture[planning.Goal](t, f.send("GET", path, user.token, "", ""))
	if got.Progress != "0.00" || len(got.Earmarks) != 0 {
		t.Fatalf("unexpected legacy progress: %+v", got)
	}
}

func TestGoalEarmarkRaces(t *testing.T) {
	for _, operation := range []string{"archive-account", "archive-goal", "withdraw", "void"} {
		t.Run(operation, func(t *testing.T) {
			f := newBudgetFixture(t)
			user := f.register()
			account := f.account(user, "BANK", "10")
			_, goalPath := createTestGoal(t, f, user, "goal", `{"name":"Savings","target":"10"}`)
			history, accountPath := goalPath+"/contributions", user.path()+"/accounts/"+account
			send := func(method, path, key, body string) *httptest.ResponseRecorder {
				return f.send(method, path, user.token, key, body)
			}
			add := func(key, kind, amount string) *httptest.ResponseRecorder {
				return send("POST", history, key, goalContributionBody(account, kind, amount))
			}
			var compete func() *httptest.ResponseRecorder
			switch operation {
			case "archive-account":
				compete = func() *httptest.ResponseRecorder { return send("POST", accountPath+"/archive", "", "") }
			case "archive-goal":
				compete = func() *httptest.ResponseRecorder { return send("PATCH", goalPath, "", `{"status":"ARCHIVED"}`) }
			case "withdraw":
				compete = func() *httptest.ResponseRecorder { return add("withdraw", "WITHDRAWAL", "7") }
			case "void":
				seed := add("seed", "CONTRIBUTION", "5")
				f.check(seed, 201, "")
				withdraw := add("release", "WITHDRAWAL", "5")
				f.check(withdraw, 201, "")
				record := decodeBudgetFixture[planning.GoalContribution](t, withdraw)
				compete = func() *httptest.ResponseRecorder { return send("POST", history+"/"+record.ID+"/void", "", "") }
			}
			var added, competing *httptest.ResponseRecorder
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Go(func() { <-start; added = add("concurrent", "CONTRIBUTION", "7") })
			wg.Go(func() { <-start; competing = compete() })
			close(start)
			wg.Wait()

			balance, earmarked, available := "10.00", "7.00", "3.00"
			switch operation {
			case "archive-account", "archive-goal":
				switch {
				case added.Code == 201 && operation == "archive-account":
					f.check(competing, 409, "ACCOUNT_HAS_EARMARKS")
				case added.Code == 201:
					f.check(competing, 409, "GOAL_HAS_EARMARKS")
				default:
					f.check(competing, 200, "")
					code := "GOAL_STATE_CONFLICT"
					if operation == "archive-account" {
						code = "ACCOUNT_ARCHIVED"
					}
					f.check(added, 409, code)
					earmarked, available = "0.00", "10.00"
				}
			case "withdraw":
				f.check(added, 201, "")
				if competing.Code == 201 {
					earmarked, available = "0.00", "10.00"
				} else {
					f.check(competing, 422, "INSUFFICIENT_EARMARK")
				}
			case "void":
				if added.Code == 201 {
					f.check(competing, 422, "INSUFFICIENT_AVAILABLE")
				} else {
					f.check(added, 422, "INSUFFICIENT_AVAILABLE")
					f.check(competing, 204, "")
					earmarked, available = "5.00", "5.00"
				}
			}
			response := send("GET", accountPath, "", "")
			f.check(response, 200, "")
			got := decodeBudgetFixture[ledger.Account](t, response)
			if got.Balance != balance || got.Earmarked == nil || *got.Earmarked != earmarked ||
				got.Available == nil || *got.Available != available || got.EarmarksOverdrawn != strings.HasPrefix(available, "-") {
				t.Fatalf("unexpected account funds: %s", response.Body)
			}
			response = send("GET", goalPath, "", "")
			f.check(response, 200, "")
			if got := decodeBudgetFixture[planning.Goal](t, response); got.Progress != earmarked {
				t.Fatalf("goal progress = %s, want %s", got.Progress, earmarked)
			}
		})
	}
}

func TestArchivedGoalAccountBlocksRestoringEarmark(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	account := f.account(user, "BANK", "10")
	card := f.account(user, "CREDIT_CARD", "0")
	goal, path := createTestGoal(t, f, user, "goal", `{"name":"Savings","target":"10"}`)
	history, accountPath := path+"/contributions", user.path()+"/accounts/"+account
	seed := f.send("POST", history, user.token, "contribute", goalContributionBody(account, "CONTRIBUTION", "5"))
	f.check(seed, 201, "")
	withdraw := f.send("POST", history, user.token, "withdraw", goalContributionBody(account, "WITHDRAWAL", "5"))
	f.check(withdraw, 201, "")
	record := decodeBudgetFixture[planning.GoalContribution](t, withdraw)
	f.check(f.send("POST", accountPath+"/archive", user.token, "", ""), 200, "")
	deposit := decodeBudgetFixture[planning.GoalContribution](t, seed)
	f.check(f.send("POST", history+"/"+deposit.ID+"/void", user.token, "", ""), 422, "INSUFFICIENT_EARMARK")
	f.check(f.send("POST", history, user.token, "archived-deposit", goalContributionBody(account, "CONTRIBUTION", "1")), 409, "ACCOUNT_ARCHIVED")
	void := history + "/" + record.ID + "/void"
	f.check(f.send("POST", void, user.token, "", ""), 409, "ACCOUNT_ARCHIVED")

	for _, invalid := range []string{account, card} {
		_, err := f.runtime.Exec(t.Context(), `
			INSERT INTO amuniva.goal_contributions (goal_id, space_id, kind, amount_minor, contribution_date, financial_account_id)
			SELECT id, space_id, 'CONTRIBUTION', 100, DATE '2026-11-30', $2 FROM amuniva.goals WHERE public_id = $1`, goal.ID, invalid)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("expected account trigger rejection, got %v", err)
		}
	}
	response := f.send("GET", user.path()+"/accounts/"+card, user.token, "", "")
	f.check(response, 200, "")
	if got := decodeBudgetFixture[ledger.Account](t, response); got.Available != nil || got.Earmarked != nil {
		t.Fatalf("unexpected card funds: %s", response.Body)
	}
	f.check(f.send("POST", accountPath+"/reactivate", user.token, "", ""), 200, "")
	f.check(f.send("POST", void, user.token, "", ""), 204, "")
}

// waitForEarmarkBlockers counts both direct waiters and requests queued behind
// them. The test can release its transaction only after all requests arrive.
func waitForEarmarkBlockers(t *testing.T, tx pgx.Tx, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var waiting int
		if _, err := tx.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
			t.Fatal(err)
		}
		err := tx.QueryRow(ctx, `
			WITH RECURSIVE blocked(pid) AS (
				SELECT pg_backend_pid()
				UNION
				SELECT activity.pid FROM pg_stat_activity activity
				JOIN blocked ON blocked.pid = ANY(pg_blocking_pids(activity.pid))
			)
			SELECT count(*) - 1 FROM blocked`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("expected %d requests waiting on the test transaction, saw %d", want, waiting)
		case <-tick.C:
		}
	}
}

func TestGoalEarmarkRacesTwoGoals(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	account := f.account(user, "BANK", "10")
	_, first := createTestGoal(t, f, user, "first", `{"name":"First","target":"10"}`)
	_, second := createTestGoal(t, f, user, "second", `{"name":"Second","target":"10"}`)

	// With the service lock, both requests wait before inspecting funds.
	// Without it, both inspect the old balance and wait later on the INSERT
	// trigger's FOR SHARE. Releasing the blocker then lets both insert.
	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer func() {
		_ = tx.Rollback(context.Background())
		wg.Wait()
	}()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM amuniva.financial_accounts WHERE id = $1 FOR NO KEY UPDATE`, account); err != nil {
		t.Fatal(err)
	}
	var responses [2]*httptest.ResponseRecorder
	for i, path := range []string{first, second} {
		wg.Go(func() {
			responses[i] = f.send("POST", path+"/contributions", user.token, fmt.Sprintf("race-%d", i),
				goalContributionBody(account, "CONTRIBUTION", "7"))
		})
	}
	waitForEarmarkBlockers(t, tx, 2)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if responses[1].Code == 201 {
		responses[0], responses[1] = responses[1], responses[0]
	}
	f.check(responses[0], 201, "")
	f.check(responses[1], 422, "INSUFFICIENT_AVAILABLE")
}

func TestGoalEarmarkRacesExpenseCommitsFirst(t *testing.T) {
	f := newBudgetFixture(t)
	user := f.register()
	account := f.account(user, "BANK", "10")
	category := f.category(user, "EXPENSE", 0)
	_, path := createTestGoal(t, f, user, "goal", `{"name":"Savings","target":"10"}`)
	tx, err := f.runtime.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	defer func() {
		_ = tx.Rollback(context.Background())
		wg.Wait()
	}()
	// A negative available balance could also mean the contribution legitimately
	// committed first. Stage the real expense and observe the contribution waiting
	// on its transaction before committing, to require a fresh balance read.
	if _, err := tx.Exec(t.Context(), `SELECT * FROM amuniva.record_financial_transaction(
		$1, $2, 'EXPENSE', $3, NULL, $4, 500, NULL, DATE '2026-11-30')`,
		user.space, user.user, account, category); err != nil {
		t.Fatal(err)
	}
	var added *httptest.ResponseRecorder
	wg.Go(func() {
		added = f.send("POST", path+"/contributions", user.token, "race",
			goalContributionBody(account, "CONTRIBUTION", "7"))
	})
	waitForEarmarkBlockers(t, tx, 1)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	f.check(added, 422, "INSUFFICIENT_AVAILABLE")
	response := f.send("GET", user.path()+"/accounts/"+account, user.token, "", "")
	f.check(response, 200, "")
	got := decodeBudgetFixture[ledger.Account](t, response)
	if got.Balance != "5.00" || got.Available == nil || *got.Available != "5.00" || got.Earmarked == nil || *got.Earmarked != "0.00" {
		t.Fatalf("unexpected account funds: %s", response.Body)
	}
}
