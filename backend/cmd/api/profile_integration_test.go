//go:build integration

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

func TestProfileRoutes(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	migrator := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	const origin = "https://amuniva.example.test"
	handler := newServer(config.API{AllowedOrigin: origin, MaxBodyBytes: 1 << 20}, slog.New(slog.DiscardHandler), runtime).Handler
	service := identity.New(runtime, 0)
	register := func() (email, id, token string) {
		t.Helper()
		var random [12]byte
		rand.Read(random[:])
		email = fmt.Sprintf("profile-%x@example.test", random)
		const password = "fixture-long-passphrase"
		if err := service.Register(t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
			t.Fatal(err)
		}
		session, err := service.Login(t.Context(), email, password)
		if err != nil {
			t.Fatal(err)
		}
		if err := runtime.QueryRow(t.Context(), "SELECT id::text FROM amuniva.users WHERE email = $1", email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return email, id, session.Token
	}
	emailA, a, tokenA := register()
	emailB, b, tokenB := register()
	var household string
	if err := migrator.QueryRow(t.Context(), `INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Hogar') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(t.Context(), "INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", household, a); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(t.Context(), `INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN'), ($1, 'HOUSEHOLD', $3, 'MEMBER')`, household, a, b); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var result string
		if err := runtime.QueryRow(t.Context(), `SELECT jsonb_build_array(
			(SELECT jsonb_agg(to_jsonb(s) ORDER BY id) FROM amuniva.spaces s
			 WHERE s.personal_owner_user_id IN ($1, $2) OR s.id = $3),
			(SELECT jsonb_agg(to_jsonb(m) ORDER BY space_id, user_id) FROM amuniva.space_memberships m
			 WHERE m.user_id IN ($1, $2))
		)::text`, a, b, household).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := snapshot()
	request := func(method, token, requestOrigin, body string, status int, code string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1/me/profile", strings.NewReader(body))
		r.Header.Set("Origin", requestOrigin)
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Cookie", "__Host-amuniva_session="+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s got status %d, want %d, cache control %q", method, w.Code, status, w.Header().Get("Cache-Control"))
		}
		if code != "" && !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("%s expected error code %s", method, code)
		}
		return w
	}
	checkProfile := func(w *httptest.ResponseRecorder, email, locale, zone string, name *string) {
		t.Helper()
		var got identity.Profile
		var fields map[string]json.RawMessage
		if json.Unmarshal(w.Body.Bytes(), &fields) != nil || len(fields) != 12 || string(fields["marketingEmails"]) != "false" || string(fields["householdEmails"]) != "true" || string(fields["emailVerified"]) != "false" ||
			string(fields["avatarIcon"]) != "null" || string(fields["avatarColor"]) != "null" ||
			string(fields["weekStart"]) != `"MONDAY"` || string(fields["hideAmountsByDefault"]) != "false" ||
			fields["displayName"] == nil || fields["remindersEnabled"] == nil ||
			string(fields["remindersEnabled"]) != "true" || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatal("unexpected profile shape")
		}
		if got.Email != email || got.PreferredLocale != locale || got.TimeZone != zone ||
			(name == nil && (got.DisplayName != nil || string(fields["displayName"]) != "null")) ||
			(name != nil && (got.DisplayName == nil || *got.DisplayName != *name)) {
			t.Fatal("unexpected profile values")
		}
	}

	const defaultZone = "America/El_Salvador"
	checkProfile(request("GET", tokenA, "", "", 200, ""), emailA, "es", defaultZone, nil)
	name := "José"
	checkProfile(request("PATCH", tokenA, origin, `{"displayName":" Jose\u0301 "}`, 200, ""), emailA, "es", defaultZone, &name)
	checkProfile(request("PATCH", tokenA, origin, `{"preferredLocale":"en"}`, 200, ""), emailA, "en", defaultZone, &name)
	checkProfile(request("PATCH", tokenA, origin, `{"timeZone":"Europe/Madrid"}`, 200, ""), emailA, "en", "Europe/Madrid", &name)
	checkProfile(request("GET", tokenA, "", "", 200, ""), emailA, "en", "Europe/Madrid", &name)
	checkProfile(request("PATCH", tokenA, origin, `{"displayName":null}`, 200, ""), emailA, "en", "Europe/Madrid", nil)
	disabled := request("PATCH", tokenA, origin, `{"remindersEnabled":false}`, 200, "")
	var prefFields map[string]json.RawMessage
	if json.Unmarshal(disabled.Body.Bytes(), &prefFields) != nil || string(prefFields["remindersEnabled"]) != "false" {
		t.Fatal("remindersEnabled was not disabled")
	}
	request("PATCH", tokenA, origin, `{"remindersEnabled":null}`, 400, "VALIDATION_FAILED")
	request("PATCH", tokenA, origin, `{"remindersEnabled":"yes"}`, 400, "VALIDATION_FAILED")
	var audits int
	countAudits := func() int {
		t.Helper()
		if err := runtime.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.audit_events
		WHERE actor_user_id = $1 AND action = 'PROFILE_CHANGED'`, a).Scan(&audits); err != nil {
			t.Fatal(err)
		}
		return audits
	}
	beforeReEnable := countAudits()
	if beforeReEnable != 5 {
		t.Fatalf("profile audits = %d, want 5", beforeReEnable)
	}
	reEnabled := request("PATCH", tokenA, origin, `{"remindersEnabled":true}`, 200, "")
	if json.Unmarshal(reEnabled.Body.Bytes(), &prefFields) != nil || string(prefFields["remindersEnabled"]) != "true" {
		t.Fatal("remindersEnabled was not re-enabled")
	}
	if countAudits() != beforeReEnable+1 {
		t.Fatal("expected one event after enabling reminders")
	}

	const preferences = `{"avatarIcon":"owl","avatarColor":"plum","weekStart":"SUNDAY","hideAmountsByDefault":true}`
	checkPreferences := func(w *httptest.ResponseRecorder) {
		t.Helper()
		var got identity.Profile
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.AvatarIcon == nil || *got.AvatarIcon != "owl" || got.AvatarColor == nil ||
			*got.AvatarColor != "plum" || got.WeekStart != "SUNDAY" || !got.HideAmountsByDefault {
			t.Fatal("expected saved profile preferences")
		}
	}
	beforePreferences := countAudits()
	checkPreferences(request("PATCH", tokenA, origin, preferences, 200, ""))
	checkPreferences(request("GET", tokenA, "", "", 200, ""))
	checkPreferences(request("PATCH", tokenA, origin, preferences, 200, ""))
	for _, field := range []string{"avatarIcon", "avatarColor", "weekStart"} {
		w := request("PATCH", tokenA, origin, fmt.Sprintf(`{%q:"invalid"}`, field), 400, "VALIDATION_FAILED")
		if !strings.Contains(w.Body.String(), fmt.Sprintf(`"fields":[%q]`, field)) {
			t.Fatalf("expected validation field %s", field)
		}
	}
	if countAudits() != beforePreferences+1 {
		t.Fatal("expected one event for a change across multiple fields")
	}
	checkProfile(request("PATCH", tokenA, origin,
		`{"avatarIcon":null,"avatarColor":null,"weekStart":"MONDAY","hideAmountsByDefault":false}`,
		200, ""), emailA, "en", "Europe/Madrid", nil)

	request("PATCH", tokenA, "https://other.example.test", `{"preferredLocale":"es"}`, 403, "FORBIDDEN_ORIGIN")
	request("PATCH", tokenA, origin, fmt.Sprintf(`{"userId":%q,"preferredLocale":"es"}`, b), 400, "VALIDATION_FAILED")
	checkProfile(request("GET", tokenB, "", "", 200, ""), emailB, "es", defaultZone, nil)

	for _, invalid := range []string{"", " Ana", "Ana ", strings.Repeat("😀", 61)} {
		_, err := runtime.Exec(t.Context(), "INSERT INTO amuniva.users (email, display_name) VALUES ($1, $2)", "invalid-"+emailA, invalid)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "users_display_name_check" {
			t.Fatal("expected users_display_name_check to reject direct runtime insertion")
		}
	}
	checkProfile(request("GET", tokenA, "", "", 200, ""), emailA, "en", "Europe/Madrid", nil)
	request("PATCH", tokenA, origin, fmt.Sprintf(`{"userId":%q,"marketingEmails":true}`, b), 400, "VALIDATION_FAILED")
	for _, bad := range []string{`{"householdEmails":null}`, `{"marketingEmails":1}`, `{"marketingEmails":true,"marketingEmails":false}`, `{"securityEmails":false}`} {
		request("PATCH", tokenA, origin, bad, 400, "VALIDATION_FAILED")
	}
	for range 2 {
		request("PATCH", tokenA, origin, `{"householdEmails":false,"marketingEmails":true}`, 200, "")
	}
	var updated identity.Profile
	if json.Unmarshal(request("GET", tokenA, "", "", 200, "").Body.Bytes(), &updated) != nil || !updated.MarketingEmails || updated.HouseholdEmails {
		t.Fatal("preferences not saved")
	}
	checkProfile(request("GET", tokenB, "", "", 200, ""), emailB, "es", defaultZone, nil)
	var records int
	if err := migrator.QueryRow(t.Context(), `SELECT count(*) FROM amuniva.marketing_consent_events WHERE user_id=$1 AND granted AND source='profile' AND text_version='profile-v1' AND recorded_at IS NOT NULL`, a).Scan(&records); err != nil || records != 1 {
		t.Fatal("missing or duplicate consent evidence")
	}
	if snapshot() != before {
		t.Fatal("profile update changed spaces or memberships")
	}

	actor, err := service.ValidateSession(t.Context(), tokenA)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Logout(t.Context(), actor); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", tokenA} {
		request("GET", token, "", "", 401, "UNAUTHENTICATED")
		request("PATCH", token, origin, `{"preferredLocale":"es"}`, 401, "UNAUTHENTICATED")
	}
}
