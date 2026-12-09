//go:build integration

package db_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

func TestSessionValidationConditions(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	service := identity.New(conn, 0)
	for _, tc := range []struct {
		name, kind, status string
		idle, absolute     time.Duration
		revoke             bool
	}{
		{"idle expired", "USER", "ACTIVE", -time.Minute, time.Hour, false},
		{"absolute expired", "USER", "ACTIVE", -time.Hour, -time.Minute, false},
		{"revoked", "USER", "ACTIVE", time.Hour, 2 * time.Hour, true},
		{"suspended", "USER", "SUSPENDED", time.Hour, 2 * time.Hour, false},
		{"closed", "USER", "CLOSED", time.Hour, 2 * time.Hour, false},
		{"console", "CONSOLE", "ACTIVE", time.Hour, 2 * time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := createTestUser(t, q)
			token, id := insertSession(t, q, user.ID, tc.kind, tc.idle, tc.absolute)
			mustExec(t, conn, "UPDATE amuniva.users SET status = $1 WHERE id = $2", tc.status, user.ID)
			if tc.revoke {
				mustExec(t, conn, "UPDATE amuniva.user_sessions SET revoked_at = now() WHERE id = $1", id)
			}
			if _, err := service.ValidateSession(t.Context(), token); !errors.Is(err, identity.ErrUnauthenticated) {
				t.Fatalf("session passed validation: %v", err)
			}
		})
	}
}

func insertSession(t *testing.T, q *dbgen.Queries, user pgtype.UUID, kind string, idle, absolute time.Duration) (string, int64) {
	t.Helper()
	var token [32]byte
	rand.Read(token[:])
	hash := sha256.Sum256(token[:])
	now := time.Now()
	session, err := q.CreateSession(t.Context(), dbgen.CreateSessionParams{
		UserID: user, Kind: kind, TokenHash: hash[:],
		IdleExpiresAt:     pgtype.Timestamptz{Time: now.Add(idle), Valid: true},
		AbsoluteExpiresAt: pgtype.Timestamptz{Time: now.Add(absolute), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(token[:]), session.ID
}

func TestSessionSlidingIdleAndConcurrentThrottle(t *testing.T) {
	pool := authPool(t)
	q := dbgen.New(pool)
	service := identity.New(pool, 0)
	user := createTestUser(t, q)
	for _, tc := range []struct {
		name     string
		absolute time.Duration
		capped   bool
	}{
		{"normal", 48 * time.Hour, false},
		{"capped", 2 * time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token, id := insertSession(t, q, user.ID, "USER", time.Hour, tc.absolute)
			assertValidSession(t, service, token, id, user.ID)
			if !scalar[bool](t, pool, "SELECT created_at = last_seen_at FROM amuniva.user_sessions WHERE id = $1", id) {
				t.Fatal("a fresh session was updated")
			}
			mustExec(t, pool, "UPDATE amuniva.user_sessions SET last_seen_at = now() - interval '6 minutes' WHERE id = $1", id)
			assertValidSession(t, service, token, id, user.ID)
			if !scalar[bool](t, pool, `SELECT last_seen_at > created_at
				AND idle_expires_at = least(last_seen_at + interval '24 hours', absolute_expires_at)
				AND (idle_expires_at = absolute_expires_at) = $2
				FROM amuniva.user_sessions WHERE id = $1`, id, tc.capped) {
				t.Fatal("unexpected refreshed idle expiry")
			}
			mustExec(t, pool, "UPDATE amuniva.user_sessions SET last_seen_at = now() - interval '6 minutes' WHERE id = $1", id)
			results := make(chan int64, 4)
			for _, err := range runAuthAttempts(cap(results), func() error {
				n, err := q.RefreshUserSession(t.Context(), id)
				results <- n
				return err
			}) {
				if err != nil {
					t.Fatal(err)
				}
			}
			close(results)
			var writes int64
			for n := range results {
				writes += n
			}
			if writes != 1 {
				t.Fatalf("concurrent refreshes wrote %d times", writes)
			}
		})
	}
}

func assertValidSession(t *testing.T, service *identity.Service, token string, id int64, user pgtype.UUID) identity.Principal {
	t.Helper()
	actor, err := service.ValidateSession(t.Context(), token)
	if err != nil || actor.SessionID() != id || actor.UserID() != user.String() {
		t.Fatalf("session validation failed: %v", err)
	}
	return actor
}

func TestSessionBulkRevocationIsScopedAndFinal(t *testing.T) {
	conn := connect(t, "DB_TEST_RUNTIME_URL")
	q := dbgen.New(conn)
	service := identity.New(conn, 0)
	user, other := createTestUser(t, q), createTestUser(t, q)
	current, currentID := insertSession(t, q, user.ID, "USER", time.Hour, 2*time.Hour)
	second, secondID := insertSession(t, q, user.ID, "USER", time.Hour, 2*time.Hour)
	_, consoleID := insertSession(t, q, user.ID, "CONSOLE", time.Hour, 2*time.Hour)
	unrelated, unrelatedID := insertSession(t, q, other.ID, "USER", time.Hour, 2*time.Hour)
	actor := assertValidSession(t, service, current, currentID, user.ID)
	stale := assertValidSession(t, service, second, secondID, user.ID)
	if err := service.Logout(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	if err := service.LogoutAll(t.Context(), stale); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatalf("a concurrently revoked principal could revoke other sessions: %v", err)
	}
	assertValidSession(t, service, current, currentID, user.ID)
	if err := service.LogoutAll(t.Context(), actor); err != nil {
		t.Fatal(err)
	}
	assertValidSession(t, service, unrelated, unrelatedID, other.ID)
	for _, id := range []int64{currentID, secondID, consoleID} {
		if !scalar[bool](t, conn, "SELECT revoked_at IS NOT NULL FROM amuniva.user_sessions WHERE id = $1", id) {
			t.Fatal("bulk revocation missed a session")
		}
		requireRollbackSQLState(t, conn, "UPDATE amuniva.user_sessions SET revoked_at = NULL WHERE id = $1", finalizedTimestamp, id)
	}
	for _, event := range []string{"LOGOUT", "SESSION_REVOKED"} {
		if scalar[int64](t, conn, "SELECT count(*) FROM amuniva.auth_events WHERE user_id = $1 AND event_type = $2", user.ID, event) != 1 {
			t.Fatalf("unexpected number of %s events", event)
		}
	}
}
