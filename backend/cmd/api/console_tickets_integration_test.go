//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func (f supportFixture) get(token, path string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest("GET", f.origin+"/console/api/v1/"+path, nil)
	req.Header.Set("Cookie", consoleSession+"="+token)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
		f.t.Fatalf("GET response %d, want %d with no-store", w.Code, status)
	}
	return w
}

func (f supportFixture) createTicket(token, body string) string {
	f.t.Helper()
	return decodeBudgetFixture[map[string]string](f.t, f.post(token, "tickets", body, 200))["id"]
}

const createBody = `{"subject":"Support sentinel"}`
const noteBody = `{"note":"Private sentinel"}`

func TestConsoleTicketPermissions(t *testing.T) {
	for _, role := range []string{"Owner", "Admin", "Support", "Billing", "Viewer"} {
		t.Run(role, func(t *testing.T) {
			f := newSupport(t)
			actor, _, token := f.staff(role)
			_, _, manager := f.staff("Support")
			key := f.createTicket(manager, createBody)
			path := "tickets/" + key
			read, manage := role != "Viewer", role != "Viewer" && role != "Billing"
			f.get(actor.token, "operations", 401)
			f.get(token, "operations", 200)
			for _, route := range []string{"tickets", path} {
				f.get(actor.token, route, 401)
				if read {
					f.get(token, route, 200)
				} else {
					f.get(token, route, 403)
				}
			}
			for _, tc := range []struct {
				route, body, action string
				allowed             bool
				status              int
			}{
				{"tickets", createBody, "TICKET_CREATE", manage, 200},
				{path + "/assignee", fmt.Sprintf(`{"assignee":%q}`, actor.user), "TICKET_ASSIGN", manage, 204},
				{path + "/status", `{"status":"PENDING"}`, "TICKET_STATUS", manage, 204},
				{path + "/note", noteBody, "TICKET_NOTE", read, 204},
			} {
				f.post(actor.token, tc.route, tc.body, 401)
				if f.request(token, tc.route, tc.body, budgetOrigin).Code != 403 {
					t.Fatal("cross-origin write")
				}
				if !tc.allowed {
					tc.status = 403
				}
				f.post(token, tc.route, tc.body, tc.status)
				if !tc.allowed {
					deletionAssert(t, f.budgetFixture, `SELECT count(*)=1 AND bool_and(NOT success AND reason IS NULL
                    AND to_jsonb(e)::text NOT LIKE '%sentinel%' AND
                    CASE WHEN action='TICKET_CREATE' THEN target_id IS NULL ELSE target_id=$3 END)
                    FROM amuniva.console_events e WHERE actor_id=$1 AND action=$2`, actor.user, tc.action, key)
				}
			}
			if manage {
				list := decodeBudgetFixture[platform.TicketPage](t, f.get(token, "tickets?status=PENDING&assignee="+actor.user, 200))
				if len(list.Items) != 1 || list.Items[0].ID != key {
					t.Fatal("filters")
				}
				detail := decodeBudgetFixture[platform.Detail](t, f.get(token, path, 200))
				if len(detail.History) != 4 || detail.History[0].Note != "Private sentinel" || detail.History[0].Actor != actor.user || detail.History[1].Status != "PENDING" || detail.History[2].Assignee != actor.user {
					t.Fatal("incomplete history")
				}
				deletionAssert(t, f.budgetFixture, `SELECT count(DISTINCT action)=4 AND bool_and(success AND reason IS NULL AND to_jsonb(e)::text NOT LIKE '%sentinel%') FROM amuniva.console_events e WHERE target_id=$1`, key)
				f.exec("UPDATE amuniva.console_roles SET role='Viewer' WHERE user_id=$1", actor.user)
				f.get(token, path, 403)
				f.post(token, path+"/note", noteBody, 403)
			}
		})
	}
}

