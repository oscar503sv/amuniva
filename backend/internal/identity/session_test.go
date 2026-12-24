package identity

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestMalformedSessionsAvoidDatabase(t *testing.T) {
	service := New(nil, 0)
	for name, raw := range map[string]string{
		"empty":         "",
		"short":         strings.Repeat("A", 42),
		"padding":       strings.Repeat("A", 43) + "=",
		"alphabet":      strings.Repeat("A", 42) + "+",
		"newline":       strings.Repeat("A", 42) + "\n",
		"trailing bits": strings.Repeat("A", 42) + "B",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := service.ValidateSession(t.Context(), raw); !errors.Is(err, ErrUnauthenticated) {
				t.Fatal("malformed token was accepted")
			}
		})
	}
}

type sessionTestDB struct {
	*observedDB
	lookup, refresh int
	due, lost       bool
	updated         int
}

var sessionTestExpiry = time.Date(2028, 1, 2, 3, 4, 5, 0, time.UTC)

func (db *sessionTestDB) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	db.lookup++
	db.t.Helper()
	want := sha256.Sum256(make([]byte, 32))
	if !slices.Equal(args[0].([]byte), want[:]) || args[1] != "USER" {
		db.t.Fatal("unexpected session lookup arguments")
	}
	return observedRow(func(dest ...any) error {
		if db.lost && db.lookup > 1 {
			return pgx.ErrNoRows
		}
		*dest[0].(*int64) = 42
		*dest[1].(*pgtype.UUID) = fixtureUser
		*dest[2].(*pgtype.Timestamptz) = pgtype.Timestamptz{Time: sessionTestExpiry, Valid: true}
		*dest[3].(*string) = "en"
		*dest[4].(*bool) = db.due && db.lookup == 1
		return nil
	})
}

func (db *sessionTestDB) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	db.refresh++
	db.t.Helper()
	if args[0] != int64(42) {
		db.t.Fatal("unexpected refreshed session")
	}
	if db.updated == 0 {
		return pgconn.NewCommandTag("UPDATE 0"), nil
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func TestSessionValidationRefresh(t *testing.T) {
	for _, tc := range []struct {
		name                string
		due, lost           bool
		rows, reads, writes int
	}{
		{"fresh", false, false, 0, 1, 0},
		{"stale", true, false, 1, 1, 1},
		{"already refreshed", true, false, 0, 2, 1},
		{"revoked before refresh", true, true, 0, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &sessionTestDB{observedDB: &observedDB{t: t}, due: tc.due, lost: tc.lost, updated: tc.rows}
			actor, err := New(db, 0).ValidateSession(t.Context(), base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
			if db.lookup != tc.reads || db.refresh != tc.writes {
				t.Fatalf("got %d lookups and %d updates", db.lookup, db.refresh)
			}
			if tc.lost {
				if !errors.Is(err, ErrUnauthenticated) {
					t.Fatalf("got %v, want unauthenticated", err)
				}
				return
			}
			if err != nil || actor.UserID() != fixtureUser.String() || actor.SessionID() != 42 || actor.PreferredLocale() != "en" || !actor.ExpiresAt().Equal(sessionTestExpiry) {
				t.Fatalf("invalid principal: %v", err)
			}
		})
	}
}
