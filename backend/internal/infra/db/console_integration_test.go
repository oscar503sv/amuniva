//go:build integration

package db_test

import "testing"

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
