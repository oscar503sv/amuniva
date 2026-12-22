//go:build integration

package db_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"golang.org/x/crypto/argon2"
)

const authFixture = "fixture-long-passphrase"

func authPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), os.Getenv("DB_TEST_RUNTIME_URL"))
	if err != nil {
		t.Fatalf("could not open test pool: %T", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func authEmail() string {
	var random [8]byte
	rand.Read(random[:])
	return fmt.Sprintf("auth-%x@example.test", random)
}

func runAuthAttempts(count int, attempt func() error) []error {
	start := make(chan struct{})
	result := make(chan error, count)
	for range count {
		go func() {
			<-start
			result <- attempt()
		}()
	}
	close(start)
	errs := make([]error, count)
	for i := range errs {
		errs[i] = <-result
	}
	return errs
}

func TestRegistrationAtomicAndConcurrent(t *testing.T) {
	pool := authPool(t)
	service := identity.New(pool, 250*time.Millisecond)
	email := authEmail()
	for _, err := range runAuthAttempts(4, func() error {
		return service.Register(t.Context(), " "+strings.ToUpper(email)+" ", authFixture, identity.LegalVersion, identity.RegistrationAccess{Open: true})
	}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	secondEmail := authEmail()
	if err := service.Register(t.Context(), secondEmail, authFixture, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	var firstSpace pgtype.UUID
	var firstAccountIDs []int64
	var firstCategories []dbgen.ListTransactionCategoriesBySpaceRow
	for _, registeredEmail := range []string{email, secondEmail} {
		if got := scalar[int64](t, pool, "SELECT count(*) FROM amuniva.users WHERE email = $1", registeredEmail); got != 1 {
			t.Fatalf("expected exactly one user, got %d", got)
		}
		owner := scalar[pgtype.UUID](t, pool, "SELECT id FROM amuniva.users WHERE email = $1", registeredEmail)
		if got := scalar[int64](t, pool, `SELECT count(*) FROM amuniva.spaces
			WHERE personal_owner_user_id = $1 AND kind = 'PERSONAL'`, owner); got != 1 {
			t.Fatalf("expected exactly one owned PERSONAL space, got %d", got)
		}
		space := scalar[pgtype.UUID](t, pool, `SELECT id FROM amuniva.spaces
			WHERE personal_owner_user_id = $1 AND kind = 'PERSONAL'`, owner)
		if got := scalar[int64](t, pool, `SELECT count(*) FROM amuniva.space_memberships
			WHERE space_id = $1 AND user_id = $2 AND space_kind = 'PERSONAL' AND role = 'OWNER' AND status = 'ACTIVE'`, space, owner); got != 1 {
			t.Fatalf("expected exactly one active OWNER membership, got %d", got)
		}
		q := dbgen.New(pool)
		ids := assertDefaultSystemAccounts(t, q, space, "USD")
		categories, err := q.ListTransactionCategoriesBySpace(t.Context(), dbgen.ListTransactionCategoriesBySpaceParams{SpaceID: space})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"Comida", "Supermercado", "Transporte", "Vivienda", "Servicios", "Salud", "Educación",
			"Entretenimiento", "Ropa", "Otros gastos", "Salario", "Negocio", "Regalos", "Otros ingresos"}
		if len(categories) != len(want) {
			t.Fatalf("expected %d categories, got %d", len(want), len(categories))
		}
		for i, category := range categories {
			if category.Name != want[i] || !category.Active || !category.PublicID.Valid {
				t.Fatalf("unexpected category: %+v", category)
			}
		}
		if registeredEmail == email {
			firstSpace, firstAccountIDs, firstCategories = space, ids, categories
		}
	}
	if err := service.Register(t.Context(), email, "another-fixture-passphrase", identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	if ids := assertDefaultSystemAccounts(t, dbgen.New(pool), firstSpace, "USD"); !slices.Equal(ids, firstAccountIDs) {
		t.Fatal("duplicate registration replaced existing ledger accounts")
	}
	categories, err := dbgen.New(pool).ListTransactionCategoriesBySpace(t.Context(), dbgen.ListTransactionCategoriesBySpaceParams{SpaceID: firstSpace})
	if err != nil || !slices.Equal(categories, firstCategories) {
		t.Fatalf("duplicate registration changed categories: %v", err)
	}
	if got := scalar[int64](t, pool, `SELECT count(*)
		FROM amuniva.users u
		JOIN amuniva.legal_acceptances a ON a.user_id = u.id AND a.source='registration' AND a.recorded_at IS NOT NULL
  JOIN amuniva.user_credentials c ON c.user_id = u.id
		JOIN amuniva.spaces s ON s.personal_owner_user_id = u.id AND s.kind = 'PERSONAL'
		JOIN amuniva.space_memberships m ON m.space_id = s.id AND m.user_id = u.id AND m.role = 'OWNER' AND m.status = 'ACTIVE'
		JOIN amuniva.auth_events e ON e.user_id = u.id AND e.event_type = 'REGISTRATION_SUCCEEDED'
		WHERE u.email = $1 AND u.email_verified_at IS NULL AND c.password_hash LIKE '$argon2id$%'`, email); got != 1 {
		t.Fatalf("expected exactly one complete registration, got %d", got)
	}
	if scalar[bool](t, pool, "SELECT EXISTS (SELECT 1 FROM amuniva.users WHERE email LIKE '%@registration.invalid')") {
		t.Fatal("a duplicate registration persisted a throwaway identity")
	}
	if _, err := service.Login(t.Context(), email, authFixture); err != nil {
		t.Fatalf("duplicate registration changed the password: %v", err)
	}

	failure := &failMembershipDB{Pool: pool}
	rejectedEmail := authEmail()
	if err := identity.New(failure, 250*time.Millisecond).Register(t.Context(), rejectedEmail, authFixture, identity.LegalVersion, identity.RegistrationAccess{Open: true}); sqlState(err) != "23514" {
		t.Fatalf("expected a PostgreSQL membership constraint failure, got %v", err)
	}
	if !failure.userID.Valid || scalar[int64](t, pool, `SELECT
		(SELECT count(*) FROM amuniva.users WHERE email = $1) +
		(SELECT count(*) FROM amuniva.legal_acceptances WHERE user_id = $2) +
  (SELECT count(*) FROM amuniva.user_credentials WHERE user_id = $2) +
		(SELECT count(*) FROM amuniva.spaces WHERE personal_owner_user_id = $2) +
		(SELECT count(*) FROM amuniva.space_memberships WHERE user_id = $2) +
		(SELECT count(*) FROM amuniva.auth_events WHERE user_id = $2)`, rejectedEmail, failure.userID) != 0 {
		t.Fatal("registration did not roll back")
	}
}

type failMembershipDB struct {
	*pgxpool.Pool
	userID pgtype.UUID
}

func (d *failMembershipDB) BeginTx(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
	tx, err := d.Pool.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return failMembershipTx{Tx: tx, db: d}, nil
}

type failMembershipTx struct {
	pgx.Tx
	db *failMembershipDB
}

func (t failMembershipTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	// Force PostgreSQL to reject the final membership INSERT after the user,
	// credential and space have been written in this real transaction.
	if strings.Contains(sql, "INSERT INTO amuniva.space_memberships") {
		t.db.userID = args[2].(pgtype.UUID)
		args[3] = "INVALID"
	}
	return t.Tx.QueryRow(ctx, sql, args...)
}

func TestLoginSessionThrottleAndEvents(t *testing.T) {
	pool := authPool(t)
	service := identity.New(pool, 250*time.Millisecond)
	email := authEmail()
	if err := service.Register(t.Context(), email, authFixture, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	id := scalar[pgtype.UUID](t, pool, "SELECT id FROM amuniva.users WHERE email = $1", email)
	for _, err := range runAuthAttempts(5, func() error {
		_, err := service.Login(t.Context(), email, "fixture-wrong-passphrase")
		return err
	}) {
		if !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatalf("concurrent invalid attempt returned %v", err)
		}
	}
	if !scalar[bool](t, pool, `SELECT failed_attempts = 0 AND lock_level = 1
		AND locked_until > clock_timestamp() AND locked_until <= clock_timestamp() + interval '1 min'
		FROM amuniva.auth_login_throttles WHERE user_id = $1`, id) {
		t.Fatal("five concurrent failures did not activate the first lock")
	}
	if _, err := service.Login(t.Context(), email, authFixture); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatalf("locked login returned %v", err)
	}
	if got := scalar[int64](t, pool, "SELECT count(*) FROM amuniva.user_sessions WHERE user_id = $1", id); got != 0 {
		t.Fatalf("invalid logins issued %d sessions", got)
	}
	mustExec(t, pool, "UPDATE amuniva.auth_login_throttles SET locked_until = now() - interval '1 second' WHERE user_id = $1", id)

	// Store a supported legacy parameter set and verify that the successful
	// login rehashes it with a fresh salt.
	encoding := base64.RawStdEncoding
	var salt [16]byte
	rand.Read(salt[:])
	legacyKey := argon2.IDKey([]byte(authFixture), salt[:], 2, 4096, 1, 32)
	legacy := fmt.Sprintf("$argon2id$v=19$m=4096,t=2,p=1$%s$%s", encoding.EncodeToString(salt[:]), encoding.EncodeToString(legacyKey))
	mustExec(t, pool, "UPDATE amuniva.user_credentials SET password_hash = $1 WHERE user_id = $2", legacy, id)
	session, err := service.Login(t.Context(), email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	token, err := base64.RawURLEncoding.DecodeString(session.Token)
	if err != nil || len(token) != 32 {
		t.Fatal("session token is not a 32-byte base64url value")
	}
	digest := sha256.Sum256(token)
	if !scalar[bool](t, pool, `SELECT token_hash = $2 AND token_hash <> $3 AND kind = 'USER'
		AND absolute_expires_at = $4 AND absolute_expires_at - idle_expires_at = interval '13 days'
		AND idle_expires_at - created_at BETWEEN interval '23 hours 59 minutes' AND interval '24 hours 1 minute'
		FROM amuniva.user_sessions WHERE user_id = $1`, id, digest[:], token, session.ExpiresAt) {
		t.Fatal("incorrect session digest or expiries")
	}
	if !scalar[bool](t, pool, `SELECT password_hash LIKE '$argon2id$v=19$m=47104,t=1,p=1$%' AND password_hash <> $2
		FROM amuniva.user_credentials WHERE user_id = $1`, id, legacy) {
		t.Fatal("successful login did not rehash")
	}
	if !scalar[bool](t, pool, `SELECT failed_attempts = 0 AND lock_level = 0 AND locked_until IS NULL
		FROM amuniva.auth_login_throttles WHERE user_id = $1`, id) {
		t.Fatal("successful login did not reset the throttle")
	}

	for _, status := range []string{"SUSPENDED", "CLOSED"} {
		mustExec(t, pool, "UPDATE amuniva.users SET status = $1 WHERE id = $2", status, id)
		if _, err := service.Login(t.Context(), email, authFixture); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatalf("%s login returned %v", status, err)
		}
	}

	const anonymousFailures = "SELECT count(*) FROM amuniva.auth_events WHERE user_id IS NULL AND event_type = 'LOGIN_FAILED'"
	before := scalar[int64](t, pool, anonymousFailures)
	if _, err := service.Login(t.Context(), authEmail(), authFixture); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatalf("unknown email login returned %v", err)
	}
	if scalar[int64](t, pool, anonymousFailures) != before+1 ||
		scalar[int64](t, pool, "SELECT count(*) FROM amuniva.auth_events WHERE user_id = $1 AND event_type = 'LOGIN_FAILED'", id) != 8 ||
		scalar[int64](t, pool, "SELECT count(*) FROM amuniva.auth_events WHERE user_id = $1 AND event_type = 'LOGIN_SUCCEEDED'", id) != 1 ||
		scalar[int64](t, pool, "SELECT count(*) FROM amuniva.user_sessions WHERE user_id = $1", id) != 1 {
		t.Fatal("unexpected login audit events or session count")
	}
}

func TestAuthThrottlePrivileges(t *testing.T) {
	migrator := connect(t, "DB_TEST_MIGRATE_URL")
	if !scalar[bool](t, migrator, `SELECT relowner = 'amuniva_owner'::regrole
		FROM pg_class WHERE oid = 'amuniva.auth_login_throttles'::regclass`) {
		t.Fatal("incorrect throttle table owner")
	}
	runtime := connect(t, "DB_TEST_RUNTIME_URL")
	for _, stmt := range []string{
		"DELETE FROM amuniva.auth_login_throttles WHERE false",
		"UPDATE amuniva.auth_login_throttles SET user_id = user_id WHERE false",
		"INSERT INTO amuniva.auth_login_throttles (updated_at) VALUES (now())",
	} {
		requireSQLState(t, runtime, stmt, insufficientPrivilege)
	}
	for _, role := range []string{"READONLY", "WORKER"} {
		conn := connect(t, "DB_TEST_"+role+"_URL")
		requireSQLState(t, conn, "SELECT * FROM amuniva.auth_login_throttles", insufficientPrivilege)
	}
}
