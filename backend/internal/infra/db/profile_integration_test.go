//go:build integration

package db_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestProfileQueriesRejectSuspendedUser(t *testing.T) {
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	q := dbgen.New(runtime)
	user := createTestUser(t, q)
	mustExec(t, owner, `UPDATE amuniva.users
		SET status = 'SUSPENDED', display_name = 'Original',
		    updated_at = created_at - interval '1 second'
		WHERE id = $1`, user.ID)
	const snapshot = "SELECT to_jsonb(u)::text FROM amuniva.users u WHERE id = $1"
	before := scalar[string](t, owner, snapshot, user.ID)

	if _, err := q.GetUserProfile(t.Context(), user.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("GetUserProfile error = %T, want pgx.ErrNoRows", err)
	}
	_, err := q.UpdateUserProfile(t.Context(), dbgen.UpdateUserProfileParams{
		UserID: user.ID, SetDisplayName: true,
		DisplayName:     pgtype.Text{String: "Changed", Valid: true},
		PreferredLocale: pgtype.Text{String: "en", Valid: true},
		TimeZone:        pgtype.Text{String: "Pacific/Chatham", Valid: true},
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("UpdateUserProfile error = %T, want pgx.ErrNoRows", err)
	}
	if after := scalar[string](t, owner, snapshot, user.ID); after != before {
		t.Error("UpdateUserProfile changed the suspended user's row")
	}
}
