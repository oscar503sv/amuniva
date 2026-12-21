//go:build integration

package db_test

import (
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestConsoleRetention(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	worker := connect(t, "DB_TEST_WORKER_URL")
	var recent, old int64
	if err := owner.QueryRow(t.Context(), `INSERT INTO amuniva.console_events(action,success) VALUES('LOGIN',false) RETURNING id`).Scan(&recent); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(t.Context(), `INSERT INTO amuniva.console_events(action,success,occurred_at) VALUES('LOGIN',false,now()-interval '366 days') RETURNING id`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	requireSQLState(t, owner, "DELETE FROM amuniva.console_events WHERE id=$1", "AM002", recent)
	requireSQLState(t, owner, "UPDATE amuniva.console_events SET success=false WHERE id=$1", "AM002", recent)
	mustExec(t, worker, "SELECT amuniva.purge_console_data()")
	if !scalar[bool](t, owner, "SELECT EXISTS(SELECT FROM amuniva.console_events WHERE id=$1) AND NOT EXISTS(SELECT FROM amuniva.console_events WHERE id=$2)", recent, old) {
		t.Fatal("incorrect retention window")
	}
}

func TestTicketHistoryPrivileges(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	for _, role := range []string{"RUNTIME", "READONLY", "WORKER"} {
		conn := connect(t, "DB_TEST_"+role+"_URL")
		for _, statement := range []string{
			"UPDATE amuniva.console_ticket_history SET note='changed' WHERE false",
			"DELETE FROM amuniva.console_ticket_history WHERE false",
			"TRUNCATE amuniva.console_ticket_history",
			"DELETE FROM amuniva.console_tickets WHERE false",
		} {
			requireSQLState(t, conn, statement, insufficientPrivilege)
		}
		if role != "WORKER" {
			requireSQLState(t, conn, "SELECT amuniva.purge_tickets()", insufficientPrivilege)
		}
	}
	requireSQLState(t, owner, "TRUNCATE amuniva.console_ticket_history", "AM002")
	// Exercise the triggers independently of the application roles' denied grants.
	user := createTestUser(t, dbgen.New(owner))
	key := scalar[string](t, owner, `INSERT INTO amuniva.console_tickets(subject) VALUES ('Test') RETURNING id::text`)
	mustExec(t, owner, `INSERT INTO amuniva.console_ticket_history(ticket_id,actor_id,action,note)
     VALUES ($1,$2,'TICKET_NOTE','Test')`, key, user.ID)
	requireSQLState(t, owner, "UPDATE amuniva.console_ticket_history SET note='changed' WHERE ticket_id=$1", "AM002", key)
	requireSQLState(t, owner, "DELETE FROM amuniva.console_ticket_history WHERE ticket_id=$1", "AM002", key)
	requireSQLState(t, owner, "DELETE FROM amuniva.console_tickets WHERE id=$1", "AM002", key)
}

func TestPlanGrantHistory(t *testing.T) {
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(owner)
	u := createTestUser(t, q)
	space := createPersonalTestSpace(t, q, u.ID)
	const add = `INSERT INTO amuniva.plan_grants(space_id,version,granted_by,expires_at) VALUES($1,1,$2,now()+interval '1 day')`
	mustExec(t, runtime, add, space, u.ID)
	requireSQLState(t, runtime, add, "23505", space, u.ID)
	requireSQLState(t, runtime, "UPDATE amuniva.plan_grants SET expired=true WHERE space_id=$1", "AM002", space)
	requireSQLState(t, runtime, "UPDATE amuniva.plan_grants SET expires_at=NULL WHERE space_id=$1", insufficientPrivilege, space)
	requireSQLState(t, runtime, "DELETE FROM amuniva.plan_grants WHERE space_id=$1", insufficientPrivilege, space)
	mustExec(t, runtime, "UPDATE amuniva.plan_grants SET revoked_by=$2,revoked_at=statement_timestamp() WHERE space_id=$1", space, u.ID)
	requireSQLState(t, runtime, "UPDATE amuniva.plan_grants SET revoked_by=NULL,revoked_at=NULL WHERE space_id=$1", "AM002", space)
	mustExec(t, runtime, add, space, u.ID)
}
