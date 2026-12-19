//go:build integration

package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

func (f obligationFixture) reminderList() planning.ReminderList {
	f.t.Helper()
	w := f.request("GET", "/reminders", "", "")
	f.check(w, 200, "")
	return decodeBudgetFixture[planning.ReminderList](f.t, w)
}

func (f obligationFixture) createReminderObligation(key, name, due string, day int, reminderDays int, enabled bool, start, end string) planning.Obligation {
	f.t.Helper()
	endField := "null"
	if end != "" {
		endField = fmt.Sprintf("%q", end)
	}
	body := fmt.Sprintf(
		`{"name":%q,"expectedAmount":"15","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":%d},"startDate":%q,"endDate":%s,"reminderDays":%d,"reminderEnabled":%t}`,
		name, day, start, endField, reminderDays, enabled)
	w := f.request("POST", "/obligations", key, body)
	f.check(w, 201, "")
	return decodeBudgetFixture[planning.Obligation](f.t, w)
}

func (f obligationFixture) occurrenceFor(obligationID, dueDate string) planning.Occurrence {
	f.t.Helper()
	return f.occurrenceForUser(f.user, obligationID, dueDate)
}

func (f obligationFixture) occurrenceForUser(user budgetUser, obligationID, dueDate string) planning.Occurrence {
	f.t.Helper()
	w := f.send("GET", user.path()+occurrenceRange, user.token, "", "")
	f.check(w, 200, "")
	for _, item := range decodeBudgetFixture[planning.OccurrencePage](f.t, w).Occurrences {
		if item.ObligationID == obligationID && item.DueDate == dueDate {
			return item
		}
	}
	f.t.Fatalf("occurrence %s for obligation %s not found", dueDate, obligationID)
	return planning.Occurrence{}
}

func reminderByObligation(list planning.ReminderList, obligationID string) *planning.Reminder {
	for i := range list.Reminders {
		if list.Reminders[i].ObligationID == obligationID {
			return &list.Reminders[i]
		}
	}
	return nil
}

