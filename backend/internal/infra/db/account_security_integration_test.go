//go:build integration

package db_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type securityUser struct {
	actor        identity.Principal
	email, token string
}

func newSecurityUser(t *testing.T, s *identity.Service) securityUser {
	t.Helper()
	email := authEmail()
	if err := s.Register(t.Context(), email, authFixture, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	sess, err := s.LoginReplacingSession(t.Context(), email, authFixture, "", "Chrome/123 Safari/abc Edg/98 private marker")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.ValidateSession(t.Context(), sess.Token)
	if err != nil {
		t.Fatal(err)
	}
	return securityUser{a, email, sess.Token}
}

func TestAccountSecuritySessions(t *testing.T) {
	ctx := t.Context()
	s := identity.New(authPool(t), 0)
	a, b := newSecurityUser(t, s), newSecurityUser(t, s)
	other, err := s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ActiveSessions(ctx, a.actor)
	if err != nil || len(list) != 2 || !list[0].Current || list[1].Current || list[0].Browser != "Edge" || list[0].ID == a.token || list[0].CreatedAt.IsZero() || list[0].LastSeenAt.IsZero() {
		t.Fatal("invalid session list", err)
	}
	if err := s.RevokeSession(ctx, b.actor, list[1].ID); !errors.Is(err, identity.ErrSessionNotFound) {
		t.Fatal("cross-account revocation", err)
	}
	if _, err := s.ValidateSession(ctx, other.Token); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeSession(ctx, a.actor, list[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateSession(ctx, other.Token); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal("revoked session still valid")
	}
	other, err = s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeOthers(ctx, a.actor); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateSession(ctx, other.Token); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal("bulk revocation failed")
	}
	for _, u := range []securityUser{a, b} {
		if _, err := s.ValidateSession(ctx, u.token); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccountSecurityPassword(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	s := identity.New(pool, 0)
	a := newSecurityUser(t, s)
	other, err := s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	const next = "second-long-passphrase"
	if err := s.ChangePassword(ctx, a.actor, "test", authFixture, "short"); err == nil {
		t.Fatal("weak password allowed")
	}
	if err := s.ChangePassword(ctx, a.actor, "test", "wrong", next); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("wrong password accepted", err)
	}
	if got := scalar[int](t, pool, "SELECT failed_attempts FROM amuniva.auth_login_throttles WHERE user_id=$1", a.actor.UserID()); got != 1 {
		t.Fatal("failure not counted")
	}
	for _, err := range runAuthAttempts(2, func() error { return s.ChangePassword(ctx, a.actor, "test", authFixture, next) }) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ChangePassword(ctx, a.actor, "test", authFixture, next+"x"); !errors.Is(err, identity.ErrKeyConflict) {
		t.Fatal("changed payload replay", err)
	}
	if count := scalar[int](t, pool, "SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.password_changed'", a.actor.UserID()); count != 1 {
		t.Fatal("duplicate notice")
	}
	if _, err := s.ValidateSession(ctx, other.Token); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal("other session not revoked")
	}
	if _, err := s.ValidateSession(ctx, a.token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(ctx, a.email, authFixture); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("old password accepted")
	}
	if _, err := s.Login(ctx, a.email, next); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := s.RequestEmailChange(ctx, a.actor, "another", "wrong", authEmail()); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	if _, err := s.Login(ctx, a.email, next); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("reauthentication did not lock login")
	}
}

func issueChange(t *testing.T, s *identity.Service, owner, worker *pgx.Conn, u securityUser, target, key string) string {
	t.Helper()
	ctx := t.Context()
	for range 2 {
		if err := s.RequestEmailChange(ctx, u.actor, key, authFixture, target); err != nil {
			t.Fatal(err)
		}
	}
	var id pgtype.UUID
	if err := id.Scan(u.actor.UserID()); err != nil {
		t.Fatal(err)
	}
	event := scalar[pgtype.UUID](t, owner, "SELECT event_id FROM amuniva.email_changes WHERE user_id=$1", id)
	var secret [32]byte
	rand.Read(secret[:])
	token := base64.RawURLEncoding.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	q := dbgen.New(worker)
	args := dbgen.IssueEmailChangeParams{EventID: event, UserID: id, TokenHash: hash[:]}
	if _, err := q.IssueEmailChange(ctx, args); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("unclaimed issuance", err)
	}
	mustExec(t, owner, "UPDATE amuniva.outbox_events SET claimed_until=now()+interval '5 minutes',claim_token=uuidv7() WHERE event_id=$1", event)
	for range 2 {
		row, err := q.IssueEmailChange(ctx, args)
		if err != nil || row.Recipient != target || !row.ExpiresAt.Valid {
			t.Fatal("issuance failed", err)
		}
	}
	if got := scalar[string](t, owner, "SELECT email FROM amuniva.users WHERE id=$1", id); got != u.email {
		t.Fatal("premature change")
	}
	return token
}

