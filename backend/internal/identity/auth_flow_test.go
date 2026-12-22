package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type observedHasher struct {
	hashes, realVerifications, dummyVerifications int
}

func (h *observedHasher) Hash(context.Context, string) (string, error) {
	h.hashes++
	return "fixture-encoded-hash", nil
}

func (h *observedHasher) Verify(context.Context, string, string) (bool, bool, error) {
	h.realVerifications++
	return false, false, nil
}

func (h *observedHasher) Dummy(context.Context, string) error {
	h.dummyVerifications++
	return nil
}

type observedDB struct {
	pgx.Tx
	t                *testing.T
	statements       []string
	finalized        string
	duplicate        bool
	email, throwaway string
	locale           string
	status           string
	lockedUntil      time.Time
	verifyAccount    bool
	verifyEmail      string
	verifyWait       int32
	verifyLockError  bool
	resetEmail       string
	resetLookupErr   error
}

var fixtureUser = pgtype.UUID{Bytes: [16]byte{1}, Valid: true}

func (db *observedDB) BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error) {
	db.statements = append(db.statements, "begin")
	return db, nil
}

func (db *observedDB) Commit(context.Context) error {
	db.finalized = "commit"
	return nil
}

func (db *observedDB) Rollback(context.Context) error {
	if db.finalized != "" {
		return pgx.ErrTxClosed
	}
	db.finalized = "rollback"
	return nil
}

