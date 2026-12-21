//go:build integration

package db_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // Authenticator fixture for RFC 6238.
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
)

func authenticator(t *testing.T, secret string, offset int64) string {
	t.Helper()
	raw, err := base32.StdEncoding.DecodeString(secret)
	if err != nil || len(raw) != 20 {
		t.Fatal("invalid secret")
	}
	h := hmac.New(sha1.New, raw)
	_, _ = h.Write(binary.BigEndian.AppendUint64(nil, uint64(time.Now().Unix()/30+offset))) //nolint:gosec // Positive Unix timestamp.
	digest := h.Sum(nil)
	n := binary.BigEndian.Uint32(digest[digest[19]&15:]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}

func enableFactor(t *testing.T, s *identity.Service, u securityUser) (string, []string) {
	t.Helper()
	ctx := t.Context()
	setup, err := s.ManageFactor(ctx, u.actor, "setup", "begin", authFixture, "")
	if err != nil {
		t.Fatal(err)
	}
	first := authenticator(t, setup.Secret, 0)
	confirmed, err := s.ManageFactor(ctx, u.actor, "confirm", "finish", "", first)
	if err != nil || len(confirmed.Codes) != 10 {
		t.Fatal("confirmation", err)
	}
	replay, err := s.ManageFactor(ctx, u.actor, "confirm", "finish", "", first)
	if !errors.Is(err, identity.ErrKeyConflict) || replay.Codes != nil {
		t.Fatal("secret response replayed")
	}
	return first, confirmed.Codes
}

func TestWebTOTPLifecycle(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	s := identity.NewWithTOTP(pool, 0, [32]byte{1})
	a, b := newSecurityUser(t, s), newSecurityUser(t, s)
	id := a.actor.UserID()
	setup, err := s.ManageFactor(ctx, a.actor, "setup", "setup", authFixture, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base32.StdEncoding.DecodeString(setup.Secret)
	if err != nil {
		t.Fatal(err)
	}
	blob := scalar[[]byte](t, pool, "SELECT secret_ciphertext FROM amuniva.mfa_totp_factors WHERE user_id=$1", id)
	if len(blob) != 48 || bytes.Contains(blob, raw) || bytes.Contains(blob, []byte(setup.Secret)) {
		t.Fatal("unprotected factor")
	}
	pending, err := s.Login(ctx, a.email, authFixture)
	if err != nil || pending.Token == "" {
		t.Fatal("pending blocked login", err)
	}
	other, err := s.ValidateSession(ctx, pending.Token)
	if err != nil {
		t.Fatal(err)
	}
	for _, actor := range []identity.Principal{other, b.actor} {
		if _, err := s.ManageFactor(ctx, actor, "confirm", "wrong-session", "", authenticator(t, setup.Secret, 0)); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal("foreign enrollment", err)
		}
	}
	first, codes := enableFactor(t, s, a)
	if _, err := s.ValidateSession(ctx, pending.Token); !errors.Is(err, identity.ErrUnauthenticated) {
		t.Fatal("session survived activation")
	}
	if scalar[int](t, pool, "SELECT count(*) FROM amuniva.mfa_recovery_codes WHERE user_id=$1 AND octet_length(code_hash)=32", id) != 10 {
		t.Fatal("missing hashes")
	}
	login := func() string {
		step, err := s.Login(ctx, a.email, authFixture)
		if err != nil || step.Token != "" || len(step.Challenge) != 43 {
			t.Fatal("expected challenge only", err)
		}
		if _, err := s.ValidateSession(ctx, step.Challenge); !errors.Is(err, identity.ErrUnauthenticated) {
			t.Fatal("challenge acted as session")
		}
		return step.Challenge
	}
	challenge := login()
	if scalar[int](t, pool, "SELECT count(*) FROM amuniva.user_sessions WHERE user_id=$1 AND revoked_at IS NULL", id) != 1 {
		t.Fatal("session before second factor")
	}
	reject := func(email, token, code string) {
		t.Helper()
		if _, err := s.CompleteLogin(ctx, email, token, code, "", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal("invalid verification accepted", err)
		}
	}
	reject(b.email, challenge, codes[0])
	reject(a.email, challenge, first)
	mustExec(t, owner, "UPDATE amuniva.mfa_login_challenges SET expires_at=now() WHERE user_id=$1", id)
	reject(a.email, challenge, codes[0])
	challenge = login()
	wins := 0
	for _, err := range runAuthAttempts(2, func() error { _, err := s.CompleteLogin(ctx, a.email, challenge, codes[0], "", ""); return err }) {
		if err == nil {
			wins++
		} else if !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal("challenge race")
	}
	reject(a.email, challenge, codes[1])
	reject(a.email, login(), codes[0])
	status, err := s.FactorStatus(ctx, a.actor)
	if err != nil || !status.Enabled || status.Remaining != 9 {
		t.Fatal("remaining", err)
	}
	if _, err := s.ManageFactor(ctx, a.actor, "disable", "none", authFixture, ""); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("disabled without code", err)
	}
	if _, err := s.ManageFactor(ctx, a.actor, "regenerate", "none", "", codes[1]); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("regenerated without password", err)
	}
	fresh, err := s.ManageFactor(ctx, a.actor, "regenerate", "regen", authFixture, codes[1])
	if err != nil || len(fresh.Codes) != 10 {
		t.Fatal("regenerate", err)
	}
	if _, err := s.ManageFactor(ctx, a.actor, "regenerate", "regen", authFixture, codes[1]); !errors.Is(err, identity.ErrKeyConflict) {
		t.Fatal("regeneration replay")
	}
	reject(a.email, login(), codes[2])
	if err := s.ChangePassword(ctx, a.actor, "password", authFixture, "valid-new-password"); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("password without code")
	}
	if err := s.RequestEmailChange(ctx, a.actor, "email", authFixture, authEmail()); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("email without code")
	}
	email := authEmail()
	const next = "valid-new-password"
	for range 2 {
		if err := s.RequestEmailChangeWithCode(ctx, a.actor, "email-change", authFixture, email, fresh.Codes[0]); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := s.ChangePasswordWithCode(ctx, a.actor, "password-change", authFixture, next, fresh.Codes[1]); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := s.ManageFactor(ctx, a.actor, "disable", "end", next, fresh.Codes[2]); err != nil {
			t.Fatal(err)
		}
	}
	if scalar[int](t, pool, "SELECT count(*) FROM amuniva.user_sessions WHERE user_id=$1 AND revoked_at IS NULL", id) != 1 || scalar[int](t, pool, "SELECT count(*) FROM amuniva.mfa_totp_factors WHERE user_id=$1", id) != 0 || scalar[int](t, pool, "SELECT count(*) FROM amuniva.mfa_recovery_codes WHERE user_id=$1", id) != 0 {
		t.Fatal("incomplete removal")
	}
	// Login and regeneration use the first batch, email, password and disable the second.
	counts := scalar[[]int32](t, owner, `SELECT array_agg(n.remaining ORDER BY e.id)
		FROM amuniva.outbox_events e LEFT JOIN amuniva.mfa_recovery_notices n USING (event_id)
		WHERE e.aggregate_public_id=$1 AND e.event_type='identity.recovery_used'`, id)
	if !slices.Equal(counts, []int32{9, 8, 9, 8, 7}) {
		t.Fatalf("unexpected recovery notice counts: %v", counts)
	}
	for _, kind := range []string{"identity.totp_enabled", "identity.totp_disabled", "identity.codes_regenerated"} {
		if scalar[int](t, pool, "SELECT count(*) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type=$2", id, kind) != 1 {
			t.Fatal("missing or duplicate notice", kind)
		}
	}
}

