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
