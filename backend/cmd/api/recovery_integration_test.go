//go:build integration

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	handler := newServer(config.API{AllowedOrigin: origin, MaxBodyBytes: 1 << 20, RegisterMinDuration: 50 * time.Millisecond,
		PasswordResetGlobalLimit: 100, EmailVerificationGlobalLimit: 100}, slog.New(slog.DiscardHandler), runtime).Handler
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
	for _, locale := range []string{"en", "es"} {
		if err := service.Register(ctx, email, oldPassword, identity.LegalVersion, identity.RegistrationAccess{Open: true, Locale: locale}); err != nil {
			t.Fatal(err)
		}
	}
	var localized bool
	if err := owner.QueryRow(ctx, `SELECT u.preferred_locale='en' AND count(*)=14 AND bool_or(c.name='Food') AND bool_or(c.name='Salary')
		FROM amuniva.users u JOIN amuniva.spaces s ON s.personal_owner_user_id=u.id
		JOIN amuniva.transaction_categories c ON c.space_id=s.id WHERE u.email=$1 GROUP BY u.id`, email).Scan(&localized); err != nil || !localized {
		t.Fatalf("duplicate changed registration locale or default categories: %v", err)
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
	if first.locale != "en" {
		t.Fatal("verification did not use registration locale")
	}
	exec(`UPDATE amuniva.users SET preferred_locale='es' WHERE id=$1`, user)
	retry := issue(verifyEvent, "EMAIL_VERIFY", verify)
	if !retry.send || !first.expires.Equal(*retry.expires) || retry.locale != first.locale || issue(verifyEvent, "EMAIL_VERIFY", newToken()).send {
		t.Fatal("retry changed issuance or accepted a different hash for the event")
	}

	exec(`UPDATE amuniva.users SET preferred_locale='en' WHERE id=$1`, user)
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
	for _, kind := range []string{"identity.welcome", "identity.password_changed"} {
		var event string
		if err := owner.QueryRow(ctx, `SELECT count(*), min(event_id::text) FROM amuniva.outbox_events WHERE aggregate_public_id=$1 AND event_type=$2`, user, kind).Scan(&count, &event); err != nil || count != 1 {
			t.Fatalf("notice %s count %d: %v", kind, count, err)
		}
		check := func(id, typ string, allowed bool) {
			t.Helper()
			var sent bool
			if err := worker.QueryRow(ctx, `SELECT EXISTS(SELECT FROM amuniva.account_email($1,$2,$3) WHERE recipient=$4 AND locale='en')`, event, id, typ, email).Scan(&sent); err != nil || sent != allowed {
				t.Fatalf("notice recipient authorization: %v", err)
			}
		}
		check(user, kind, false)
		claim(event)
		check(event, kind, false)
		check(user, resetKind, false)
		check(user, kind, true)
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

func TestEmailVerificationRequest(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	owner := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	worker := spaceTestPool(t, "DB_TEST_WORKER_URL")
	ctx := t.Context()
	const origin = "https://amuniva.example.test"
	handler := newServer(config.API{AllowedOrigin: origin, MaxBodyBytes: 1 << 20, RegisterMinDuration: 50 * time.Millisecond,
		PasswordResetGlobalLimit: 100, EmailVerificationGlobalLimit: 100}, slog.New(slog.DiscardHandler), runtime).Handler
	service := identity.New(runtime, 0)
	request := func(email string) *httptest.ResponseRecorder {
		return requestEmailVerification(handler, email)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	newEmail := func(prefix string) string {
		var suffix [10]byte
		rand.Read(suffix[:])
		return fmt.Sprintf("%s-%x@example.test", prefix, suffix)
	}
	register := func(prefix string) (string, string) {
		t.Helper()
		email := newEmail(prefix)
		if err := service.Register(ctx, email, "fixture-long-password", identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := owner.QueryRow(ctx, `SELECT id::text FROM amuniva.users WHERE email=$1`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return email, id
	}
	eventCount := func(id string) int {
		t.Helper()
		var count int
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM amuniva.outbox_events
			WHERE aggregate_type='user' AND aggregate_public_id=$1
			  AND event_type='identity.email_verification.requested'`, id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	normative := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 202 || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected response: %d body=%q cache=%q", w.Code, w.Body.String(), w.Header().Get("Cache-Control"))
		}
	}
	uniform := request(newEmail("unknown"))
	normative(uniform)
	baseline := uniform.Body.String()

	activeEmail, activeID := register("active")
	verifiedEmail, verifiedID := register("verified")
	exec(`UPDATE amuniva.users SET email_verified_at=now() WHERE id=$1`, verifiedID)
	suspendedEmail, suspendedID := register("suspended")
	exec(`UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1`, suspendedID)
	for _, tc := range []struct {
		name   string
		email  string
		id     string
		events int
	}{
		{"verified", verifiedEmail, verifiedID, 1},
		{"suspended", suspendedEmail, suspendedID, 1},
		{"active within registration cooldown", activeEmail, activeID, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(tc.email)
			normative(w)
			if w.Body.String() != baseline {
				t.Fatal("response body differed from unknown account")
			}
			if got := eventCount(tc.id); got != tc.events {
				t.Fatalf("verification events = %d, want %d", got, tc.events)
			}
		})
	}

	// Age the registration event beyond the 60-second account cooldown.
	exec(`DELETE FROM amuniva.outbox_events WHERE aggregate_type='user' AND aggregate_public_id=$1
		AND event_type='identity.email_verification.requested'`, activeID)
	exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at)
		VALUES('identity.email_verification.requested','user',$1,jsonb_build_object('user_id',$1::uuid::text),now()-interval '61 seconds')`, activeID)
	normative(request(activeEmail))
	if got := eventCount(activeID); got != 2 {
		t.Fatalf("eligible request did not enqueue: %d events", got)
	}
	// A second immediate request is inside the account cooldown and does not enqueue.
	normative(request(activeEmail))
	if got := eventCount(activeID); got != 2 {
		t.Fatalf("cooldown request enqueued: %d events", got)
	}

	// The hourly cap blocks requests even when the 60-second cooldown has elapsed.
	exec(`DELETE FROM amuniva.outbox_events WHERE aggregate_type='user' AND aggregate_public_id=$1
		AND event_type='identity.email_verification.requested'`, activeID)
	for _, age := range []string{"50 minutes", "30 minutes", "10 minutes"} {
		exec(`INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,created_at)
			VALUES('identity.email_verification.requested','user',$1,jsonb_build_object('user_id',$1::uuid::text),now()-$2::interval)`, activeID, age)
	}
	normative(request(activeEmail))
	if got := eventCount(activeID); got != 3 {
		t.Fatalf("hourly cap allowed another event: %d", got)
	}
	exec(`DELETE FROM amuniva.outbox_events WHERE id = (
		SELECT id FROM amuniva.outbox_events WHERE aggregate_type='user' AND aggregate_public_id=$1
		  AND event_type='identity.email_verification.requested' ORDER BY created_at LIMIT 1)`, activeID)
	normative(request(activeEmail))
	if got := eventCount(activeID); got != 3 {
		t.Fatalf("request after freeing hourly slot did not enqueue: %d", got)
	}

	// Authenticated resend shares the account cooldown.
	session, err := service.Login(ctx, activeEmail, "fixture-long-password")
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/v1/auth/email-verification/resend", strings.NewReader("{}"))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "__Host-amuniva_session="+session.Token)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 202 {
		t.Fatalf("authenticated resend status %d", w.Code)
	}
	if got := eventCount(activeID); got != 3 {
		t.Fatalf("authenticated resend ignored cooldown: %d", got)
	}

	// Issuing a new verification token invalidates earlier unused tokens.
	var firstEvent, secondEvent string
	rows, err := owner.Query(ctx, `SELECT event_id::text FROM amuniva.outbox_events
		WHERE aggregate_type='user' AND aggregate_public_id=$1
		  AND event_type='identity.email_verification.requested' ORDER BY created_at DESC LIMIT 2`, activeID)
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		events = append(events, id)
	}
	rows.Close()
	if len(events) != 2 {
		t.Fatalf("expected two verification events, got %d", len(events))
	}
	firstEvent, secondEvent = events[1], events[0]
	exec(`UPDATE amuniva.outbox_events SET claim_token=uuidv7(), claimed_until=now()+interval '5 minutes',
		processed_at=NULL, dead_at=NULL WHERE event_id IN ($1, $2)`, firstEvent, secondEvent)
	tokenFor := func() string {
		var data [32]byte
		rand.Read(data[:])
		return base64.RawURLEncoding.EncodeToString(data[:])
	}
	issue := func(event, token string) bool {
		hash := sha256.Sum256([]byte(token))
		var send bool
		if err := worker.QueryRow(ctx, `SELECT should_send FROM amuniva.issue_user_token($1,$2,'EMAIL_VERIFY',$3)`,
			event, activeID, hash[:]).Scan(&send); err != nil {
			t.Fatal(err)
		}
		return send
	}
	oldToken, newToken := tokenFor(), tokenFor()
	if !issue(firstEvent, oldToken) || !issue(secondEvent, newToken) {
		t.Fatal("token issuance was denied")
	}
	var oldConsumed, newConsumed bool
	oldHash := sha256.Sum256([]byte(oldToken))
	newHash := sha256.Sum256([]byte(newToken))
	if err := owner.QueryRow(ctx, `SELECT
		(SELECT consumed_at IS NOT NULL FROM amuniva.user_tokens WHERE token_hash=$1),
		(SELECT consumed_at IS NULL FROM amuniva.user_tokens WHERE token_hash=$2)`, oldHash[:], newHash[:]).Scan(&oldConsumed, &newConsumed); err != nil {
		t.Fatal(err)
	}
	if !oldConsumed || !newConsumed {
		t.Fatalf("previous token not invalidated: oldConsumed=%t newConsumed=%t", oldConsumed, newConsumed)
	}
	confirm := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/v1/auth/email-verification/confirm",
			strings.NewReader(fmt.Sprintf(`{"token":%q}`, token)))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := confirm(oldToken); w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"INVALID_TOKEN"`) {
		t.Fatalf("invalidated token response: %d %s", w.Code, w.Body.String())
	}
	if w := confirm(newToken); w.Code != 204 {
		t.Fatalf("current token confirm status %d %s", w.Code, w.Body.String())
	}

	// Malformed and invalid emails keep the strict validation envelope.
	for _, body := range []string{`{"email":"not-an-email"}`, `{}`, `{"email":42}`} {
		req := httptest.NewRequest("POST", "/api/v1/auth/email-verification/request", strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"VALIDATION_FAILED"`) {
			t.Fatalf("invalid request %s returned %d %s", body, w.Code, w.Body.String())
		}
	}
}

