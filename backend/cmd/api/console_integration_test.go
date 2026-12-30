//go:build integration

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 authenticator fixture.
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

const (
	consoleSession  = "__Host-amuniva_console"
	consoleProof    = "__Host-amuniva_console_challenge"
	consolePassword = "budget-long-test-passphrase"
)

func consoleOTP(t *testing.T, secret string, offset int64) string {
	t.Helper()
	key, err := base32.StdEncoding.DecodeString(secret)
	if err != nil || len(key) != 20 {
		t.Fatal("invalid enrollment")
	}
	h := hmac.New(sha1.New, key)
	_, _ = h.Write(binary.BigEndian.AppendUint64(nil, uint64(time.Now().Unix()/30+offset))) //nolint:gosec // Positive timestamp.
	digest := h.Sum(nil)
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[digest[19]&15:])&0x7fffffff)%1000000)
}

func consoleCookieValue(t *testing.T, w *httptest.ResponseRecorder, name string) string {
	t.Helper()
	res := w.Result()
	defer func() { _ = res.Body.Close() }()
	for _, c := range res.Cookies() {
		if c.Name != name {
			continue
		}
		if c.Path != "/" || c.Domain != "" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Value == "" {
			t.Fatal("invalid cookie policy")
		}
		return c.Value
	}
	t.Fatal("missing cookie", name)
	return ""
}

