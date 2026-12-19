package identity

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRequestVerificationByEmailModesAndFloor(t *testing.T) {
	const floor = 250 * time.Millisecond
	const work = 70 * time.Millisecond
	start := time.Unix(2000, 0)
	for _, tc := range []struct {
		name      string
		account   bool
		recent    int32
		cooling   bool
		lockError bool
		rollback  bool
		want      []string
		emailArg  string
	}{
		{
			name: "unknown or ineligible", emailArg: "user@example.test",
			want: []string{"begin", "lock-unverified"},
		},
		{
			name: "eligible enqueues", account: true, emailArg: "user@example.test",
			want: []string{"begin", "lock-unverified", "verification-state", "outbox", "EMAIL_VERIFICATION_REQUESTED"},
		},
		{
			name: "cooldown skips enqueue", account: true, cooling: true, emailArg: "user@example.test",
			want: []string{"begin", "lock-unverified", "verification-state"},
		},
		{
			name: "hourly cap skips enqueue", account: true, recent: 3, emailArg: "user@example.test",
			want: []string{"begin", "lock-unverified", "verification-state"},
		},
		{
			name: "lock unavailable is ineligible", lockError: true, emailArg: "user@example.test",
			want: []string{"begin", "lock-unverified"}, rollback: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &observedDB{t: t, verifyAccount: tc.account, verifyRecent: tc.recent, verifyCooling: tc.cooling, verifyLockError: tc.lockError}
			service := New(db, floor)
			now := start
			calls := 0
			service.now = func() time.Time {
				if calls == 0 {
					calls++
					return now
				}
				return now.Add(work)
			}
			var waited time.Duration
			service.wait = func(ctx context.Context, delay time.Duration) error {
				waited += delay
				return ctx.Err()
			}
			if err := service.RequestVerificationByEmail(t.Context(), " User@Example.TEST "); err != nil {
				t.Fatal(err)
			}
			finalized := "commit"
			if tc.rollback {
				finalized = "rollback"
			}
			if !slices.Equal(db.statements, tc.want) || db.finalized != finalized {
				t.Fatalf("statements: %v, finalized: %s", db.statements, db.finalized)
			}
			if db.verifyEmail != tc.emailArg {
				t.Fatalf("normalized email = %q", db.verifyEmail)
			}
			if waited != floor-work {
				t.Fatalf("waited %s, want %s", waited, floor-work)
			}
		})
	}
}

func TestRequestVerificationByEmailRejectsMalformedEmail(t *testing.T) {
	db := &observedDB{t: t}
	service := New(db, time.Second)
	service.now = func() time.Time { return time.Unix(2000, 0) }
	service.wait = func(context.Context, time.Duration) error { t.Fatal("invalid email waited"); return nil }
	err := service.RequestVerificationByEmail(t.Context(), "not-an-email")
	var validation *ValidationError
	if !errors.As(err, &validation) || !slices.Equal(validation.Fields, []string{"email"}) ||
		len(db.statements) != 0 {
		t.Fatalf("unexpected validation result: %v, statements %v", err, db.statements)
	}
}

func TestRequestPasswordResetModesAndFloor(t *testing.T) {
	const floor = 250 * time.Millisecond
	const work = 70 * time.Millisecond
	start := time.Unix(2000, 0)
	repositoryErr := errors.New("reset account lookup failed")
	for _, tc := range []struct {
		name       string
		lookupErr  error
		wantErr    error
		statements []string
		finalized  string
	}{
		{
			name: "eligible", finalized: "commit",
			statements: []string{"begin", "lock-reset-account", "reset-state", "outbox", "PASSWORD_RESET_REQUESTED"},
		},
		{
			name: "ineligible", lookupErr: pgx.ErrNoRows, finalized: "commit",
			statements: []string{"begin", "lock-reset-account"},
		},
		{
			name: "lock unavailable", lookupErr: &pgconn.PgError{Code: "55P03"}, finalized: "rollback",
			statements: []string{"begin", "lock-reset-account"},
		},
		{
			name: "repository error", lookupErr: repositoryErr, wantErr: repositoryErr, finalized: "rollback",
			statements: []string{"begin", "lock-reset-account"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &observedDB{t: t, resetLookupErr: tc.lookupErr}
			service := New(db, floor)
			service.now = func() time.Time {
				if len(db.statements) == 0 {
					return start
				}
				return start.Add(work)
			}
			var waits []time.Duration
			service.wait = func(ctx context.Context, delay time.Duration) error {
				waits = append(waits, delay)
				return ctx.Err()
			}

			err := service.RequestPasswordReset(t.Context(), " User@Example.TEST ")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("request error = %v, want %v", err, tc.wantErr)
			}
			if db.resetEmail != "user@example.test" {
				t.Fatalf("normalized email = %q", db.resetEmail)
			}
			if !slices.Equal(db.statements, tc.statements) || db.finalized != tc.finalized {
				t.Fatalf("statements: %v, finalized: %s", db.statements, db.finalized)
			}
			if !slices.Equal(waits, []time.Duration{floor - work}) {
				t.Fatalf("waits = %v, want one wait of %s", waits, floor-work)
			}
		})
	}
}

func TestRequestPasswordResetRejectsMalformedEmail(t *testing.T) {
	db := &observedDB{t: t}
	service := New(db, time.Second)
	service.wait = func(context.Context, time.Duration) error { t.Fatal("invalid email waited"); return nil }

	err := service.RequestPasswordReset(t.Context(), "not-an-email")
	var validation *ValidationError
	if !errors.As(err, &validation) || !slices.Equal(validation.Fields, []string{"email"}) ||
		len(db.statements) != 0 {
		t.Fatalf("unexpected validation result: %v, statements %v", err, db.statements)
	}
}