func requestEmailVerification(handler http.Handler, email string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/v1/auth/email-verification/request",
		strings.NewReader(fmt.Sprintf(`{"email":%q}`, email)))
	r.Header.Set("Origin", "https://amuniva.example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

func TestEmailVerificationSkipsLockedAccount(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	owner := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	ctx := t.Context()
	const origin = "https://amuniva.example.test"
	handler := newServer(config.API{AllowedOrigin: origin, MaxBodyBytes: 1 << 20, RegisterMinDuration: 50 * time.Millisecond,
		PasswordResetGlobalLimit: 100, EmailVerificationGlobalLimit: 100}, slog.New(slog.DiscardHandler), runtime).Handler
	service := identity.New(runtime, 0)
	var suffix [12]byte
	rand.Read(suffix[:])
	email := fmt.Sprintf("locked-verification-%x@example.test", suffix)
	const password = "fixture-long-password"
	if err := service.Register(ctx, email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
		t.Fatal(err)
	}
	session, err := service.Login(ctx, email, password)
	if err != nil {
		t.Fatal(err)
	}
	var userID string
	if err := owner.QueryRow(ctx, `SELECT id::text FROM amuniva.users WHERE email=$1`, email).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	count := func(query string) int {
		t.Helper()
		var n int
		if err := owner.QueryRow(ctx, query, userID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const outboxCount = `SELECT count(*) FROM amuniva.outbox_events
		WHERE aggregate_type='user' AND aggregate_public_id=$1
		  AND event_type='identity.email_verification.requested'`
	const issuedCount = `SELECT count(*) FROM amuniva.user_tokens WHERE user_id=$1 AND purpose='EMAIL_VERIFY'`
	const eventCount = `SELECT count(*) FROM amuniva.auth_events WHERE user_id=$1 AND event_type='EMAIL_VERIFICATION_REQUESTED'`
	outboxBefore, issuedBefore, eventsBefore := count(outboxCount), count(issuedCount), count(eventCount)

	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id::text FROM amuniva.users WHERE id=$1 FOR NO KEY UPDATE`, userID).Scan(&locked); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	w := requestEmailVerification(handler, email)
	if elapsed := time.Since(start); w.Code != 202 || elapsed >= time.Second {
		t.Fatalf("public request with locked account: status %d in %s", w.Code, elapsed)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/email-verification/resend", strings.NewReader("{}"))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "__Host-amuniva_session="+session.Token)
	w = httptest.NewRecorder()
	start = time.Now()
	handler.ServeHTTP(w, r)
	if elapsed := time.Since(start); w.Code != 202 || elapsed >= time.Second {
		t.Fatalf("authenticated resend with locked account: status %d in %s", w.Code, elapsed)
	}
	if count(outboxCount) != outboxBefore || count(issuedCount) != issuedBefore || count(eventCount) != eventsBefore {
		t.Fatal("locked account enqueued verification or created tokens")
	}
}

func TestPasswordResetAccountLimit(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	owner := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	ctx := t.Context()
	const origin = "https://amuniva.example.test"
	service := identity.New(runtime, 0)

	newEmail := func() string {
		var suffix [12]byte
		rand.Read(suffix[:])
		return fmt.Sprintf("reset-limit-%x@example.test", suffix)
	}
	register := func() (string, string) {
		t.Helper()
		email := newEmail()
		if err := service.Register(ctx, email, "fixture-long-password", identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := owner.QueryRow(ctx, `SELECT id::text FROM amuniva.users WHERE email=$1`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return email, id
	}
	newRequest := func() func(string) *httptest.ResponseRecorder {
		handler := newServer(config.API{
			AllowedOrigin: origin, MaxBodyBytes: 1 << 20,
			RegisterMinDuration: 50 * time.Millisecond, PasswordResetGlobalLimit: 100,
		}, slog.New(slog.DiscardHandler), runtime).Handler
		return func(email string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password-reset/request",
				strings.NewReader(fmt.Sprintf(`{"email":%q}`, email)))
			r.Header.Set("Origin", origin)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w
		}
	}
	assertAccepted := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusAccepted || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("expected empty 202 with no-store, got status %d, body length %d and cache control %q",
				w.Code, w.Body.Len(), w.Header().Get("Cache-Control"))
		}
	}
	countEvents := func(id *string) (int, int) {
		t.Helper()
		var outbox, audit int
		err := owner.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM amuniva.outbox_events
			 WHERE event_type='identity.password_reset.requested'
			   AND ($1::uuid IS NULL OR aggregate_public_id=$1)),
			(SELECT count(*) FROM amuniva.auth_events
			 WHERE event_type='PASSWORD_RESET_REQUESTED'
			   AND ($1::uuid IS NULL OR user_id=$1))`, id).Scan(&outbox, &audit)
		if err != nil {
			t.Fatal(err)
		}
		return outbox, audit
	}
	assertEvents := func(id string, want int) {
		t.Helper()
		if outbox, audit := countEvents(&id); outbox != want || audit != want {
			t.Fatalf("outbox and auth events = %d, %d, want %d each", outbox, audit, want)
		}
	}
	ageEvents := func(id, age string) {
		t.Helper()
		// Replace fixture rows because the outbox protects created_at from updates.
		_, err := owner.Exec(ctx, `WITH aged AS (
			DELETE FROM amuniva.outbox_events
			WHERE aggregate_public_id=$1 AND event_type='identity.password_reset.requested'
			RETURNING event_type, aggregate_type, aggregate_public_id, payload, created_at
		)
		INSERT INTO amuniva.outbox_events(event_type, aggregate_type, aggregate_public_id, payload, created_at)
		SELECT event_type, aggregate_type, aggregate_public_id, payload, created_at - $2::interval FROM aged`, id, age)
		if err != nil {
			t.Fatal(err)
		}
	}

	request := newRequest()
	email, id := register()
	assertAccepted(request(email))
	assertEvents(id, 1)
	assertAccepted(request(email))
	assertEvents(id, 1)

	for want := 2; want <= 3; want++ {
		ageEvents(id, "61 seconds")
		assertAccepted(request(email))
		assertEvents(id, want)
	}
	ageEvents(id, "61 seconds")
	assertAccepted(request(email))
	assertEvents(id, 3)

	otherEmail, otherID := register()
	assertAccepted(request(otherEmail))
	assertEvents(otherID, 1)
	ageEvents(id, "1 hour")
	assertAccepted(request(email))
	assertEvents(id, 4)

	suspendedEmail, suspendedID := register()
	if _, err := owner.Exec(ctx, `UPDATE amuniva.users SET status='SUSPENDED' WHERE id=$1`, suspendedID); err != nil {
		t.Fatal(err)
	}
	assertAccepted(request(suspendedEmail))
	assertEvents(suspendedID, 0)

	outboxBefore, auditBefore := countEvents(nil)
	assertAccepted(request(newEmail()))
	if outbox, audit := countEvents(nil); outbox != outboxBefore || audit != auditBefore {
		t.Fatal("unknown account created password reset events")
	}

	lockedEmail, lockedID := register()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM amuniva.users WHERE id=$1 FOR NO KEY UPDATE`, lockedID); err != nil {
		t.Fatal(err)
	}
	assertAccepted(request(lockedEmail))
	assertEvents(lockedID, 0)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// Give the concurrent requests a fresh IP quota independent of the earlier cases.
	requestConcurrent := newRequest()
	const callers = 8
	var responses [callers]*httptest.ResponseRecorder
	start := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(callers)
	for i := range responses {
		done.Go(func() {
			ready.Done()
			<-start
			responses[i] = requestConcurrent(lockedEmail)
		})
	}
	ready.Wait()
	close(start)
	done.Wait()
	for _, response := range responses {
		assertAccepted(response)
	}
	assertEvents(lockedID, 1)
}