func TestConsoleFoundation(t *testing.T) {
	ctx := t.Context()
	f := newBudgetFixture(t)
	cfg := contractConfig()
	cfg.AllowedOrigin = budgetOrigin
	cfg.TOTPKey = [32]byte{23}
	f.handler = newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	admin := platform.New(f.owner)
	auth := identity.NewWithTOTP(f.runtime, 0, cfg.TOTPKey)
	account := func() (budgetUser, string) {
		u := f.register()
		var email string
		if err := f.owner.QueryRow(ctx, "UPDATE amuniva.users SET email_verified_at=now() WHERE id=$1 RETURNING email", u.user).Scan(&email); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := f.owner.Exec(context.Background(), "DELETE FROM amuniva.console_roles WHERE user_id=$1", u.user); err != nil {
				t.Error(err)
			}
		})
		return u, email
	}
	request := func(method, path, token, body, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, cfg.ConsoleOrigin+"/console/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		name := consoleSession
		if path == "/verify" {
			name = consoleProof
		}
		req.Header.Set("Cookie", name+"="+token)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req)
		return w
	}
	send := func(method, path, token, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, token, body, cfg.ConsoleOrigin)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	begin := func(email string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := send("POST", "/login", "", fmt.Sprintf(`{"email":%q,"password":%q}`, email, consolePassword), status)
		if strings.Contains(w.Header().Get("Set-Cookie"), consoleSession+"=") {
			t.Fatal("password issued a session")
		}
		return w
	}
	verify := func(challenge, code string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return send("POST", "/verify", challenge, fmt.Sprintf(`{"code":%q}`, code), status)
	}
	grant := func(token, address, role string, status int) {
		t.Helper()
		send("PUT", "/roles", token, fmt.Sprintf(`{"email":%q,"role":%q}`, address, role), status)
	}
	owner, email := account()
	other, otherEmail := account()
	if err := platform.New(f.runtime).Bootstrap(ctx, email); err == nil {
		t.Fatal("runtime bootstrap allowed")
	}
	f.exec("UPDATE amuniva.users SET email_verified_at=NULL WHERE id=$1", owner.user)
	if err := admin.Bootstrap(ctx, email); !errors.Is(err, platform.ErrMissing) {
		t.Fatal("unverified bootstrap")
	}
	f.exec("UPDATE amuniva.users SET email_verified_at=now() WHERE id=$1", owner.user)
	if err := admin.Bootstrap(ctx, email); err != nil {
		t.Fatal(err)
	}
	if err := admin.Bootstrap(ctx, otherEmail); err == nil {
		t.Fatal("repeated bootstrap allowed")
	}
	begin(otherEmail, 403)
	send("GET", "/me", owner.token, "", 401)
	if request("POST", "/login", "", "{}", budgetOrigin).Code != 403 {
		t.Fatal("accepted web origin")
	}
	send("POST", "/login", "", `{"email":"unknown@example.test","password":"invalid"}`, 401)
	web, err := auth.ValidateSession(ctx, owner.token)
	if err != nil {
		t.Fatal(err)
	}
	setup, err := auth.ManageFactor(ctx, web, "setup", "begin", consolePassword, "")
	if err != nil {
		t.Fatal(err)
	}
	webCode := consoleOTP(t, setup.Secret, 0)
	webCodes, err := auth.ManageFactor(ctx, web, "confirm", "finish", "", webCode)
	if err != nil {
		t.Fatal(err)
	}
	w := begin(email, 200)
	proof := consoleCookieValue(t, w, consoleProof)
	secret := decodeBudgetFixture[identity.FactorResult](t, w).Secret
	if secret == setup.Secret {
		t.Fatal("secret shared between realms")
	}
	send("GET", "/me", proof, "", 401)
	verify(proof, webCode, 401)
	verify(proof, webCodes.Codes[0], 401)
	code := consoleOTP(t, secret, 0)
	w = verify(proof, code, 200)
	token := consoleCookieValue(t, w, consoleSession)
	codes := decodeBudgetFixture[identity.FactorResult](t, w).Codes
	if len(codes) != 10 {
		t.Fatal("missing recovery codes")
	}
	verify(proof, code, 401)
	f.check(f.send("GET", "/api/v1/me/profile", token, "", ""), 401, "UNAUTHENTICATED")
	login, err := auth.Login(ctx, email, consolePassword)
	if err != nil || login.Challenge == "" {
		t.Fatal("web factor missing")
	}
	for _, bad := range []string{code, codes[0]} {
		if _, err := auth.CompleteLogin(ctx, email, login.Challenge, bad, "", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal("console credential accepted on web")
		}
	}
	if _, err := auth.CompleteLogin(ctx, email, login.Challenge, webCodes.Codes[0], "", ""); err != nil {
		t.Fatal(err)
	}
	w = begin(email, 200)
	if decodeBudgetFixture[identity.FactorResult](t, w).Secret != "" {
		t.Fatal("leaked active secret")
	}
	proof = consoleCookieValue(t, w, consoleProof)
	verify(proof, code, 401)
	w = verify(proof, codes[0], 200)
	if strings.Contains(w.Header().Get("Set-Cookie"), consoleSession+"=") {
		t.Fatal("recovery bypassed TOTP")
	}
	next := decodeBudgetFixture[identity.FactorResult](t, w).Secret
	proof = consoleCookieValue(t, w, consoleProof)
	w = verify(proof, consoleOTP(t, next, 0), 200)
	send("GET", "/me", token, "", 401)
	token = consoleCookieValue(t, w, consoleSession)
	grant(token, email, "Admin", 403)
	send("DELETE", "/roles/"+owner.user, token, "", 403)
	blockers, err := auth.DeletionStatus(ctx, web)
	if err != nil || !slices.Contains(blockers, "DELETION_LAST_OWNER") {
		t.Fatal("missing last owner blocker", err)
	}
	_, err = f.runtime.Exec(ctx, "UPDATE amuniva.users SET status='CLOSED' WHERE id=$1", owner.user)
	var closeErr *pgconn.PgError
	if !errors.As(err, &closeErr) || closeErr.Code != "AM185" {
		t.Fatal("expected last owner guard", err)
	}
	send("GET", "/roles", token, "", 200)
	send("GET", "/me", token, "", 200)
	grant(token, otherEmail, "Unknown", 400)
	for _, role := range []string{"Support", "Billing", "Viewer", "Admin"} {
		u, address := account()
		grant(token, address, role, 204)
		w = begin(address, 200)
		enroll := decodeBudgetFixture[identity.FactorResult](t, w)
		w = verify(consoleCookieValue(t, w, consoleProof), consoleOTP(t, enroll.Secret, 0), 200)
		member := consoleCookieValue(t, w, consoleSession)
		me := decodeBudgetFixture[platform.Profile](t, send("GET", "/me", member, "", 200))
		expected := []platform.Permission{platform.Self}
		auditStatus := 403
		if role == "Admin" {
			expected = append(expected, platform.Audit)
			auditStatus = 200
		}
		if role != "Viewer" {
			expected = append(expected, platform.Directory)
		}
		if role == "Support" || role == "Admin" {
			expected = append(expected, platform.Support)
		}
		if role == "Admin" {
			expected = append(expected, platform.Moderate, platform.ManageBeta, platform.ManagePlans)
		}
		expected = append(expected, platform.Panel)
		if role != "Viewer" {
			expected = append(expected, platform.Tickets)
		}
		if role == "Admin" || role == "Support" {
			expected = append(expected, platform.ManageTickets)
		}
		if role != "Viewer" {
			expected = append(expected, platform.Payments)
		}
		if role == "Admin" || role == "Billing" {
			expected = append(expected, platform.Refunds)
		}
		if me.Role != role || me.UserID != u.user || !slices.Equal(me.Permissions, expected) {
			t.Fatal("incorrect permissions", role)
		}
		send("GET", "/audit", member, "", auditStatus)
		send("GET", "/roles", member, "", 403)
		grant(member, otherEmail, "Owner", 403)
		send("DELETE", "/roles/"+owner.user, member, "", 403)
		if role == "Viewer" {
			f.check(f.send("POST", deletePath, u.token, "close", deleteBody), 202, "")
			begin(address, 401)
		} else {
			send("DELETE", "/roles/"+u.user, token, "", 204)
			begin(address, 403)
		}
		send("GET", "/me", member, "", 401)
	}
	grant(token, otherEmail, "Admin", 204)
	w = begin(otherEmail, 200)
	otherSecret := decodeBudgetFixture[identity.FactorResult](t, w).Secret
	w = verify(consoleCookieValue(t, w, consoleProof), consoleOTP(t, otherSecret, 0), 200)
	otherToken := consoleCookieValue(t, w, consoleSession)
	pending := consoleCookieValue(t, begin(otherEmail, 200), consoleProof)
	f.check(f.send("POST", "/api/v1/me/password", other.token, "password", `{"currentPassword":"budget-long-test-passphrase","newPassword":"another-test-password"}`), 204, "")
	send("GET", "/me", otherToken, "", 401)
	verify(pending, consoleOTP(t, otherSecret, 1), 401)
	send("POST", "/logout", token, "", 204)
	send("GET", "/me", token, "", 401)
	proof = consoleCookieValue(t, begin(email, 200), consoleProof)
	w = verify(proof, consoleOTP(t, next, 1), 200)
	token = consoleCookieValue(t, w, consoleSession)
	events := decodeBudgetFixture[[]platform.Event](t, send("GET", "/audit", token, "", 200))
	for _, action := range []string{"BOOTSTRAP", "LOGIN", "ENROLL", "RECOVERY", "ASSIGN", "REVOKE", "DEACTIVATE", "LOGOUT"} {
		if !slices.ContainsFunc(events, func(e platform.Event) bool {
			return e.Action == action && e.Actor != "" && e.Target != "" && !e.At.IsZero() && e.Success
		}) {
			t.Error("event missing", action)
		}
	}
	if !slices.ContainsFunc(events, func(e platform.Event) bool { return e.Action == "LOGIN" && !e.Success }) {
		t.Error("login failure missing")
	}
	for _, dbRole := range []string{"DB_TEST_RUNTIME_URL", "DB_TEST_WORKER_URL", "DB_TEST_READONLY_URL"} {
		pool := spaceTestPool(t, dbRole)
		for _, stmt := range []string{"UPDATE amuniva.console_events SET success=false WHERE false", "DELETE FROM amuniva.console_events WHERE false"} {
			_, err := pool.Exec(ctx, stmt)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
				t.Fatal("mutable audit", dbRole)
			}
		}
	}
	// A valid password cannot bypass a console lockout or an expired challenge.
	blocked, address := account()
	grant(token, address, "Support", 204)
	first, err := auth.BeginConsole(ctx, address, consolePassword)
	if err != nil {
		t.Fatal(err)
	}
	f.exec("UPDATE amuniva.console_challenges SET expires_at=now() WHERE user_id=$1", blocked.user)
	if _, err := auth.CompleteConsole(ctx, first.Challenge, consoleOTP(t, first.Secret, 0), ""); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatal("expired challenge")
	}
	first, err = auth.BeginConsole(ctx, address, consolePassword)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if _, err := auth.CompleteConsole(ctx, first.Challenge, "xxxxxx", ""); !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatal("invalid code")
		}
	}
	begin(address, 401)
	deletionAssert(t, f, "SELECT locked_until>now() FROM amuniva.auth_login_throttles WHERE user_id=$1", blocked.user)
	// Two confirmations racing on the same proof produce one session and one enrollment.
	second, address := account()
	grant(token, address, "Admin", 204)
	enrollment, err := auth.BeginConsole(ctx, address, consolePassword)
	if err != nil {
		t.Fatal(err)
	}
	otp := consoleOTP(t, enrollment.Secret, 0)
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := auth.CompleteConsole(ctx, enrollment.Challenge, otp, ""); results <- err }()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, identity.ErrInvalidCredentials) {
		t.Fatal("concurrent confirmation", a, b)
	}
	deletionAssert(t, f, "SELECT count(*)=1 FROM amuniva.user_sessions WHERE user_id=$1 AND kind='CONSOLE' AND mfa_verified_at IS NOT NULL", second.user)
	deletionAssert(t, f, "SELECT count(*)=1 FROM amuniva.console_events WHERE actor_id=$1 AND action='ENROLL'", second.user)
	// Both Owners can authorize before either commits. Only one can remove the other.
	peer, addr := account()
	grant(token, addr, "Owner", 204)
	challenge, err := auth.BeginConsole(ctx, addr, consolePassword)
	if err != nil {
		t.Fatal(err)
	}
	peerSession, err := auth.CompleteConsole(ctx, challenge.Challenge, consoleOTP(t, challenge.Secret, 0), "")
	if err != nil {
		t.Fatal(err)
	}
	service := platform.New(f.runtime)
	actor, err := service.Authorize(ctx, token, platform.Roles)
	if err != nil {
		t.Fatal(err)
	}
	peerActor, err := service.Authorize(ctx, peerSession.Token, platform.Roles)
	if err != nil {
		t.Fatal(err)
	}
	go func() { results <- service.Revoke(ctx, actor, peer.user) }()
	go func() { results <- service.Revoke(ctx, peerActor, owner.user) }()
	a, b = <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, identity.ErrConsoleDenied) {
		t.Fatal("mutual revocation", a, b)
	}
	deletionAssert(t, f, "SELECT count(*)=1 FROM amuniva.console_roles WHERE role='Owner'")
	if request("GET", "/me", token, "", cfg.ConsoleOrigin).Code == 401 {
		token = peerSession.Token
	}
	send("GET", "/me", token, "", 200)
	f.exec("UPDATE amuniva.user_sessions SET idle_expires_at=now()-interval '1 minute' WHERE user_id IN ($1,$2) AND kind='CONSOLE'", owner.user, peer.user)
	send("GET", "/me", token, "", 401)
}