func TestConsoleTicketLifecycle(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Support")
	u := f.register()
	home := createHouseholdFixture(t, f.budgetFixture, u, "create", `{"name":"Casa"}`)
	newBody := fmt.Sprintf(`{"userId":%q,"householdId":%q,"subject":"Case","priority":"HIGH"}`, u.user, home.ID)
	for _, bad := range []string{`{}`, `{"subject":" "}`, `{"subject":"@test"}`, `{"subject":"test","priority":"INVALID"}`, fmt.Sprintf(`{"subject":%q}`, strings.Repeat("x", 121))} {
		f.post(token, "tickets", bad, 400)
	}
	f.post(token, "tickets", `{"subject":"Test","userId":"00000000-0000-0000-0000-000000000000"}`, 404)
	f.post(token, "tickets", strings.Replace(newBody, home.ID, u.space, 1), 404)
	key := f.createTicket(token, newBody)
	path := "tickets/" + key
	detail := decodeBudgetFixture[platform.Detail](t, f.get(token, path, 200))
	if detail.UserID != u.user || detail.HouseholdID != home.ID || detail.Priority != "HIGH" {
		t.Fatal("bad reference")
	}
	f.get(token, "tickets?status=other", 400)
	f.get(token, "tickets?assignee=unknown", 400)
	f.get(token, path+"?cursor=bad", 400)
	f.post(token, path+"/assignee", fmt.Sprintf(`{"assignee":%q}`, u.user), 404)
	f.post(token, path+"/note", fmt.Sprintf(`{"note":%q}`, strings.Repeat("x", 1001)), 400)
	f.post(token, path+"/note", noteBody, 204)
	f.check(f.send("POST", deletePath, u.token, "close", deleteBody), 202, "")
	f.post(token, "tickets", newBody, 404)
	f.exec("UPDATE amuniva.users SET deletion_scheduled_at=now()-interval '1 day' WHERE id=$1", u.user)
	worker := db.NewOutboxStore(spaceTestPool(t, "DB_TEST_WORKER_URL"))
	if done, err := worker.PurgeDueAccount(t.Context()); err != nil || !done {
		t.Fatal("purge", err)
	}
	f.post(token, "tickets", newBody, 404)
	if strings.Contains(f.get(token, path, 200).Body.String(), u.user) {
		t.Fatal("link survived purge")
	}
	for _, step := range []struct {
		state string
		code  int
	}{
		{"CLOSED", 409}, {"INVALID", 400}, {"PENDING", 204}, {"OPEN", 204}, {"RESOLVED", 204}, {"PENDING", 409}, {"OPEN", 204}, {"PENDING", 204}, {"RESOLVED", 204}, {"CLOSED", 204}, {"OPEN", 409},
	} {
		f.post(token, path+"/status", fmt.Sprintf(`{"status":%q}`, step.state), step.code)
	}
	f.post(token, path+"/note", noteBody, 409)
	f.post(token, path+"/assignee", `{"assignee":""}`, 409)
	if _, err := worker.PurgeRetention(t.Context(), 1000); err != nil {
		t.Fatal(err)
	}
	f.get(token, path, 200)
	f.exec("UPDATE amuniva.console_tickets SET closed_at=now()-interval '366 days' WHERE id=$1", key)
	if _, err := worker.PurgeRetention(t.Context(), 1000); err != nil {
		t.Fatal(err)
	}
	f.get(token, path, 404)
	deletionAssert(t, f.budgetFixture, `SELECT NOT EXISTS(SELECT FROM amuniva.console_ticket_history WHERE ticket_id=$1) AND EXISTS(SELECT FROM amuniva.console_events WHERE target_id=$1)`, key)
}