func TestAccountSecurityEmail(t *testing.T) {
	ctx := t.Context()
	owner, worker := connect(t, "DB_TEST_MIGRATE_URL"), connect(t, "DB_TEST_WORKER_URL")
	s := identity.New(authPool(t), 0)
	a, b := newSecurityUser(t, s), newSecurityUser(t, s)
	other, err := s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RequestEmailChange(ctx, a.actor, "taken", authFixture, b.email); err != nil {
		t.Fatal(err)
	}
	if scalar[bool](t, owner, "SELECT EXISTS(SELECT FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_change.requested')", a.actor.UserID()) {
		t.Fatal("queued email to occupied address")
	}
	target := authEmail()
	expired := issueChange(t, s, owner, worker, a, target, "expired")
	mustExec(t, owner, "UPDATE amuniva.email_changes SET expires_at=now() WHERE user_id=$1", a.actor.UserID())
	if err := s.ConfirmEmailChange(ctx, a.actor, expired); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatal("expired token accepted", err)
	}
	token := issueChange(t, s, owner, worker, a, target, "next")
	// The occupied address used the same quota. A fourth request cannot
	// replace a usable link, even if its target is available.
	if err := s.RequestEmailChange(ctx, a.actor, "over-quota", authFixture, authEmail()); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmEmailChange(ctx, b.actor, token); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatal("foreign token accepted", err)
	}
	if err := s.ConfirmEmailChange(ctx, a.actor, token); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmEmailChange(ctx, a.actor, token); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatal("reused token accepted", err)
	}
	if _, err := s.ValidateSession(ctx, other.Token); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal("other session not revoked")
	}
	if _, err := s.ValidateSession(ctx, a.token); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, owner, "SELECT email=$2 AND email_verified_at IS NOT NULL FROM amuniva.users WHERE id=$1", a.actor.UserID(), target) {
		t.Fatal("email not verified")
	}
	if scalar[int](t, owner, "SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.email_change.requested'", a.actor.UserID()) != 2 {
		t.Fatal("duplicated requests")
	}
	var recipient, masked string
	err = owner.QueryRow(ctx, "SELECT n.recipient,n.masked_email FROM amuniva.email_change_notices n JOIN amuniva.outbox_events e USING(event_id) WHERE e.aggregate_public_id=$1", a.actor.UserID()).Scan(&recipient, &masked)
	if err != nil || recipient != a.email || masked != "a***@example.test" {
		t.Fatal("incorrect email notice", err)
	}
}

func TestAccountSecurityEmailRace(t *testing.T) {
	ctx := t.Context()
	owner, worker := connect(t, "DB_TEST_MIGRATE_URL"), connect(t, "DB_TEST_WORKER_URL")
	s := identity.New(authPool(t), 0)
	target := authEmail()
	start, result := make(chan struct{}), make(chan error, 2)
	for range 2 {
		u := newSecurityUser(t, s)
		token := issueChange(t, s, owner, worker, u, target, "race")
		go func() { <-start; result <- s.ConfirmEmailChange(ctx, u.actor, token) }()
	}
	close(start)
	successes := 0
	for range 2 {
		err := <-result
		if err == nil {
			successes++
		} else if !errors.Is(err, identity.ErrInvalidToken) {
			t.Fatal(err)
		}
	}
	if successes != 1 || scalar[int](t, owner, "SELECT count(*) FROM amuniva.users WHERE email=$1", target) != 1 {
		t.Fatal("expected a single winner")
	}
}

