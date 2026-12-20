//go:build integration

package main

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func assertLifecycleAudit(t *testing.T, f budgetFixture, household, resource, action, actor, counterparty, related string) {
	t.Helper()
	var count int
	err := f.owner.QueryRow(t.Context(), `
		SELECT count(*) FROM amuniva.audit_events
		WHERE space_id = $1 AND resource_id = $2 AND action = $3 AND actor_user_id = $4
		  AND coalesce(counterparty_user_id::text, '') = $5 AND coalesce(related_resource_id::text, '') = $6
	`, household, resource, action, actor, counterparty, related).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("audit %s count = %d, error = %v", action, count, err)
	}
}

func assertOrdinaryHouseholdReversalBlocked(t *testing.T, f budgetFixture, lookup, resource string) {
	t.Helper()
	var entryID int64
	if err := f.owner.QueryRow(t.Context(), lookup, resource).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	_, err := f.owner.Exec(t.Context(), `
		SELECT reversal.id FROM amuniva.journal_entries AS original
		CROSS JOIN LATERAL amuniva.reverse_journal_entry(
			original.space_id, original.public_id, original.created_by_user_id, original.effective_date
		) AS reversal WHERE original.id = $1`, entryID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "AM131" {
		t.Fatalf("ordinary reversal of a protected entry returned %v", err)
	}
}