func TestRemindersWindowTimezoneAndFilters(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	// America/El_Salvador is UTC-6, so the local civil date is 2026-12-10.
	dueToday := f.createReminderObligation("today", "Today", "2026-12-10", 10, 0, true, "2026-12-10", "2026-12-10")
	dueSoon := f.createReminderObligation("soon", "Soon", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	outside := f.createReminderObligation("outside", "Outside", "2026-12-12", 12, 1, true, "2026-12-12", "2026-12-12")
	overdue := f.createReminderObligation("overdue", "Overdue", "2026-12-09", 9, 0, true, "2026-12-09", "2026-12-09")
	olderOverdue := f.createReminderObligation("older", "Older", "2026-12-08", 8, 5, true, "2026-12-08", "2026-12-08")
	disabled := f.createReminderObligation("disabled", "Disabled", "2026-12-10", 10, 3, false, "2026-12-10", "2026-12-10")
	paused := f.createReminderObligation("paused", "Paused", "2026-12-10", 10, 3, true, "2026-12-10", "2026-12-10")
	archived := f.createReminderObligation("archived", "Archived", "2026-12-10", 10, 3, true, "2026-12-10", "2026-12-10")
	f.check(f.request("PATCH", "/obligations/"+paused.ID, "", `{"status":"PAUSED"}`), 204, "")
	f.check(f.request("DELETE", "/obligations/"+archived.ID, "", ""), 204, "")
	// This obligation falls inside the 30-day reminder horizon but its
	// projection is removed to exercise lazy materialization on the read.
	future := f.createReminderObligation("future", "Future", "2026-12-25", 25, 30, true, "2026-12-25", "2026-12-25")
	f.exec(`DELETE FROM amuniva.obligation_occurrences v USING amuniva.obligations o
		WHERE o.id = v.obligation_id AND o.public_id = $1`, future.ID)
	f.exec("UPDATE amuniva.obligations SET materialized_through = NULL WHERE public_id = $1", future.ID)

	before := f.ledgerSnapshot()
	list := f.reminderList()
	if after := f.ledgerSnapshot(); after != before {
		t.Fatalf("listing reminders touched ledger: %v -> %v", before, after)
	}
	if list.Count != 5 || len(list.Reminders) != 5 {
		t.Fatalf("unexpected reminders: %+v", list)
	}
	wantOrder := []string{olderOverdue.ID, overdue.ID, dueToday.ID, dueSoon.ID, future.ID}
	gotOrder := make([]string, len(list.Reminders))
	for i, item := range list.Reminders {
		gotOrder[i] = item.ObligationID
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("reminder order = %v, want %v", gotOrder, wantOrder)
	}
	if slices.ContainsFunc(list.Reminders, func(item planning.Reminder) bool {
		return item.ObligationID == outside.ID || item.ObligationID == disabled.ID ||
			item.ObligationID == paused.ID || item.ObligationID == archived.ID
	}) {
		t.Fatalf("ineligible obligation produced a reminder: %+v", list)
	}
	checks := map[string]struct {
		name, due, amount string
		overdue           bool
		days              int
	}{
		olderOverdue.ID: {"Older", "2026-12-08", "15.00", true, -2},
		overdue.ID:      {"Overdue", "2026-12-09", "15.00", true, -1},
		dueToday.ID:     {"Today", "2026-12-10", "15.00", false, 0},
		dueSoon.ID:      {"Soon", "2026-12-12", "15.00", false, 2},
		future.ID:       {"Future", "2026-12-25", "15.00", false, 15},
	}
	for _, item := range list.Reminders {
		want := checks[item.ObligationID]
		if item.ObligationName != want.name || item.DueDate != want.due || item.ExpectedAmount != want.amount ||
			item.Currency != "USD" || item.Overdue != want.overdue || item.DaysUntilDue != want.days ||
			item.OccurrenceID == "" {
			t.Fatalf("unexpected reminder item: %+v, want %+v", item, want)
		}
	}
}

func TestReminderTimezoneUsesProfileZone(t *testing.T) {
	clock := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	// In America/El_Salvador (UTC-6) the local date is still 2026-12-09.
	todayLocal := f.createReminderObligation("dec9", "Local", "2026-12-09", 9, 0, true, "2026-12-09", "2026-12-09")
	tomorrowLocal := f.createReminderObligation("dec10", "Tomorrow", "2026-12-10", 10, 0, true, "2026-12-10", "2026-12-10")

	list := f.reminderList()
	if list.Count != 1 || list.Reminders[0].ObligationID != todayLocal.ID || list.Reminders[0].DaysUntilDue != 0 || list.Reminders[0].Overdue {
		t.Fatalf("unexpected local reminders: %+v", list)
	}
	w := f.send("PATCH", "/api/v1/me/profile", f.user.token, "", `{"timeZone":"UTC"}`)
	f.check(w, 200, "")
	list = f.reminderList()
	if list.Count != 2 || list.Reminders[0].ObligationID != todayLocal.ID ||
		list.Reminders[0].DaysUntilDue != -1 || !list.Reminders[0].Overdue ||
		list.Reminders[1].ObligationID != tomorrowLocal.ID || list.Reminders[1].DaysUntilDue != 0 ||
		list.Reminders[1].Overdue {
		t.Fatalf("unexpected UTC reminders: %+v", list)
	}
}

func TestReminderDismissSnoozeAndLifecycle(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	dismissMe := f.createReminderObligation("dismiss", "Dismiss", "2026-12-13", 13, 5, true, "2026-12-13", "2026-12-13")
	snoozeLimit := f.createReminderObligation("limit", "Limit", "2026-12-13", 13, 5, true, "2026-12-13", "2026-12-13")
	snoozeEnd := f.createReminderObligation("end", "End", "2026-12-15", 15, 7, true, "2026-12-15", "2026-12-15")
	payMe := f.createReminderObligation("pay", "PayMe", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	skipMe := f.createReminderObligation("skip", "SkipMe", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	editMe := f.createReminderObligation("edit", "EditMe", "2026-12-14", 14, 5, true, "2026-12-14", "")
	dismissOcc := f.occurrenceFor(dismissMe.ID, "2026-12-13")
	limitOcc := f.occurrenceFor(snoozeLimit.ID, "2026-12-13")
	endOcc := f.occurrenceFor(snoozeEnd.ID, "2026-12-15")
	payOcc := f.occurrenceFor(payMe.ID, "2026-12-12")
	skipOcc := f.occurrenceFor(skipMe.ID, "2026-12-12")
	editOcc := f.occurrenceFor(editMe.ID, "2026-12-14")

	ledgerBefore := f.ledgerSnapshot()
	// Dismiss is idempotent and does not duplicate audit events.
	for range 2 {
		f.check(f.request("POST", "/reminders/"+dismissOcc.ID+"/dismiss", "", ""), 204, "")
	}
	if reminderByObligation(f.reminderList(), dismissMe.ID) != nil {
		t.Fatal("dismissed reminder returned")
	}
	var dismissAudits int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_id = $2 AND action = 'OCCURRENCE_REMINDER_DISMISSED'`,
		f.user.space, dismissOcc.ID).Scan(&dismissAudits); err != nil || dismissAudits != 1 {
		t.Fatalf("dismiss audits = %d, %v", dismissAudits, err)
	}
	// Snoozing a dismissed reminder cannot revive it.
	f.check(f.request("POST", "/reminders/"+dismissOcc.ID+"/snooze", "", `{"days":1}`), 204, "")
	if reminderByObligation(f.reminderList(), dismissMe.ID) != nil {
		t.Fatal("snoozing revived a dismissed reminder")
	}

	// Snooze validates 1..7 days and must not pass due date.
	for _, body := range []string{`{"days":0}`, `{"days":8}`, `{"days":4}`} {
		w := f.request("POST", "/reminders/"+limitOcc.ID+"/snooze", "", body)
		f.check(w, 400, "VALIDATION_FAILED")
		if !strings.Contains(w.Body.String(), `"fields":["days"]`) {
			t.Fatalf("invalid snooze response missing days field: %s", w.Body)
		}
	}
	f.check(f.request("POST", "/reminders/"+limitOcc.ID+"/snooze", "", `{"days":3}`), 204, "")
	f.check(f.request("POST", "/reminders/"+limitOcc.ID+"/snooze", "", `{"days":3}`), 204, "")
	if reminderByObligation(f.reminderList(), snoozeLimit.ID) != nil {
		t.Fatal("snoozed reminder was not hidden")
	}
	f.check(f.request("POST", "/reminders/"+endOcc.ID+"/snooze", "", `{"days":1}`), 204, "")
	var snoozeAudits int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_id = $2 AND action = 'OCCURRENCE_REMINDER_SNOOZED'`,
		f.user.space, limitOcc.ID).Scan(&snoozeAudits); err != nil || snoozeAudits != 1 {
		t.Fatalf("snooze audits = %d, %v", snoozeAudits, err)
	}

	// Rule edit removes the old pending occurrence and creates a new one
	// without inheriting the dismissed state.
	f.check(f.request("POST", "/reminders/"+editOcc.ID+"/dismiss", "", ""), 204, "")
	f.check(f.request("PATCH", "/obligations/"+editMe.ID, "", `{"recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":15}}`), 204, "")
	edited := reminderByObligation(f.reminderList(), editMe.ID)
	if edited == nil || edited.DueDate != "2026-12-15" || edited.OccurrenceID == editOcc.ID {
		t.Fatalf("edited obligation reminder = %+v", edited)
	}

	// Snooze ends on its target date, and timezone-based today moves with the clock.
	clock = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	list := f.reminderList()
	if reminderByObligation(list, snoozeLimit.ID) != nil {
		t.Fatal("snooze ended before its target date")
	}
	if item := reminderByObligation(list, snoozeEnd.ID); item == nil || item.DaysUntilDue != 4 {
		t.Fatalf("snooze did not expire on target date: %+v", item)
	}
	clock = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	list = f.reminderList()
	if item := reminderByObligation(list, snoozeLimit.ID); item == nil || item.DaysUntilDue != 0 {
		t.Fatalf("snooze did not return at due date: %+v", item)
	}
	if after := f.ledgerSnapshot(); after != ledgerBefore {
		t.Fatalf("reminder state operations touched ledger: %v -> %v", ledgerBefore, after)
	}

	// Paying or skipping removes a reminder from the list.
	f.check(f.request("POST", occurrenceRoute(payOcc.ID)+"/pay", "reminder-pay",
		fmt.Sprintf(`{"accountId":%q,"amount":"15","effectiveDate":"2026-12-13"}`, bank)), 204, "")
	if reminderByObligation(f.reminderList(), payMe.ID) != nil {
		t.Fatal("paid occurrence remained in reminders")
	}
	if after := f.ledgerSnapshot(); after[0] != ledgerBefore[0]+1 || after[1] != ledgerBefore[1]+1 || after[4] != ledgerBefore[4] {
		t.Fatalf("unexpected ledger after reminder payment: %v -> %v", ledgerBefore, after)
	}
	ledgerAfterPay := f.ledgerSnapshot()
	f.check(f.request("POST", occurrenceRoute(skipOcc.ID)+"/skip", "", ""), 204, "")
	if reminderByObligation(f.reminderList(), skipMe.ID) != nil {
		t.Fatal("skipped occurrence remained in reminders")
	}
	f.check(f.request("DELETE", occurrenceRoute(skipOcc.ID)+"/skip", "", ""), 204, "")
	if reminderByObligation(f.reminderList(), skipMe.ID) == nil {
		t.Fatal("unskipped occurrence did not return to reminders")
	}
	if after := f.ledgerSnapshot(); after != ledgerAfterPay {
		t.Fatalf("skip/unskip touched ledger: %v -> %v", ledgerAfterPay, after)
	}

	// The global preference empties the API response.
	w := f.send("PATCH", "/api/v1/me/profile", f.user.token, "", `{"remindersEnabled":false}`)
	f.check(w, 200, "")
	disabledList := f.reminderList()
	if disabledList.Count != 0 || len(disabledList.Reminders) != 0 {
		t.Fatalf("disabled reminders returned data: %+v", disabledList)
	}
	w = f.send("PATCH", "/api/v1/me/profile", f.user.token, "", `{"remindersEnabled":true}`)
	f.check(w, 200, "")
	if len(f.reminderList().Reminders) == 0 {
		t.Fatal("re-enabled reminders were empty")
	}
}

func TestReminderAuthorizationAndIDOR(t *testing.T) {
	clock := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	other := f.register()
	obligation := f.createReminderObligation("own", "Own", "2026-12-04", 4, 3, true, "2026-12-04", "2026-12-04")
	foreign := f.createReminderObligationFor(other)
	ownOcc := f.occurrenceFor(obligation.ID, "2026-12-04")
	otherOcc := f.occurrenceForUser(other, foreign, "2026-12-04")
	var household string
	if err := f.owner.QueryRow(t.Context(), `INSERT INTO amuniva.spaces (kind,currency_code,name)
		VALUES ('HOUSEHOLD','USD','Hogar') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	f.exec("INSERT INTO amuniva.space_memberships (space_id,space_kind,user_id,role) VALUES ($1,'HOUSEHOLD',$2,'ADMIN')", household, f.user.user)

	// Cross-space and household access always returns 404.
	for _, tc := range []struct {
		method, path, token, body string
	}{
		{"GET", f.user.path() + "/reminders", other.token, ""},
		{"POST", f.user.path() + "/reminders/" + ownOcc.ID + "/dismiss", other.token, ""},
		{"POST", f.user.path() + "/reminders/" + ownOcc.ID + "/snooze", other.token, `{"days":1}`},
		{"GET", other.path() + "/reminders", f.user.token, ""},
		{"GET", "/api/v1/spaces/" + household + "/reminders", f.user.token, ""},
		{"POST", "/api/v1/spaces/" + household + "/reminders/" + ownOcc.ID + "/dismiss", f.user.token, ""},
		{"POST", f.user.path() + "/reminders/" + otherOcc.ID + "/dismiss", f.user.token, ""},
		{"POST", f.user.path() + "/reminders/" + otherOcc.ID + "/snooze", f.user.token, `{"days":1}`},
		{"POST", f.user.path() + "/reminders/not-a-uuid/dismiss", f.user.token, ""},
	} {
		w := f.send(tc.method, tc.path, tc.token, "", tc.body)
		f.check(w, 404, "NOT_FOUND")
	}
	// The owner can still read and dismiss their own reminder.
	if reminderByObligation(f.reminderList(), obligation.ID) == nil {
		t.Fatal("owner reminder missing before cross-access checks")
	}
	f.check(f.request("POST", "/reminders/"+ownOcc.ID+"/dismiss", "", ""), 204, "")
}

func (f obligationFixture) createReminderObligationFor(user budgetUser) string {
	f.t.Helper()
	body := `{"name":"Foreign","expectedAmount":"5","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":4},"startDate":"2026-12-04","endDate":"2026-12-04","reminderDays":3,"reminderEnabled":true}`
	w := f.send("POST", user.path()+"/obligations", user.token, "foreign", body)
	f.check(w, 201, "")
	return decodeBudgetFixture[planning.Obligation](f.t, w).ID
}

func TestRemindersPaginationKeyset(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	created := 0
	advanceIfNeeded := func() {
		created++
		if created%55 == 0 {
			// Keep the fixed one-minute user mutation window from throttling
			// the fixture while preserving the same civil day.
			clock = clock.Add(61 * time.Second)
		}
	}
	for i := range 5 {
		advanceIfNeeded()
		f.createReminderObligation(fmt.Sprintf("overdue-%d", i), fmt.Sprintf("Overdue %d", i),
			"2026-12-09", 9, 5, true, "2026-12-09", "2026-12-09")
	}
	for i := range 100 {
		advanceIfNeeded()
		f.createReminderObligation(fmt.Sprintf("upcoming-%d", i), fmt.Sprintf("Upcoming %d", i),
			"2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	}
	var occurrences []planning.Occurrence
	occCursor := ""
	for {
		path := occurrenceRange
		if occCursor != "" {
			path += "&cursor=" + occCursor
		}
		w := f.request("GET", path, "", "")
		f.check(w, 200, "")
		page := decodeBudgetFixture[planning.OccurrencePage](t, w)
		occurrences = append(occurrences, page.Occurrences...)
		if page.NextCursor == nil {
			break
		}
		occCursor = *page.NextCursor
	}
	if len(occurrences) != 105 {
		t.Fatalf("fixture occurrences = %d, want 105", len(occurrences))
	}
	expected := make(map[string]bool, len(occurrences))
	for _, item := range occurrences {
		expected[item.ID] = true
	}
	var all []planning.Reminder
	cursor := ""
	for pageIndex := 0; ; pageIndex++ {
		path := "/reminders"
		if cursor != "" {
			path += "?cursor=" + cursor
		}
		w := f.request("GET", path, "", "")
		f.check(w, 200, "")
		page := decodeBudgetFixture[planning.ReminderList](t, w)
		if page.Count != 105 {
			t.Fatalf("page %d count = %d, want 105", pageIndex, page.Count)
		}
		if pageIndex == 0 && len(page.Reminders) != 20 {
			t.Fatalf("default page size = %d, want 20", len(page.Reminders))
		}
		all = append(all, page.Reminders...)
		if page.NextCursor == nil {
			break
		}
		if pageIndex > 10 {
			t.Fatal("pagination did not terminate")
		}
		cursor = *page.NextCursor
	}
	if len(all) != 105 {
		t.Fatalf("walked reminders = %d, want 105", len(all))
	}
	seen := make(map[string]bool, len(all))
	for i, item := range all {
		if seen[item.OccurrenceID] || !expected[item.OccurrenceID] {
			t.Fatalf("duplicate or foreign reminder occurrence: %+v", item)
		}
		seen[item.OccurrenceID] = true
		if i == 0 {
			continue
		}
		prev := all[i-1]
		if prev.Overdue != item.Overdue {
			if !prev.Overdue && item.Overdue {
				t.Fatalf("overdue reminder after upcoming at %d: %+v", i, item)
			}
			continue
		}
		if prev.DueDate > item.DueDate || (prev.DueDate == item.DueDate && prev.OccurrenceID > item.OccurrenceID) {
			t.Fatalf("reminder order broken at %d: %+v then %+v", i, prev, item)
		}
	}

	// Custom page size and validation bounds.
	w := f.request("GET", "/reminders?pageSize=100", "", "")
	f.check(w, 200, "")
	hundred := decodeBudgetFixture[planning.ReminderList](t, w)
	if len(hundred.Reminders) != 100 || hundred.Count != 105 || hundred.NextCursor == nil {
		t.Fatalf("pageSize=100 result = len=%d count=%d cursor=%v", len(hundred.Reminders), hundred.Count, hundred.NextCursor)
	}
	for _, query := range []string{"pageSize=0", "pageSize=101", "pageSize=-1", "pageSize=abc"} {
		w := f.request("GET", "/reminders?"+query, "", "")
		f.check(w, 400, "VALIDATION_FAILED")
		if !strings.Contains(w.Body.String(), `"fields":["pageSize"]`) {
			t.Fatalf("%s did not report pageSize: %s", query, w.Body)
		}
	}
	for query, field := range map[string]string{
		"cursor=": "cursor", "cursor=a&cursor=b": "cursor",
		"pageSize=": "pageSize", "pageSize=1&pageSize=2": "pageSize",
		"unknown=1": "query",
	} {
		w := f.request("GET", "/reminders?"+query, "", "")
		f.check(w, 400, "VALIDATION_FAILED")
		if !strings.Contains(w.Body.String(), `"fields":["`+field+`"]`) {
			t.Fatalf("%s did not report %s: %s", query, field, w.Body)
		}
	}

	// A valid cursor is opaque, bound to the space and bound to the civil day.
	first := f.request("GET", "/reminders?pageSize=2", "", "")
	f.check(first, 200, "")
	firstPage := decodeBudgetFixture[planning.ReminderList](t, first)
	if firstPage.NextCursor == nil {
		t.Fatal("first small page has no cursor")
	}
	validCursor := *firstPage.NextCursor
	malformed := f.request("GET", "/reminders?cursor=not-a-cursor", "", "")
	f.check(malformed, 400, "VALIDATION_FAILED")
	tamperedBytes := []byte(validCursor)
	if tamperedBytes[0] == 'A' {
		tamperedBytes[0] = 'B'
	} else {
		tamperedBytes[0] = 'A'
	}
	tampered := string(tamperedBytes)
	for label, url := range map[string]string{
		"malformed":   "/reminders?cursor=not-a-cursor",
		"tampered":    "/reminders?cursor=" + tampered,
		"other-space": "/reminders?cursor=" + validCursor,
	} {
		if label == "other-space" {
			other := f.register()
			w := f.send("GET", other.path()+"/reminders?cursor="+validCursor, other.token, "", "")
			f.check(w, 400, "VALIDATION_FAILED")
			if w.Body.String() != malformed.Body.String() || !strings.Contains(w.Body.String(), `"fields":["cursor"]`) {
				t.Fatalf("other-space cursor leaked details: %s", w.Body)
			}
			continue
		}
		w := f.request("GET", url, "", "")
		f.check(w, 400, "VALIDATION_FAILED")
		if w.Body.String() != malformed.Body.String() || !strings.Contains(w.Body.String(), `"fields":["cursor"]`) {
			t.Fatalf("%s cursor response differs from malformed cursor: %s", label, w.Body)
		}
	}
	// The cursor's civil day is part of the keyset; a new day rejects it.
	clock = clock.Add(24 * time.Hour)
	oldDay := f.request("GET", "/reminders?cursor="+validCursor, "", "")
	f.check(oldDay, 400, "VALIDATION_FAILED")
	if oldDay.Body.String() != malformed.Body.String() || !strings.Contains(oldDay.Body.String(), `"fields":["cursor"]`) {
		t.Fatalf("old-day cursor leaked details: %s", oldDay.Body)
	}
}

func TestReminderMutationsRequireEligibleOccurrence(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	disabled := f.createReminderObligation("disabled", "Disabled", "2026-12-12", 12, 3, false, "2026-12-12", "2026-12-12")
	paused := f.createReminderObligation("paused", "Paused", "2026-12-12", 12, 3, true, "2026-12-12", "2026-12-12")
	archived := f.createReminderObligation("archived", "Archived", "2026-12-09", 9, 3, true, "2026-12-09", "2026-12-09")
	global := f.createReminderObligation("global", "Global", "2026-12-12", 12, 3, true, "2026-12-12", "2026-12-12")
	skipped := f.createReminderObligation("skipped", "Skipped", "2026-12-12", 12, 3, true, "2026-12-12", "2026-12-12")
	f.check(f.request("PATCH", "/obligations/"+paused.ID, "", `{"status":"PAUSED"}`), 204, "")
	f.check(f.request("DELETE", "/obligations/"+archived.ID, "", ""), 204, "")
	skippedOcc := f.occurrenceFor(skipped.ID, "2026-12-12")
	f.check(f.request("POST", occurrenceRoute(skippedOcc.ID)+"/skip", "", ""), 204, "")
	disabledOcc := f.occurrenceFor(disabled.ID, "2026-12-12")
	pausedOcc := f.occurrenceFor(paused.ID, "2026-12-12")
	archivedOcc := f.occurrenceFor(archived.ID, "2026-12-09")
	globalOcc := f.occurrenceFor(global.ID, "2026-12-12")
	f.check(f.send("PATCH", "/api/v1/me/profile", f.user.token, "", `{"remindersEnabled":false}`), 200, "")

	unknownDismiss := f.request("POST", "/reminders/0193d88a-9e4b-7ade-9856-a9c7ba23e6ff/dismiss", "", "")
	f.check(unknownDismiss, 404, "NOT_FOUND")
	unknownSnooze := f.request("POST", "/reminders/0193d88a-9e4b-7ade-9856-a9c7ba23e6ff/snooze", "", `{"days":1}`)
	f.check(unknownSnooze, 404, "NOT_FOUND")
	var auditsBefore int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND action IN ('OCCURRENCE_REMINDER_DISMISSED', 'OCCURRENCE_REMINDER_SNOOZED')`,
		f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	if auditsBefore != 0 {
		t.Fatalf("unexpected reminder audits before: %d", auditsBefore)
	}
	cases := []struct {
		label string
		occ   string
	}{
		{"disabled reminder", disabledOcc.ID},
		{"paused obligation", pausedOcc.ID},
		{"archived obligation", archivedOcc.ID},
		{"global preference disabled", globalOcc.ID},
		{"non-pending occurrence", skippedOcc.ID},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			w := f.request("POST", "/reminders/"+tc.occ+"/dismiss", "", "")
			f.check(w, 404, "NOT_FOUND")
			if w.Body.String() != unknownDismiss.Body.String() {
				t.Fatalf("dismiss 404 body differs from not found: %s vs %s", w.Body, unknownDismiss.Body)
			}
			w = f.request("POST", "/reminders/"+tc.occ+"/snooze", "", `{"days":1}`)
			f.check(w, 404, "NOT_FOUND")
			if w.Body.String() != unknownSnooze.Body.String() {
				t.Fatalf("snooze 404 body differs from not found: %s vs %s", w.Body, unknownSnooze.Body)
			}
		})
	}
	// Ineligible occurrences return 404 before snooze body validation.
	w := f.request("POST", "/reminders/"+disabledOcc.ID+"/snooze", "", `{"days":9}`)
	f.check(w, 404, "NOT_FOUND")
	var auditsAfter int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND action IN ('OCCURRENCE_REMINDER_DISMISSED', 'OCCURRENCE_REMINDER_SNOOZED')`,
		f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore {
		t.Fatalf("ineligible reminder mutations wrote audits: %d -> %d", auditsBefore, auditsAfter)
	}
}

func TestReminderReappearsAfterReversal(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	dismissed := f.createReminderObligation("reversal-dismiss", "Dismissed", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	snoozed := f.createReminderObligation("reversal-snooze", "Snoozed", "2026-12-14", 14, 5, true, "2026-12-14", "2026-12-14")
	dismissOcc := f.occurrenceFor(dismissed.ID, "2026-12-12")
	snoozeOcc := f.occurrenceFor(snoozed.ID, "2026-12-14")
	f.check(f.request("POST", "/reminders/"+dismissOcc.ID+"/dismiss", "", ""), 204, "")
	f.check(f.request("POST", "/reminders/"+snoozeOcc.ID+"/snooze", "", `{"days":1}`), 204, "")
	if reminderByObligation(f.reminderList(), dismissed.ID) != nil ||
		reminderByObligation(f.reminderList(), snoozed.ID) != nil {
		t.Fatal("dismissed or snoozed reminder still listed before payment")
	}
	for i, tc := range []struct {
		obligation, occurrence, dueDate, key string
	}{
		{dismissed.ID, dismissOcc.ID, "2026-12-12", "reversal-dismiss"},
		{snoozed.ID, snoozeOcc.ID, "2026-12-14", "reversal-snooze"},
	} {
		payKey := fmt.Sprintf("pay-reminder-reversal-%d", i)
		f.check(f.request("POST", occurrenceRoute(tc.occurrence)+"/pay", payKey,
			fmt.Sprintf(`{"accountId":%q,"amount":"15","effectiveDate":"2026-12-10"}`, bank)), 204, "")
		if reminderByObligation(f.reminderList(), tc.obligation) != nil {
			t.Fatal("paid occurrence remained in reminders")
		}
		paid := f.occurrenceFor(tc.obligation, tc.dueDate)
		if paid.TransactionID == nil {
			t.Fatalf("paid occurrence missing transaction: %+v", paid)
		}
		w := f.request("POST", "/transactions/"+*paid.TransactionID+"/reversal", tc.key, "")
		f.check(w, 201, "")
		if reminderByObligation(f.reminderList(), tc.obligation) == nil {
			t.Fatalf("reminder did not reappear after reversal for %s", tc.key)
		}
	}
}

func TestReminderDSTCivilDates(t *testing.T) {
	// America/New_York springs forward on 2026-03-08 at 02:00 local.
	clock := time.Date(2026, 3, 8, 4, 30, 0, 0, time.UTC) // 2026-03-07 23:30 EST
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	f.check(f.send("PATCH", "/api/v1/me/profile", f.user.token, "", `{"timeZone":"America/New_York"}`), 200, "")
	today := f.createReminderObligation("dst-today", "DST Today", "2026-03-07", 7, 0, true, "2026-03-07", "2026-03-07")
	tomorrow := f.createReminderObligation("dst-tomorrow", "DST Tomorrow", "2026-03-08", 8, 1, true, "2026-03-08", "2026-03-08")
	list := f.reminderList()
	if list.Count != 2 || len(list.Reminders) != 2 ||
		list.Reminders[0].ObligationID != today.ID || list.Reminders[0].DaysUntilDue != 0 || list.Reminders[0].Overdue ||
		list.Reminders[1].ObligationID != tomorrow.ID || list.Reminders[1].DaysUntilDue != 1 || list.Reminders[1].Overdue {
		t.Fatalf("unexpected reminders before DST transition: %+v", list)
	}
	clock = time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC) // 2026-03-08 03:30 EDT
	list = f.reminderList()
	if list.Count != 2 || len(list.Reminders) != 2 ||
		list.Reminders[0].ObligationID != today.ID || list.Reminders[0].DaysUntilDue != -1 || !list.Reminders[0].Overdue ||
		list.Reminders[1].ObligationID != tomorrow.ID || list.Reminders[1].DaysUntilDue != 0 || list.Reminders[1].Overdue {
		t.Fatalf("unexpected reminders after DST transition: %+v", list)
	}
}