func TestWebTOTPLockedAccountPreservesChallenge(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	s := identity.NewWithTOTP(pool, 0, [32]byte{2})
	a := newSecurityUser(t, s)
	_, codes := enableFactor(t, s, a)
	step, err := s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if _, err := s.Login(ctx, a.email, "incorrect"); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal("expected failed password", err)
		}
	}
	if _, err := s.CompleteLogin(ctx, a.email, step.Challenge, codes[0], "", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("locked challenge allowed", err)
	}
	id := a.actor.UserID()
	if scalar[int](t, pool, "SELECT attempts FROM amuniva.mfa_login_challenges WHERE user_id=$1", id) != 0 {
		t.Fatal("locked account spent a challenge attempt")
	}
	mustExec(t, pool, "UPDATE amuniva.auth_login_throttles SET locked_until=now() WHERE user_id=$1", id)
	if _, err := s.CompleteLogin(ctx, a.email, step.Challenge, codes[0], "", ""); err != nil {
		t.Fatal("challenge or code consumed during lockout", err)
	}
}

func TestWebTOTPThrottleAndReset(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	owner := connect(t, "DB_TEST_MIGRATE_URL")
	s := identity.NewWithTOTP(pool, 0, [32]byte{2})
	a := newSecurityUser(t, s)
	_, codes := enableFactor(t, s, a)
	id := a.actor.UserID()
	step, err := s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if _, err := s.CompleteLogin(ctx, a.email, step.Challenge, "invalid", "", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	if _, err := s.Login(ctx, a.email, authFixture); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("locked login allowed")
	}
	mustExec(t, owner, "UPDATE amuniva.auth_login_throttles SET locked_until=now() WHERE user_id=$1", id)
	if _, err := s.CompleteLogin(ctx, a.email, step.Challenge, codes[0], "", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("exhausted challenge allowed")
	}
	step, err = s.Login(ctx, a.email, authFixture)
	if err != nil {
		t.Fatal(err)
	}
	var raw [32]byte
	rand.Read(raw[:])
	reset := base64.RawURLEncoding.EncodeToString(raw[:])
	hash := sha256.Sum256([]byte(reset))
	mustExec(t, owner, "INSERT INTO amuniva.user_tokens(user_id,purpose,token_hash,expires_at) VALUES ($1,'PASSWORD_RESET',$2,now()+interval '30 minutes')", id, hash[:])
	const next = "test-new-passphrase"
	if err := s.ConfirmPasswordReset(ctx, reset, next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteLogin(ctx, a.email, step.Challenge, codes[0], "", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("stale challenge allowed")
	}
	step, err = s.Login(ctx, a.email, next)
	if err != nil || step.Challenge == "" || step.Token != "" {
		t.Fatal("reset bypassed MFA", err)
	}
}

func TestWebTOTPExpiredEnrollment(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	worker := connect(t, "DB_TEST_WORKER_URL")
	service := identity.NewWithTOTP(pool, 0, [32]byte{2})
	user := newSecurityUser(t, service)
	// An expired record must never be opened, even if the worker has been offline.
	mustExec(t, pool, `INSERT INTO amuniva.mfa_totp_factors(user_id,secret_ciphertext,key_id,enrollment_session_id,created_at)
 VALUES ($1,$2,'web-totp-v1',$3,now()-interval '11 minutes')`, user.actor.UserID(), make([]byte, 48), user.actor.SessionID())
	if _, err := service.ManageFactor(ctx, user.actor, "confirm", "expired", "", "012345"); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("expired enrollment", err)
	}
	if _, err := worker.Exec(ctx, "SELECT amuniva.purge_expired_mfa(1000)"); err != nil {
		t.Fatal(err)
	}
	if scalar[int](t, pool, "SELECT count(*) FROM amuniva.mfa_totp_factors WHERE user_id=$1", user.actor.UserID()) != 0 {
		t.Fatal("pending factor not purged")
	}
}

func TestDeletionRequiresSecondFactor(t *testing.T) {
	ctx := t.Context()
	pool := authPool(t)
	s := identity.NewWithTOTP(pool, 0, [32]byte{1})
	user := newSecurityUser(t, s)
	used, codes := enableFactor(t, s, user)
	step, err := s.Login(ctx, user.email, authFixture)
	if err != nil || step.Challenge == "" {
		t.Fatal("missing challenge", err)
	}
	for _, code := range []string{"", used} {
		if err := s.RequestDeletion(ctx, user.actor, "close", authFixture, "DELETE", code); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal("accepted missing or replayed proof", err)
		}
	}
	if err := s.RequestDeletion(ctx, user.actor, "close", authFixture, "DELETE", codes[0]); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT NOT EXISTS(SELECT FROM amuniva.mfa_login_challenges WHERE user_id=$1)
 AND EXISTS(SELECT FROM amuniva.mfa_recovery_codes WHERE user_id=$1 AND used_at IS NOT NULL)
 AND EXISTS(SELECT FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type='identity.recovery_used')`, user.actor.UserID()) {
		t.Fatal("challenge or recovery notice")
	}
}