func (db *observedDB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	db.t.Helper()
	switch {
	case strings.Contains(sql, "-- name: LockBetaRecipient"):
		if args[0] != db.email {
			db.t.Fatal("locked a different recipient")
		}
		db.statements = append(db.statements, "recipient")
	case strings.Contains(sql, "-- name: AcceptBetaInvitation"):
		if args[0] != fixtureUser || args[2] != db.email {
			db.t.Fatal("wrong beta invitation owner or email")
		}
		db.statements = append(db.statements, "beta")
		return pgconn.NewCommandTag("UPDATE 0"), nil
	case strings.Contains(sql, "INSERT INTO amuniva.legal_acceptances"):
		db.statements = append(db.statements, "legal")
	case strings.Contains(sql, "INSERT INTO amuniva.user_credentials"):
		db.statements = append(db.statements, "credential")
	case strings.Contains(sql, "INSERT INTO amuniva.ledger_accounts"):
		db.statements = append(db.statements, "ledger")
	case strings.Contains(sql, "INSERT INTO amuniva.transaction_categories"):
		db.statements = append(db.statements, "categories")
		kinds, names := args[1].([]string), args[2].([]string)
		wantFirst := "Comida"
		if db.locale == "en" {
			wantFirst = "Food"
		}
		if len(kinds) != 14 || len(names) != 14 || names[0] != wantFirst {
			db.t.Fatal("registration did not insert the full localized catalog")
		}
	case strings.Contains(sql, "INSERT INTO amuniva.outbox_events"):
		db.statements = append(db.statements, "outbox")
	default:
		db.t.Fatalf("unexpected statement: %s", sql)
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

type observedRow func(...any) error

func (row observedRow) Scan(dest ...any) error { return row(dest...) }

func (db *observedDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	db.t.Helper()
	return observedRow(func(dest ...any) error {
		switch {
		case strings.Contains(sql, "-- name: LockRegistrationSponsor"):
			db.statements = append(db.statements, "sponsor")
			return pgx.ErrNoRows
		case strings.Contains(sql, "INSERT INTO amuniva.users"):
			db.statements = append(db.statements, "user")
			db.email, db.throwaway = args[0].(string), args[2].(string)
			if args[1] != db.locale {
				db.t.Fatal("unexpected registration locale")
			}
			*dest[0].(*pgtype.UUID) = fixtureUser
			*dest[1].(*string) = db.locale
			*dest[2].(*bool) = db.duplicate
		case strings.Contains(sql, "INSERT INTO amuniva.spaces"):
			db.statements = append(db.statements, "space")
			*dest[0].(*pgtype.UUID) = pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
			*dest[1].(*string) = "PERSONAL"
		case strings.Contains(sql, "INSERT INTO amuniva.space_memberships"):
			db.statements = append(db.statements, "owner")
		case strings.Contains(sql, "INSERT INTO amuniva.auth_events"):
			db.statements = append(db.statements, args[1].(string))
		case strings.Contains(sql, "FROM amuniva.users") && strings.Contains(sql, "email_verified_at IS NULL"):
			byEmail := strings.Contains(sql, "email = $1")
			if byEmail {
				db.statements = append(db.statements, "lock-unverified")
				db.verifyEmail = args[0].(string)
			} else {
				db.statements = append(db.statements, "lock-unverified-id")
			}
			if db.verifyLockError {
				return &pgconn.PgError{Code: "55P03"}
			}
			if !db.verifyAccount {
				return pgx.ErrNoRows
			}
			*dest[0].(*pgtype.UUID) = fixtureUser
		case strings.Contains(sql, "-- name: LockActiveResetAccountByEmail"):
			db.statements = append(db.statements, "lock-reset-account")
			db.resetEmail = args[0].(string)
			if db.resetLookupErr != nil {
				return db.resetLookupErr
			}
			*dest[0].(*pgtype.UUID) = fixtureUser
		case strings.Contains(sql, "-- name: PasswordResetRequestState"):
			db.statements = append(db.statements, "reset-state")
			*dest[0].(*int32) = 0
			*dest[1].(*bool) = false
		case strings.Contains(sql, "-- name: EmailVerificationWait"):
			db.statements = append(db.statements, "verification-state")
			*dest[0].(*int32) = db.verifyWait
		case strings.Contains(sql, "FOR NO KEY UPDATE") && strings.Contains(sql, "FROM amuniva.users"):
			db.statements = append(db.statements, "account")
			if db.status == "" {
				return pgx.ErrNoRows
			}
			*dest[0].(*pgtype.UUID) = fixtureUser
			*dest[1].(*string) = db.status
		case strings.Contains(sql, "FROM amuniva.auth_login_throttles"):
			db.statements = append(db.statements, "throttle")
			*dest[2].(*pgtype.Timestamptz) = pgtype.Timestamptz{Time: db.lockedUntil, Valid: true}
		default:
			db.t.Fatalf("unexpected statement: %s", sql)
		}
		return nil
	})
}

func TestRegistrationWorkAndResponseFloor(t *testing.T) {
	const floor = 250 * time.Millisecond
	const workTime = 70 * time.Millisecond
	now := time.Unix(1000, 0)
	var throwaway string
	for _, tc := range []struct {
		name, finalize, locale string
		duplicate, private     bool
	}{
		{"new", "commit", "es", false, false},
		{"duplicate", "rollback", "es", true, false},
		{"new-English", "commit", "en", false, false},
		{"duplicate-English", "rollback", "en", true, false},
		{"missing-proof", "rollback", "es", false, true},
		{"duplicate-missing-proof", "rollback", "es", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &observedDB{t: t, duplicate: tc.duplicate, locale: tc.locale}
			hasher := &observedHasher{}
			service := New(db, floor)
			service.passwords = hasher
			ticks := []time.Time{now, now.Add(workTime)}
			service.now = func() time.Time {
				tick := ticks[0]
				ticks = ticks[1:]
				return tick
			}
			var waited time.Duration
			service.wait = func(ctx context.Context, delay time.Duration) error {
				if db.finalized != tc.finalize {
					t.Fatalf("waiting before %s", tc.finalize)
				}
				waited += delay
				return ctx.Err()
			}
			if err := service.Register(t.Context(), "User@example.test", "fixture-long-password", LegalVersion, RegistrationAccess{Open: !tc.private, Locale: tc.locale}); err != nil {
				t.Fatal(err)
			}
			want := []string{"begin", "user", "credential", "legal", "space", "owner", "ledger", "categories", "REGISTRATION_SUCCEEDED", "outbox"}
			if tc.private {
				want = append(want, "sponsor")
			}
			want = append(want, "recipient", "beta")
			if !slices.Equal(db.statements, want) || db.finalized != tc.finalize {
				t.Fatalf("provisioning: %v, finalized: %s", db.statements, db.finalized)
			}
			if waited != floor-workTime || hasher.hashes != 1 {
				t.Fatalf("waited %s; password hashes: %d", waited, hasher.hashes)
			}
			if db.email != "user@example.test" || !strings.HasSuffix(db.throwaway, "@registration.invalid") ||
				db.throwaway == throwaway {
				t.Fatal("registration did not provide a fresh throwaway identity")
			}
			throwaway = db.throwaway
		})
	}
}

func TestRegistrationRejectsUnsupportedLocale(t *testing.T) {
	service := New(nil, 0)
	err := service.Register(t.Context(), "user@example.test", "fixture-long-password", LegalVersion, RegistrationAccess{Open: true, Locale: "fr"})
	var validation *ValidationError
	if !errors.As(err, &validation) || !slices.Equal(validation.Fields, []string{"locale"}) {
		t.Fatalf("unexpected locale error: %v", err)
	}
}

func TestRegistrationWaitHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := waitDuration(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatal("registration floor did not respect cancellation")
	}
}

func TestIneligibleLoginsRunExactlyOneDummyVerification(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, tc := range []struct {
		name, status string
		lockedUntil  time.Time
	}{
		{name: "unknown"},
		{name: "locked", status: "ACTIVE", lockedUntil: now.Add(time.Minute)},
		{name: "suspended", status: "SUSPENDED"},
		{name: "closed", status: "CLOSED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &observedDB{t: t, status: tc.status, lockedUntil: tc.lockedUntil}
			hasher := &observedHasher{}
			service := New(db, 0)
			service.passwords = hasher
			service.now = func() time.Time { return now }
			session, err := service.Login(t.Context(), "user@example.test", "fixture-long-password")
			if !errors.Is(err, ErrInvalidCredentials) || session != (Session{}) {
				t.Fatal("ineligible account did not get the generic rejection")
			}
			if hasher.dummyVerifications != 1 || hasher.realVerifications != 0 || hasher.hashes != 0 {
				t.Fatalf("expected exactly one dummy verification, got %+v", *hasher)
			}
		})
	}
}