func TestConsoleOperations(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Viewer")
	_, _, staff := f.staff("Support")
	// Independent API instances give cold reads after each fixture change,
	// without relaxing the TTL or waiting in real time.
	coldPanel := func() *httptest.ResponseRecorder {
		fresh := f
		fresh.handler = newServer(contractConfig(), slog.New(slog.DiscardHandler), f.runtime).Handler
		return fresh.get(token, "operations", 200)
	}
	read := func() platform.Operations {
		return decodeBudgetFixture[platform.Operations](t, coldPanel())
	}
	before := decodeBudgetFixture[platform.Operations](t, f.get(token, "operations", 200))
	u := f.register()
	createHouseholdFixture(t, f.budgetFixture, u, "create", `{"name":"Private sentinel"}`)
	f.createTicket(staff, createBody)
	f.exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at,attempts,dead_at)
        VALUES ('identity.welcome','user',$1,'{}',now()-interval '2 hours',10,now()),
        ('identity.welcome','user',$1,'{}',now()-interval '1 hour',0,NULL)`, actor.user)
	f.exec(`INSERT INTO amuniva.audit_events(action,resource_type,resource_id,actor_user_id) VALUES ('DATA_EXPORTED','USER',$1,$1)`, u.user)
	if hit := decodeBudgetFixture[platform.Operations](t, f.get(staff, "operations", 200)); hit.Open != before.Open {
		t.Fatal("panel cache not shared between actors")
	}
	f.get(actor.token, "operations", 401)
	w := coldPanel()
	if strings.Contains(w.Body.String(), u.user) || strings.Contains(w.Body.String(), "@") || strings.Contains(w.Body.String(), "sentinel") {
		t.Fatal("private panel data")
	}
	row := decodeBudgetFixture[map[string]any](t, w)
	supportKeys(t, row, "paymentReviews", "activeUsers", "activeHouseholds", "open", "pending", "resolved", "mailPending", "mailFailed", "lastFailure", "oldestSeconds", "exports", "purgesFailed", "purgesPending", "weeks", "beta", "expiring", "expired", "unassigned")
	supportKeys(t, row["beta"], "sent", "registered", "verified", "active")
	for _, week := range row["weeks"].([]any) {
		supportKeys(t, week, "week", "signups", "closures")
	}
	after := read()
	if len(after.Weeks) != 8 || after.Weeks[7].Signups <= before.Weeks[7].Signups || after.ActiveUsers <= before.ActiveUsers ||
		after.ActiveHouseholds <= before.ActiveHouseholds || after.Unassigned != before.Unassigned+1 || after.Open != before.Open+1 || after.MailPending <= before.MailPending ||
		after.MailFailed <= before.MailFailed || after.OldestSeconds < 3600 || after.Exports <= before.Exports {
		t.Fatal("incorrect operations counts")
	}
	closing := f.register()
	f.check(f.send("POST", deletePath, closing.token, "close", deleteBody), 202, "")
	if read().PurgesPending != after.PurgesPending+1 {
		t.Fatal("pending purge count")
	}
	f.exec(`UPDATE amuniva.users SET purge_attempts=1,purge_next_attempt_at=deletion_scheduled_at+interval '1 hour' WHERE id=$1`, closing.user)
	failed := read()
	if failed.PurgesFailed != after.PurgesFailed+1 || failed.PurgesPending != after.PurgesPending {
		t.Fatal("purge retry counts")
	}
	f.exec(`UPDATE amuniva.users SET deletion_scheduled_at=now()-interval '1 day',purge_next_attempt_at=now()-interval '1 hour' WHERE id=$1`, closing.user)
	if done, err := db.NewOutboxStore(spaceTestPool(t, "DB_TEST_WORKER_URL")).PurgeDueAccount(t.Context()); err != nil || !done {
		t.Fatal("purge", err)
	}
	if read().Weeks[7].Closures != after.Weeks[7].Closures+1 {
		t.Fatal("final closure count")
	}
}

func TestConsoleTicketSerialization(t *testing.T) {
	f := newSupport(t)
	actor, _, staff := f.staff("Support")
	_, _, admin := f.staff("Admin")
	key := f.createTicket(staff, createBody)
	path := "tickets/" + key + "/status"
	// Both actors resolve the same OPEN case. Only one transition may commit.
	codes := make(chan int, 2)
	for _, token := range []string{staff, admin} {
		go func() { codes <- f.request(token, path, `{"status":"RESOLVED"}`, f.origin).Code }()
	}
	first, second := <-codes, <-codes
	if min(first, second) != 204 || max(first, second) != 409 {
		t.Fatal("concurrent transition", first, second)
	}
	deletionAssert(t, f.budgetFixture, `SELECT (SELECT count(*) FROM amuniva.console_ticket_history WHERE ticket_id=$1 AND action='TICKET_STATUS')=1 AND
    (SELECT count(*) FROM amuniva.console_events WHERE target_id=$1 AND action='TICKET_STATUS')=1`, key)

	service := platform.New(f.runtime)
	cached, err := service.Authorize(t.Context(), staff, platform.ManageTickets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Operations(t.Context(), cached); err != nil {
		t.Fatal(err)
	}
	f.exec("UPDATE amuniva.console_roles SET role='Viewer' WHERE user_id=$1", actor.user)
	if err := service.UpdateTicket(t.Context(), cached, key, platform.SetStatus, "CLOSED"); !errors.Is(err, identity.ErrConsoleDenied) {
		t.Fatal("stale writer")
	}
	if _, err := service.Ticket(t.Context(), cached, key, ""); !errors.Is(err, identity.ErrConsoleDenied) {
		t.Fatal("stale reader")
	}
	if _, err := service.Operations(t.Context(), cached); !errors.Is(err, identity.ErrConsoleDenied) {
		t.Fatal("stale panel role")
	}
	f.post(admin, "tickets/"+key+"/assignee", fmt.Sprintf(`{"assignee":%q}`, actor.user), 404)
}

func TestConsoleTicketPagesAndQuota(t *testing.T) {
	f := newSupport(t)
	actor, _, token := f.staff("Support")
	key := f.createTicket(token, createBody)
	f.exec(`INSERT INTO amuniva.console_tickets(subject,assignee_id) SELECT 'Test',$1 FROM generate_series(1,51)`, actor.user)
	f.exec(`INSERT INTO amuniva.console_ticket_history(ticket_id,actor_id,action,note)
    SELECT $1,$2,'TICKET_NOTE','Test' FROM generate_series(1,50)`, key, actor.user)
	path := "tickets?assignee=" + actor.user
	list := decodeBudgetFixture[platform.TicketPage](t, f.get(token, path, 200))
	next := decodeBudgetFixture[platform.TicketPage](t, f.get(token, path+"&cursor="+list.Next, 200))
	if len(list.Items) != 50 || len(next.Items) != 1 || next.Next != "" || list.Next == next.Items[0].ID {
		t.Fatal("ticket pagination")
	}
	path = "tickets/" + key
	detail := decodeBudgetFixture[platform.Detail](t, f.get(token, path, 200))
	older := decodeBudgetFixture[platform.Detail](t, f.get(token, path+"?cursor="+detail.Next, 200))
	if len(detail.History) != 50 || len(older.History) != 1 || older.Next != "" || older.History[0].Action != "TICKET_CREATE" {
		t.Fatal("history pagination")
	}
	for range 20 {
		f.post(token, path+"/note", noteBody, 204)
	}
	if w := f.post(token, path+"/note", noteBody, 429); w.Header().Get("Retry-After") == "" {
		t.Fatal("missing retry time")
	}
}

// Fail only the audit insert, after the state change and timeline insert.
type ticketAuditFailure struct{ databasePool }
type ticketAuditTx struct{ pgx.Tx }

func (p ticketAuditFailure) BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
	tx, err := p.databasePool.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return ticketAuditTx{tx}, nil
}

func (tx ticketAuditTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.HasPrefix(sql, "-- name: RecordConsoleSupport ") {
		return pgconn.CommandTag{}, errors.New("audit unavailable")
	}
	return tx.Tx.Exec(ctx, sql, args...)
}

func TestConsoleTicketAuditRollback(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Support")
	key := f.createTicket(token, createBody)
	f.handler = newServer(contractConfig(), slog.New(slog.DiscardHandler), ticketAuditFailure{f.runtime}).Handler
	path := "tickets/" + key
	f.post(token, path+"/status", `{"status":"PENDING"}`, 500)
	f.post(token, path+"/note", noteBody, 500)
	detail := decodeBudgetFixture[platform.Detail](t, f.get(token, path, 200))
	if detail.Status != "OPEN" || len(detail.History) != 1 || detail.History[0].Action != "TICKET_CREATE" {
		t.Fatal("unaudited change survived rollback")
	}
}

func TestConsoleTicketAssignmentRetry(t *testing.T) {
	f := newSupport(t)
	_, _, token := f.staff("Support")
	member, _, _ := f.staff("Billing")
	key := f.createTicket(token, createBody)
	path := "tickets/" + key + "/assignee"
	body := fmt.Sprintf(`{"assignee":%q}`, member.user)
	const clearAssignment = `{"assignee":""}`
	f.post(token, "tickets/00000000-0000-0000-0000-000000000000/assignee", body, 404)
	f.post(token, path, clearAssignment, 204)
	for range 2 {
		f.post(token, path, body, 204)
	}
	detail := decodeBudgetFixture[platform.Detail](t, f.get(token, "tickets/"+key, 200))
	if detail.Assignee != member.user || len(detail.History) != 2 {
		t.Fatal("assignment repeated or missing")
	}
	f.exec("UPDATE amuniva.console_roles SET role='Viewer' WHERE user_id=$1", member.user)
	f.post(token, path, body, 404)
	for range 2 {
		f.post(token, path, clearAssignment, 204)
	}
	deletionAssert(t, f.budgetFixture, `SELECT
        (SELECT count(*) FROM amuniva.console_events WHERE target_id=$1 AND action='TICKET_ASSIGN' AND success)=2 AND
        (SELECT count(*) FROM amuniva.console_ticket_history WHERE ticket_id=$1 AND action='TICKET_ASSIGN')=2 AND
        (SELECT assignee_id IS NULL FROM amuniva.console_tickets WHERE id=$1)`, key)
}
