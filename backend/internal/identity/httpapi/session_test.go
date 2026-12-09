package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
)

const clearingCookie = "__Host-amuniva_session=; Path=/; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Max-Age=0; HttpOnly; Secure; SameSite=Lax"

type fakeSessions struct {
	fakeService
	validations, revocations int
	err                      error
}

func (s *fakeSessions) ValidateSession(_ context.Context, raw string) (identity.Principal, error) {
	s.validations++
	if s.err != nil {
		return identity.Principal{}, s.err
	}
	if (raw != "fixture" && raw != "other-fixture") || s.revocations == 2 || (s.revocations == 1 && raw == "fixture") {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	return identity.Principal{}, nil
}

func (s *fakeSessions) Logout(context.Context, identity.Principal) error {
	s.revocations++
	return nil
}

func (s *fakeSessions) LogoutAll(context.Context, identity.Principal) error {
	s.revocations = 2
	return nil
}

func sessionRequest(handler http.Handler, method, path string, sameOrigin bool, cookies ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for _, cookie := range cookies {
		req.Header.Add("Cookie", cookie)
	}
	req.Header.Set("Authorization", "Bearer fixture")
	if sameOrigin {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestRequireSessionCookieSelection(t *testing.T) {
	const valid = cookieName + "=fixture"
	for _, tc := range []struct {
		name                string
		cookies             []string
		status, validations int
		clear               bool
	}{
		{"missing", nil, 401, 0, false},
		{"other cookie", []string{"session=fixture"}, 401, 0, false},
		{"empty", []string{cookieName + "="}, 401, 0, true},
		{"duplicate", []string{valid + "; " + valid}, 401, 0, true},
		{"malformed duplicate", []string{valid, cookieName + "=\"bad"}, 401, 0, true},
		{"invalid", []string{cookieName + "=invalid"}, 401, 1, true},
		{"valid", []string{"other=ignore; " + valid}, 204, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &fakeSessions{}
			handler := RequireSession(service, slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, ok := PrincipalFromContext(r.Context()); !ok {
					t.Error("principal missing from context")
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			w := sessionRequest(handler, http.MethodGet, "/", false, tc.cookies...)
			var wantCookie string
			if tc.clear {
				wantCookie = clearingCookie
			}
			if w.Code != tc.status || service.validations != tc.validations || w.Header().Get("Set-Cookie") != wantCookie ||
				w.Header().Get("Cache-Control") != "no-store" || (tc.status == 401 && !strings.Contains(w.Body.String(), "UNAUTHENTICATED")) {
				t.Fatalf("unexpected auth result: status %d, validations %d", w.Code, service.validations)
			}
		})
	}
}

func TestLogoutRoutes(t *testing.T) {
	for _, route := range []string{"logout", "logout-all"} {
		t.Run(route, func(t *testing.T) {
			service := &fakeSessions{}
			mux := http.NewServeMux()
			Register(mux, service, slog.New(slog.DiscardHandler), Options{})
			path := "/api/v1/auth/" + route
			const current = cookieName + "=fixture"
			const other = cookieName + "=other-fixture"
			w := sessionRequest(mux, http.MethodPost, path, false, current)
			if w.Code != 403 || service.validations != 0 || w.Header().Get("Set-Cookie") != "" {
				t.Fatal("cross-origin logout reached authentication")
			}
			w = sessionRequest(mux, http.MethodPost, path, true, current)
			if w.Code != 204 || w.Header().Get("Set-Cookie") != clearingCookie || w.Body.Len() != 0 {
				t.Fatalf("logout response: %d", w.Code)
			}
			w = sessionRequest(mux, http.MethodGet, "/api/v1/auth/session", false, current)
			if w.Code != 401 || w.Header().Get("Set-Cookie") != clearingCookie {
				t.Fatal("revoked cookie was accepted")
			}
			wantOther, wantRetry := 200, 204
			if route == "logout-all" {
				wantOther, wantRetry = 401, 401
			}
			if w := sessionRequest(mux, http.MethodGet, "/api/v1/auth/session", false, other); w.Code != wantOther {
				t.Fatalf("other session returned %d", w.Code)
			}
			if w := sessionRequest(mux, http.MethodPost, path, true, current); w.Code != wantRetry || w.Header().Get("Set-Cookie") != clearingCookie {
				t.Fatalf("logout retry returned %d", w.Code)
			}
		})
	}
}

func TestLogoutUnavailablePreservesCookie(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, &fakeSessions{err: errors.New("fixture database error")}, slog.New(slog.DiscardHandler), Options{})
	w := sessionRequest(mux, http.MethodPost, "/api/v1/auth/logout", true, cookieName+"=fixture")
	if w.Code != 503 || w.Header().Get("Set-Cookie") != "" || !strings.Contains(w.Body.String(), "AUTH_UNAVAILABLE") {
		t.Fatalf("unexpected response when revocation cannot be confirmed: %d", w.Code)
	}
}

func TestMalformedSessionCookieReturnsUnauthorizedWithoutDatabase(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, identity.New(nil, 0), slog.New(slog.DiscardHandler), Options{})
	for _, value := range []string{
		strings.Repeat("A", 42),
		strings.Repeat("A", 42) + "+",
		strings.Repeat("A", 43) + "=",
	} {
		w := sessionRequest(mux, http.MethodGet, "/api/v1/auth/session", false, cookieName+"="+value)
		if w.Code != 401 || w.Header().Get("Set-Cookie") != clearingCookie || !strings.Contains(w.Body.String(), "UNAUTHENTICATED") {
			t.Fatalf("unexpected response to malformed cookie: %d", w.Code)
		}
	}
}