func TestConsoleOwnerRecovery(t *testing.T) {
	ctx := t.Context()
	f := newBudgetFixture(t)
	cfg := contractConfig()
	cfg.TOTPKey = [32]byte{23}
	auth := identity.NewWithTOTP(f.runtime, 0, cfg.TOTPKey)
	service := platform.New(f.runtime)
	account := func() (pgtype.UUID, string) {
		t.Helper()
		u := f.register()
		var id pgtype.UUID
		var email string
		if err := f.owner.QueryRow(ctx, "UPDATE amuniva.users SET email_verified_at=now() WHERE id=$1 RETURNING id,email", u.user).Scan(&id, &email); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := f.owner.Exec(context.Background(), "DELETE FROM amuniva.console_roles WHERE user_id=$1", id); err != nil {
				t.Error(err)
			}
		})
		return id, email
	}
	login := func(email, key string, offset int64) (string, string) {
		t.Helper()
		challenge, err := auth.BeginConsole(ctx, email, consolePassword)
		if err != nil {
			t.Fatal(err)
		}
		if key == "" {
			key = challenge.Secret
		} else if challenge.Secret != "" {
			t.Fatal("recovery cleared an enrolled factor")
		}
		session, err := auth.CompleteConsole(ctx, challenge.Challenge, consoleOTP(t, key, offset), "")
		if err != nil {
			t.Fatal(err)
		}
		return session.Token, key
	}
	old, oldEmail := account()
	next, nextEmail := account()
	other, otherEmail := account()
	check := func(from, to pgtype.UUID, want bool) {
		t.Helper()
		ok, err := db.RecoverConsole(ctx, f.owner, from, to)
		if err != nil || ok != want {
			t.Fatalf("recovery returned %v, want %v: %v", ok, want, err)
		}
	}
	check(old, next, false)
	if err := platform.New(f.owner).Bootstrap(ctx, oldEmail); err != nil {
		t.Fatal(err)
	}
	oldToken, _ := login(oldEmail, "", 0)
	oldActor, err := service.Authorize(ctx, oldToken, platform.Roles)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Assign(ctx, oldActor, nextEmail, "Admin"); err != nil {
		t.Fatal(err)
	}
	nextToken, key := login(nextEmail, "", 0)
	for _, email := range []string{oldEmail, nextEmail} {
		if _, err := auth.BeginConsole(ctx, email, consolePassword); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.RecoverConsole(ctx, f.runtime, old, next)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatal("expected runtime privilege denial", err)
	}
	handler := newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	for _, path := range []string{"/console/api/v1/console-recover", "/console/api/v1/recover", "/api/v1/console-recover"} {
		req := httptest.NewRequest("POST", cfg.ConsoleOrigin+path, nil)
		req.Header.Set("Origin", cfg.ConsoleOrigin)
		req.Header.Set("Cookie", consoleSession+"="+oldToken)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 404 {
			t.Fatalf("unexpected recovery route %s: %d", path, rec.Code)
		}
	}
	check(old, old, false)
	check(next, other, false)
	f.exec("UPDATE amuniva.users SET email_verified_at=NULL WHERE id=$1", other)
	check(old, other, false)
	f.exec("UPDATE amuniva.users SET email_verified_at=now(),status='CLOSED' WHERE id=$1", other)
	check(old, other, false)
	f.exec("UPDATE amuniva.users SET status='ACTIVE' WHERE id=$1", other)
	check(old, next, true)
	check(old, next, false)
	for _, token := range []string{oldToken, nextToken} {
		if _, err := service.Authorize(ctx, token, platform.Self); !errors.Is(err, identity.ErrUnauthenticated) {
			t.Fatal("stale session", err)
		}
	}
	deletionAssert(t, f, "SELECT NOT EXISTS(SELECT FROM amuniva.console_challenges WHERE user_id IN ($1,$2))", old, next)
	deletionAssert(t, f, "SELECT count(*)=2 FROM amuniva.user_sessions WHERE user_id IN ($1,$2) AND kind='USER' AND revoked_at IS NULL", old, next)
	if _, err := auth.BeginConsole(ctx, oldEmail, consolePassword); !errors.Is(err, identity.ErrConsoleDenied) {
		t.Fatal("previous owner still authorized", err)
	}
	nextToken, _ = login(nextEmail, key, 1)
	actor, err := service.Authorize(ctx, nextToken, platform.Roles)
	if err != nil {
		t.Fatal(err)
	}
	history, err := service.Events(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	for action, id := range map[string]pgtype.UUID{"OWNER_GRANTED": next, "OWNER_REMOVED": old} {
		var matches int
		for _, event := range history {
			if event.Action == action && event.Target == id.String() && event.Actor == "CLI" && event.Role == "Owner" && !event.At.IsZero() && event.Success {
				matches++
			}
		}
		if matches != 1 {
			t.Fatal("wrong CLI event count", action, matches)
		}
	}
	if err := service.Assign(ctx, actor, otherEmail, "Owner"); err != nil {
		t.Fatal(err)
	}
	check(next, old, false)

	// Pause account closure between revoking the actor's sessions and firing
	// deactivate_console. The competing role change must wait without holding
	// the advisory lock, then reject the actor after the close commits.
	tx, err := f.runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, "SELECT id FROM amuniva.users WHERE id=$1 FOR NO KEY UPDATE", next); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE amuniva.user_sessions SET revoked_at=clock_timestamp() WHERE user_id=$1 AND revoked_at IS NULL", next); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- service.Assign(ctx, actor, oldEmail, "Admin") }()
	waitForEarmarkBlockers(t, tx, 1)
	if _, err := tx.Exec(ctx, "UPDATE amuniva.users SET status='CLOSED' WHERE id=$1", next); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, identity.ErrConsoleDenied) {
		t.Fatal("closing actor changed a role", err)
	}
	deletionAssert(t, f, "SELECT count(*)=1 AND bool_and(user_id=$1 AND role='Owner') FROM amuniva.console_roles", other)
}
