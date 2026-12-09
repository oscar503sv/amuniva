//go:build integration

package db_test

import (
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

const insertAuditEvent = `INSERT INTO amuniva.audit_events
	(actor_user_id, action, resource_type, resource_id, request_id)
	VALUES ($1, $2, $3, $4, $5)`

func TestAuditEventsAppendOnlyAndConstraints(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	worker := connect(t, "DB_TEST_WORKER_URL")
	user := createTestUser(t, dbgen.New(runtime))

	id := scalar[int64](t, runtime, insertAuditEvent+" RETURNING id",
		user.ID, "PROFILE_DISPLAY_NAME_CHANGED", "USER", user.ID, "audit_test_1")
	// Un actor de sistema (NULL) y un request_id ausente son válidos.
	if _, err := runtime.Exec(t.Context(), insertAuditEvent,
		nil, "PROFILE_LOCALE_CHANGED", "USER", user.ID, nil); err != nil {
		t.Fatalf("evento de sistema: %v", err)
	}

	for _, change := range []string{
		"UPDATE amuniva.audit_events SET action = 'PROFILE_LOCALE_CHANGED' WHERE id = $1",
		"DELETE FROM amuniva.audit_events WHERE id = $1",
	} {
		requireRollbackSQLState(t, runtime, change, insufficientPrivilege, id)
		requireRollbackSQLState(t, owner, change, "AM002", id)
	}
	for _, table := range []string{"audit_events", "auth_events", "space_membership_events"} {
		requireRollbackSQLState(t, owner, "TRUNCATE amuniva."+table, "AM002")
	}

	requireSQLState(t, worker, "SELECT 1 FROM amuniva.audit_events WHERE false", insufficientPrivilege)
	requireRollbackSQLState(t, worker, insertAuditEvent, insufficientPrivilege,
		user.ID, "PROFILE_LOCALE_CHANGED", "USER", user.ID, "audit_test_1")

	for _, invalid := range []struct {
		name string
		sql  string
		args []any
	}{
		{"acción desconocida", insertAuditEvent, []any{user.ID, "UNKNOWN", "USER", user.ID, nil}},
		{"recurso desconocido", insertAuditEvent, []any{user.ID, "PROFILE_LOCALE_CHANGED", "SPACE", user.ID, nil}},
		{"request_id con espacio", insertAuditEvent, []any{user.ID, "PROFILE_LOCALE_CHANGED", "USER", user.ID, "bad id"}},
		{"request_id con guion inicial", insertAuditEvent, []any{user.ID, "PROFILE_LOCALE_CHANGED", "USER", user.ID, "-leading"}},
		{"request_id demasiado largo", insertAuditEvent, []any{user.ID, "PROFILE_LOCALE_CHANGED", "USER", user.ID, strings.Repeat("x", 65)}},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			requireSQLState(t, runtime, invalid.sql, checkViolation, invalid.args...)
		})
	}
}
