//go:build integration

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func TestRecoveryRoutes(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	owner := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	ctx := t.Context()
	const origin = "https://amuniva.example.test"
	handler := newServer(config.API{AllowedOrigin: origin, MaxBodyBytes: 1 << 20, RegisterMinDuration: 50 * time.Millisecond, PasswordResetGlobalLimit: 100}, slog.New(slog.DiscardHandler), runtime).Handler
	request := func(method, path, body, cookie, source string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Origin", source)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Request-ID", "recovery-fixture")
		if cookie != "" {
			r.Header.Set("Cookie", "__Host-amuniva_session="+cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	wantStatus := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("response status %d, want %d with no-store", w.Code, status)
		}
	}
	post := func(route, body string) *httptest.ResponseRecorder {
		return request("POST", "/auth"+route, body, "", origin)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	service := identity.New(runtime, 0)
	var suffix [12]byte
	rand.Read(suffix[:])
	email := fmt.Sprintf("recovery-%x@example.test", suffix)
	const oldPassword = "original fixture password"
	const newPassword = "replacement fixture password"
	for range 2 {
		if err := service.Register(ctx, email, oldPassword); err != nil {
			t.Fatal(err)
		}
	}
	var user, verifyEvent string
	var count int
	if err := owner.QueryRow(ctx, `SELECT id::text FROM amuniva.users WHERE email=$1`, email).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `SELECT count(*), min(event_id::text) FROM amuniva.outbox_events
		WHERE aggregate_public_id=$1 AND event_type='identity.email_verification.requested'
		AND payload=jsonb_build_object('user_id', $1::uuid::text)`, user).Scan(&count, &verifyEvent); err != nil || count != 1 {
		t.Fatalf("registration outbox count %d: %v", count, err)
	}
	sessionA, err := service.Login(ctx, email, oldPassword)
	if err != nil {
		t.Fatal("unverified user could not log in")
	}
	sessionB, err := service.Login(ctx, email, oldPassword)
	if err != nil {
		t.Fatal("could not create second session")
	}
	wantStatus(post("/email-verification/resend", "{}"), 401)
	wantStatus(request("POST", "/auth/email-verification/resend", `{"user_id":"other"}`, sessionA.Token, origin), 400)
	wantStatus(request("POST", "/auth/email-verification/resend", "{}", sessionA.Token, origin), 202)

	newToken := func() string {
		var data [32]byte
		rand.Read(data[:])
		return base64.RawURLEncoding.EncodeToString(data[:])
	}
	type issuance struct {
		to, locale string
		expires    *time.Time
		send       bool
	}
	issue := func(event, purpose, token string) issuance {
		t.Helper()
		hash := sha256.Sum256([]byte(token))
		var got issuance
		err := worker.QueryRow(ctx, `SELECT coalesce(recipient,''),coalesce(locale,''),expires_at,should_send FROM amuniva.issue_user_token($1,$2,$3,$4)`, event, user, purpose, hash[:]).
			Scan(&got.to, &got.locale, &got.expires, &got.send)
		if err != nil {
			t.Fatal(err)
		}
		if !got.send && (got.to != "" || got.locale != "" || got.expires != nil) {
			t.Fatal("skipped issuance returned delivery data")
		}
		return got
	}
	claim := func(event string) {
		exec(`UPDATE amuniva.outbox_events SET claim_token=uuidv7(), claimed_until=now()+interval '5 minutes',
			processed_at=NULL, dead_at=NULL WHERE event_id=$1`, event)
	}
	newEvent := func(kind string) string {
		t.Helper()
		var id string
		if err := owner.QueryRow(ctx, `INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload)
			VALUES($1,'user',$2,jsonb_build_object('user_id',$2::uuid::text)) RETURNING event_id::text`, kind, user).Scan(&id); err != nil {
			t.Fatal(err)
		}
		claim(id)
		return id
	}
	checkTTL := func(event, token, purpose string, ttl time.Duration) issuance {
		t.Helper()
		got := issue(event, purpose, token)
		var exact bool
		if err := owner.QueryRow(ctx, `SELECT extract(epoch FROM expires_at-created_at)=$2::bigint FROM amuniva.user_tokens WHERE delivery_event_id=$1`,
			event, int64(ttl/time.Second)).Scan(&exact); err != nil || !exact || !got.send || got.to != email || got.expires == nil {
			t.Fatalf("issuance did not honor TTL or recipient: %v", err)
		}
		return got
	}
	claim(verifyEvent)
	verify := newToken()
	first := checkTTL(verifyEvent, verify, "EMAIL_VERIFY", 24*time.Hour)
	exec(`UPDATE amuniva.users SET preferred_locale='en' WHERE id=$1`, user)
	retry := issue(verifyEvent, "EMAIL_VERIFY", verify)
	if !retry.send || !first.expires.Equal(*retry.expires) || retry.locale != first.locale || issue(verifyEvent, "EMAIL_VERIFY", newToken()).send {
		t.Fatal("retry changed issuance or accepted a different hash for the event")
	}

	verifyJSON := fmt.Sprintf(`{"token":%q}`, verify)
	resetJSON := func(token, password string) string {
		return fmt.Sprintf(`{"token":%q,"newPassword":%q}`, token, password)
	}
	statuses := make(chan int, 2)
	for range 2 {
		go func() { statuses <- post("/email-verification/confirm", verifyJSON).Code }()
	}
	a, b := <-statuses, <-statuses
	if min(a, b) != 204 || max(a, b) != 400 {
		t.Fatalf("concurrent confirms: %d, %d", a, b)
	}
	if issue(verifyEvent, "EMAIL_VERIFY", verify).send ||
		issue(newEvent("identity.email_verification.requested"), "EMAIL_VERIFY", newToken()).send {
		t.Fatal("already verified user received verification")
	}
	profile := request("GET", "/me/profile", "", sessionA.Token, "")
	wantStatus(profile, 200)
	if !strings.Contains(profile.Body.String(), `"emailVerified":true`) {
		t.Fatal("profile has no verification status")
	}

	uniform := post("/password-reset/request", fmt.Sprintf(`{"email":%q}`, email))
	unknown := post("/password-reset/request", `{"email":"unregistered@example.test"}`)
	wantStatus(uniform, 202)
	wantStatus(unknown, 202)
	if uniform.Body.String() != unknown.Body.String() {
		t.Fatal("password reset request disclosed account existence")
	}
	const resetKind = "identity.password_reset.requested"
	reset := newToken()
	resetEvent := newEvent(resetKind)
	checkTTL(resetEvent, reset, "PASSWORD_RESET", 30*time.Minute)
	wantStatus(post("/password-reset/confirm", resetJSON(reset, "weak")), 400)
	exec(`INSERT INTO amuniva.auth_login_throttles(user_id, failed_attempts, lock_level, locked_until)
		VALUES($1,2,1,now()+interval '1 hour') ON CONFLICT (user_id)
		DO UPDATE SET failed_attempts=2,lock_level=1,locked_until=now()+interval '1 hour'`, user)
	response := request("POST", "/auth/password-reset/confirm", resetJSON(reset, newPassword), sessionA.Token, origin)
	wantStatus(response, 204)
	if cookies := response.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Fatal("reset did not clear session cookie")
	}
	if issue(resetEvent, "PASSWORD_RESET", reset).send {
		t.Fatal("consumed token still sendable")
	}
	for _, session := range []identity.Session{sessionA, sessionB} {
		wantStatus(request("GET", "/auth/session", "", session.Token, ""), 401)
	}
	var events, throttleOK bool
	if err := owner.QueryRow(ctx, `SELECT
		(SELECT count(*)=4 FROM amuniva.auth_events WHERE user_id=$1 AND event_type IN
			('EMAIL_VERIFIED','PASSWORD_RESET_REQUESTED','PASSWORD_RESET_COMPLETED','SESSION_REVOKED')),
		(SELECT failed_attempts=0 AND lock_level=0 AND locked_until IS NULL FROM amuniva.auth_login_throttles WHERE user_id=$1)`, user).
		Scan(&events, &throttleOK); err != nil || !events || !throttleOK {
		t.Fatalf("recovery events or throttle reset missing: %v", err)
	}
	if _, err := service.Login(ctx, email, oldPassword); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("old password still works or login failed unexpectedly")
	}
	if _, err := service.Login(ctx, email, newPassword); err != nil {
		t.Fatal("new password fails")
	}

	createAgedToken := func(purpose, age, lifespan string, deliveryEvent any) string {
		t.Helper()
		raw := newToken()
		hash := sha256.Sum256([]byte(raw))
		exec(`INSERT INTO amuniva.user_tokens(user_id,purpose,token_hash,created_at,expires_at,delivery_event_id,delivery_email_hash)
			VALUES($1,$2,$3,now()-$4::interval,now()-$4::interval+$5::interval,$6,sha256(convert_to($7,'UTF8')))`, user, purpose, hash[:], age, lifespan, deliveryEvent, email)
		return raw
	}
	expiredEvent := newEvent(resetKind)
	expired := createAgedToken("PASSWORD_RESET", "2 hours", "30 minutes", expiredEvent)
	if issue(expiredEvent, "PASSWORD_RESET", expired).send {
		t.Fatal("expired token still sendable")
	}
	crossPurpose := createAgedToken("EMAIL_VERIFY", "1 minute", "24 hours", nil)
	baseline := post("/password-reset/confirm", resetJSON(newToken(), newPassword))
	wantStatus(baseline, 400)
	if !strings.Contains(baseline.Body.String(), `"code":"INVALID_TOKEN"`) {
		t.Fatal("missing uniform token error")
	}
	for _, invalid := range []string{reset, expired, crossPurpose, "bad format"} {
		w := post("/password-reset/confirm", resetJSON(invalid, newPassword))
		wantStatus(w, 400)
		if w.Body.String() != baseline.Body.String() {
			t.Fatal("invalid token states returned different bodies")
		}
	}
	for range 2 {
		if !issue(newEvent(resetKind), "PASSWORD_RESET", newToken()).send {
			t.Fatal("issuance rejected within per-account quota")
		}
	}
	if issue(newEvent(resetKind), "PASSWORD_RESET", newToken()).send {
		t.Fatal("account issued more than three tokens")
	}
	exec(`UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1`, user)
	inactive := createAgedToken("PASSWORD_RESET", "1 minute", "30 minutes", nil)
	inactiveResponse := post("/password-reset/confirm", resetJSON(inactive, newPassword))
	wantStatus(inactiveResponse, 400)
	inactiveRequest := post("/password-reset/request", fmt.Sprintf(`{"email":%q}`, email))
	wantStatus(inactiveRequest, 202)
	if inactiveRequest.Body.String() != uniform.Body.String() {
		t.Fatal("password reset request disclosed inactive account")
	}
	if inactiveResponse.Body.String() != baseline.Body.String() || issue(newEvent(resetKind), "PASSWORD_RESET", newToken()).send {
		t.Fatal("inactive account returned recovery data")
	}

	wantStatus(request("POST", "/auth/password-reset/request", `{"email":"example@test.example"}`, "", "https://other.test"), 403)
	for _, body := range []string{`{"email":"example@test.example","Email":"other@test.example"}`, `{"email":"example@test.example","email":"other@test.example"}`, `{"email":null}`, `{}`} {
		wantStatus(post("/password-reset/request", body), 400)
	}
	var staleEvent string
	if err := owner.QueryRow(ctx, `INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at)
		VALUES($1,'user',$2,jsonb_build_object('user_id',$2::uuid::text),now()-interval '9 days') RETURNING event_id::text`,
		resetKind, user).Scan(&staleEvent); err != nil {
		t.Fatal(err)
	}
	claim(staleEvent)
	stale := createAgedToken("PASSWORD_RESET", "9 days", "30 minutes", staleEvent)
	var purged int64
	hash := sha256.Sum256([]byte(stale))
	if err := worker.QueryRow(ctx, `SELECT amuniva.purge_expired_user_tokens(10000)`).Scan(&purged); err != nil || purged < 1 {
		t.Fatalf("purge failed: %v", err)
	}
	var exists bool
	if err := owner.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM amuniva.user_tokens WHERE token_hash=$1)`, hash[:]).Scan(&exists); err != nil || exists {
		t.Fatalf("purge retained an old token: %v", err)
	}
	exec(`UPDATE amuniva.users SET status='ACTIVE' WHERE id=$1`, user)
	// Allow new issuance so the replay test cannot pass because of quota.
	exec(`DELETE FROM amuniva.user_tokens WHERE user_id=$1 AND purpose='PASSWORD_RESET'`, user)
	if issue(staleEvent, "PASSWORD_RESET", stale).send {
		t.Fatal("stale event re-created a purged token")
	}
}