func TestAccountSecurityPasswordInvalidatesPendingLinks(t *testing.T) {
	ctx := t.Context()
	owner, worker := connect(t, "DB_TEST_MIGRATE_URL"), connect(t, "DB_TEST_WORKER_URL")
	s := identity.New(authPool(t), 0)
	u := newSecurityUser(t, s)
	token := issueChange(t, s, owner, worker, u, authEmail(), "change")
	var raw [32]byte
	rand.Read(raw[:])
	reset := base64.RawURLEncoding.EncodeToString(raw[:])
	hash := sha256.Sum256([]byte(reset))
	mustExec(t, owner, "INSERT INTO amuniva.user_tokens(user_id,purpose,token_hash,expires_at) VALUES ($1,'PASSWORD_RESET',$2,now()+interval '30 minutes')", u.actor.UserID(), hash[:])
	if err := s.ChangePassword(ctx, u.actor, "password", authFixture, "first-replacement-password"); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmEmailChange(ctx, u.actor, token); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatal("pending email survived password change", err)
	}
	if err := s.ConfirmPasswordReset(ctx, reset, "second-replacement-password"); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatal("pending reset survived password change", err)
	}
}

func TestAccountSecurityRetryRetention(t *testing.T) {
	ctx := t.Context()
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	worker := connect(t, "DB_TEST_WORKER_URL")
	s := identity.New(authPool(t), 0)
	u := newSecurityUser(t, s)
	user := u.actor.UserID()
	if err := s.RequestEmailChange(ctx, u.actor, "email", authFixture, authEmail()); err != nil {
		t.Fatal(err)
	}
	const next = "second-long-passphrase"
	if err := s.ChangePassword(ctx, u.actor, "password", authFixture, next); err != nil {
		t.Fatal(err)
	}
	if got := scalar[int](t, owner, `SELECT count(*) FROM amuniva.idempotency_records
		WHERE actor_user_id=$1 AND operation IN ('identity.change_email', 'identity.change_password')
		AND expires_at = created_at + interval '1 hour'`, user); got != 2 {
		t.Fatalf("security records with a one-hour lifetime = %d, want 2", got)
	}
	// The old password no longer authenticates. An exact replay returns the stored success.
	if err := s.ChangePassword(ctx, u.actor, "password", authFixture, next); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, u.actor, "password", next, next); !errors.Is(err, identity.ErrKeyConflict) {
		t.Fatal("replay with a different current password", err)
	}
	// Recreate both attempts with their original keys and hashes just beyond
	// the deadline. This also exercises the gap before the worker runs.
	mustExec(t, owner, `WITH prior AS (
		DELETE FROM amuniva.idempotency_records WHERE actor_user_id=$1 RETURNING *
	)
	INSERT INTO amuniva.idempotency_records
		(actor_user_id, operation, idempotency_key, request_hash, resource_type, resource_public_id, response_code, created_at)
		SELECT actor_user_id, operation, idempotency_key, request_hash, resource_type, resource_public_id, response_code, now()-interval '61 minutes'
		FROM prior`, user)
	if err := s.ChangePassword(ctx, u.actor, "password", authFixture, next); !errors.Is(err, identity.ErrKeyConflict) {
		t.Fatal("expired replay accepted before purge", err)
	}
	if err := s.RequestEmailChange(ctx, u.actor, "fresh", next, authEmail()); err != nil {
		t.Fatal(err)
	}
	mustExec(t, owner, `INSERT INTO amuniva.idempotency_records (actor_user_id, operation, idempotency_key, request_hash)
		VALUES ($1, 'goal.use', 'control', sha256(uuidv7()::text::bytea))`, user)
	if _, err := dbgen.New(worker).PurgeIdempotencyRecords(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, owner, `SELECT count(*)=2 AND count(*) FILTER (WHERE idempotency_key='fresh')=1
		AND count(*) FILTER (WHERE operation='goal.use' AND expires_at=created_at+interval '7 days')=1
		FROM amuniva.idempotency_records WHERE actor_user_id=$1`, user) {
		t.Fatal("worker failed to purge only expired security records")
	}
	if err := s.ChangePassword(ctx, u.actor, "password", authFixture, next); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("purged attempt did not require reauthentication", err)
	}
}
