//go:build integration

package main

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/planning"
)

func (f obligationFixture) createReminderObligationForUser(user budgetUser, key, name string) planning.Obligation {
	f.t.Helper()
	body := fmt.Sprintf(`{"name":%q,"expectedAmount":"15","recurrence":{"frequency":"MONTHLY","interval":1,"dayOfMonth":12},"startDate":"2026-12-12","endDate":"2026-12-12","reminderDays":2,"reminderEnabled":true}`, name)
	w := f.send("POST", user.path()+"/obligations", user.token, key, body)
	f.check(w, 201, "")
	return decodeBudgetFixture[planning.Obligation](f.t, w)
}

func TestRateLimitAuthenticatedReminderMutations(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	other := f.register()
	obligation := f.createReminderObligation("own", "Own", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	otherObligation := f.createReminderObligationForUser(other, "other", "Other")
	occurrence := f.occurrenceFor(obligation.ID, "2026-12-12")
	otherOccurrence := f.occurrenceForUser(other, otherObligation.ID, "2026-12-12")

	for range 30 {
		f.check(f.request("POST", "/reminders/"+occurrence.ID+"/dismiss", "", ""), 204, "")
	}
	var auditsBefore, auditsAfter int
	var snapshotBefore, snapshotAfter string
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT to_jsonb(v)::text FROM amuniva.obligation_occurrences v
		WHERE space_id = $1 AND public_id = $2`, f.user.space, occurrence.ID).Scan(&snapshotBefore); err != nil {
		t.Fatal(err)
	}
	w := f.request("POST", "/reminders/"+occurrence.ID+"/dismiss", "", "")
	f.check(w, 429, "RATE_LIMITED")
	if retry, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || retry < 1 {
		t.Fatalf("missing or invalid Retry-After: %q", w.Header().Get("Retry-After"))
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT to_jsonb(v)::text FROM amuniva.obligation_occurrences v
		WHERE space_id = $1 AND public_id = $2`, f.user.space, occurrence.ID).Scan(&snapshotAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore || snapshotAfter != snapshotBefore {
		t.Fatalf("rejected request changed state: audits %d -> %d, occurrence changed=%t", auditsBefore, auditsAfter, snapshotBefore != snapshotAfter)
	}
	// Another authenticated user has an independent bucket.
	f.check(f.send("POST", other.path()+"/reminders/"+otherOccurrence.ID+"/dismiss", other.token, "", ""), 204, "")
	// After the one-minute window the original user recovers.
	clock = clock.Add(time.Minute)
	f.check(f.request("POST", "/reminders/"+occurrence.ID+"/dismiss", "", ""), 204, "")
}

func TestRateLimitAuthenticatedObligationMutations(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	other := f.register()
	obligation := f.createReminderObligation("rate-own", "Rate Own", "2026-12-12", 12, 2, true, "2026-12-12", "2026-12-12")
	otherObligation := f.createReminderObligationForUser(other, "rate-other", "Rate Other")
	// The creation consumed one of the 60 obligation mutation slots.
	for range 59 {
		f.check(f.request("PATCH", "/obligations/"+obligation.ID, "", `{}`), 204, "")
	}
	var auditsBefore, auditsAfter int
	var snapshotBefore, snapshotAfter string
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.QueryRow(t.Context(), `SELECT to_jsonb(o)::text FROM amuniva.obligations o
		WHERE space_id = $1 AND public_id = $2`, f.user.space, obligation.ID).Scan(&snapshotBefore); err != nil {
		t.Fatal(err)
	}
	w := f.request("PATCH", "/obligations/"+obligation.ID, "", `{"name":"Changed"}`)
	f.check(w, 429, "RATE_LIMITED")
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("429 missing Retry-After")
	}
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.QueryRow(t.Context(), `SELECT to_jsonb(o)::text FROM amuniva.obligations o
		WHERE space_id = $1 AND public_id = $2`, f.user.space, obligation.ID).Scan(&snapshotAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore || snapshotAfter != snapshotBefore || strings.Contains(snapshotAfter, "Changed") {
		t.Fatalf("rejected request changed state: audits %d -> %d", auditsBefore, auditsAfter)
	}
	// User B is not affected by user A's exhausted quota.
	f.check(f.send("PATCH", other.path()+"/obligations/"+otherObligation.ID, other.token, "", `{"name":"Other changed"}`), 204, "")
	// The window resets after one minute.
	clock = clock.Add(time.Minute)
	f.check(f.request("PATCH", "/obligations/"+obligation.ID, "", `{"name":"Changed"}`), 204, "")
	var name string
	if err := f.runtime.QueryRow(t.Context(), `SELECT name FROM amuniva.obligations WHERE public_id = $1`, obligation.ID).Scan(&name); err != nil || name != "Changed" {
		t.Fatalf("updated name = %q, %v", name, err)
	}
}

func TestRateLimitMovementMetadataPatch(t *testing.T) {
	clock := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	base := newBudgetFixtureWithClock(t, func() time.Time { return clock })
	f := obligationFixture{base, base.register()}
	bank := f.account(f.user, "BANK", "100")
	movement := f.movement(f.user, "metadata-limit", "EXPENSE", bank, "", "", "10", "2026-12-10")
	detailPath := f.user.path() + "/transactions/" + movement.ID
	for range 60 {
		w := f.send("PATCH", detailPath, f.user.token, "", `{}`)
		if w.Code != 400 {
			t.Fatalf("invalid metadata patch status = %d, want 400", w.Code)
		}
	}
	before := f.send("GET", detailPath, f.user.token, "", "")
	f.check(before, 200, "")
	var auditsBefore int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}
	rejected := f.send("PATCH", detailPath, f.user.token, "", `{"description":"Changed"}`)
	f.check(rejected, 429, "RATE_LIMITED")
	if rejected.Header().Get("Retry-After") == "" {
		t.Fatal("429 missing Retry-After")
	}
	after := f.send("GET", detailPath, f.user.token, "", "")
	f.check(after, 200, "")
	if after.Body.String() != before.Body.String() || strings.Contains(after.Body.String(), "Changed") {
		t.Fatal("rejected metadata patch changed the movement")
	}
	var auditsAfter int
	if err := f.runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events WHERE space_id = $1`, f.user.space).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore {
		t.Fatalf("rejected metadata patch wrote audits: %d -> %d", auditsBefore, auditsAfter)
	}
}
