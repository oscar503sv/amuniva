//go:build integration

package main

import (
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
)

func TestLegalRegistration(t *testing.T) {
	f := newBudgetFixture(t)
	cfg := contractConfig()
	cfg.OpenRegistration = true
	cfg.AllowedOrigin = budgetOrigin
	f.handler = newServer(cfg, slog.New(slog.DiscardHandler), f.runtime).Handler
	email := strings.ToLower(rand.Text()) + "@example.test"
	const path = "/api/v1/auth/register"
	base := fmt.Sprintf(`{"email":%q,"password":"fixture-passphrase"`, email)
	for _, suffix := range []string{`}`, `,"acceptedLegalVersion":false}`, `,"acceptedLegalVersion":"2000-01-01"}`, `,"acceptedLegalVersion":""}`} {
		f.check(f.send("POST", path, "", "", base+suffix), 400, "VALIDATION_FAILED")
	}
	deletionAssert(t, f, "SELECT NOT EXISTS(SELECT FROM amuniva.users WHERE email=$1)", email)
	f.check(f.send("POST", path, "", "", base+`,"acceptedLegalVersion":"`+identity.LegalVersion+`"}`), 202, "")
	deletionAssert(t, f, `SELECT count(*)=1 FROM amuniva.users u JOIN amuniva.legal_acceptances a ON a.user_id=u.id
 WHERE email=$1 AND NOT marketing_emails AND a.source='registration' AND a.text_version=$2 AND u.xmin=a.xmin`, email, identity.LegalVersion)
}

func TestLegalGateRegisteredRoutes(t *testing.T) {
	f := newBudgetFixture(t)
	a, b := f.register(), f.register()
	f.check(f.send("GET", "/api/v1/auth/session", "", "", ""), 401, "UNAUTHENTICATED")
	f.check(f.send("PATCH", localePath, a.token, "", `{"preferredLocale":"en"}`), 200, "")
	f.exec("UPDATE amuniva.legal_acceptances SET text_version='2000-01-01' WHERE user_id=$1", a.user)
	f.exec("DELETE FROM amuniva.legal_acceptances WHERE user_id=$1", b.user)
	mux := &recordingRouter{ServeMux: http.NewServeMux()}
	cfg := contractConfig()
	cfg.AllowedOrigin = budgetOrigin
	registerRoutes(mux, cfg, slog.New(slog.DiscardHandler), f.runtime, time.Now)
	f.handler = mux
	param := regexp.MustCompile(`\{[^}]+\}`)
	const path = "/api/v1/me/legal-acceptance"
	const body = `{"acceptedLegalVersion":"` + identity.LegalVersion + `"}`
	for _, pattern := range mux.patterns {
		scope, ok := routeScope(pattern)
		if !ok {
			t.Fatal(pattern)
		}
		if scope == publicRoute || scope == consoleRoute {
			continue
		}
		switch pattern {
		case "GET /api/v1/auth/session", "POST /api/v1/auth/logout-all", "GET /api/v1/me/totp", "POST /api/v1/me/password", "POST " + path, "GET /api/v1/me/deletion", "POST /api/v1/me/deletion", "POST /api/v1/me/export":
			continue
		}
		t.Run(pattern, func(t *testing.T) {
			method, url, _ := strings.Cut(pattern, " ")
			w := f.send(method, param.ReplaceAllString(url, privacyMissingID), a.token, "fixture", "{}")
			if w.Code != 403 || !strings.Contains(w.Body.String(), "LEGAL_ACCEPTANCE_REQUIRED") {
				t.Fatalf("unexpected response %d", w.Code)
			}
		})
	}
	f.check(f.send("POST", exportPath, a.token, "", proof), 200, "")
	f.check(f.send("POST", "/api/v1/me/password", a.token, "password", `{"currentPassword":"budget-long-test-passphrase","newPassword":"updated-test-password"}`), 204, "")
	closing := f.register()
	f.exec("DELETE FROM amuniva.legal_acceptances WHERE user_id=$1", closing.user)
	f.check(f.send("POST", deletePath, closing.token, "delete", deleteBody), 202, "")
	f.check(sendWithOrigin(f, "POST", path, a.token, "https://other.example.test", "", body), 403, "FORBIDDEN_ORIGIN")
	for _, bad := range []string{"{}", `{"acceptedLegalVersion":"2000-01-01"}`, strings.TrimSuffix(body, "}") + `,"userId":"` + b.user + `"}`} {
		f.check(f.send("POST", path, a.token, "", bad), 400, "VALIDATION_FAILED")
	}
	session := func(u budgetUser, required bool, locale string) {
		w := f.send("GET", "/api/v1/auth/session", u.token, "", "")
		f.check(w, 200, "")
		if !strings.Contains(w.Body.String(), fmt.Sprintf(`"preferredLocale":%q`, locale)) ||
			!strings.Contains(w.Body.String(), fmt.Sprintf(`"legalAcceptanceRequired":%t`, required)) ||
			!strings.Contains(w.Body.String(), identity.LegalVersion) {
			t.Fatal("incorrect version state")
		}
	}
	session(a, true, "en")
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- f.send("POST", path, a.token, "", body).Code }()
	}
	for range 2 {
		if code := <-results; code != 204 {
			t.Errorf("concurrent acceptance returned %d", code)
		}
	}
	session(a, false, "en")
	session(b, true, "es")
	f.check(f.send("GET", "/api/v1/me/profile", a.token, "", ""), 200, "")
	f.check(f.send("GET", "/api/v1/me/profile", b.token, "", ""), 403, "LEGAL_ACCEPTANCE_REQUIRED")
	deletionAssert(t, f, `SELECT count(*)=2 AND count(*) FILTER(WHERE text_version=$2 AND source='renewal')=1 FROM amuniva.legal_acceptances WHERE user_id=$1`, a.user, identity.LegalVersion)

	for _, url := range []string{"/api/v1/me/totp", "/api/v1/me/deletion"} {
		f.check(f.send("GET", url, b.token, "", ""), 200, "")
	}
	// Logout is classified as public because it also accepts an absent cookie.
	// A valid session awaiting acceptance must still be revoked.
	f.check(f.send("POST", "/api/v1/auth/logout", b.token, "", ""), 204, "")
	f.check(f.send("GET", "/api/v1/auth/session", b.token, "", ""), 401, "UNAUTHENTICATED")
	f.check(f.send("POST", path, b.token, "", body), 401, "UNAUTHENTICATED")
}
