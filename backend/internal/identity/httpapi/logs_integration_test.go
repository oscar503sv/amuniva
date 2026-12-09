//go:build integration

package httpapi

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

func TestRealAuthServiceKeepsCredentialsOutOfLogs(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), os.Getenv("DB_TEST_RUNTIME_URL"))
	if err != nil {
		t.Fatalf("could not open test pool: %T", err)
	}
	t.Cleanup(pool.Close)

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })

	mux := http.NewServeMux()
	Register(mux, identity.New(pool, 250*time.Millisecond), logger, Options{RegisterGlobalLimit: 100})
	handler := httpx.Handler(mux, logger, 1<<20)

	var random [8]byte
	rand.Read(random[:])
	email := fmt.Sprintf("log-marker-%x@example.test", random)
	const password = "fixture-log-marker-passphrase"
	const wrong = "fixture-log-marker-incorrect"
	var sessionToken string
	var markers []string
	for _, tc := range []struct {
		operation, secret string
		want              int
	}{
		{"register", password, 202},
		{"register", password, 202},
		{"register", "shortmark", 400},
		{"login", password, 204},
		{"login", wrong, 401},
		{"login", password, 204},
	} {
		body, err := json.Marshal(map[string]string{"email": email, "password": tc.secret})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+tc.operation, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if sessionToken != "" {
			req.Header.Set("Cookie", cookieName+"="+sessionToken)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s returned %d, want %d", tc.operation, w.Code, tc.want)
		}
		if tc.want == 204 {
			result := w.Result()
			cookies := result.Cookies()
			_ = result.Body.Close()
			if len(cookies) != 1 || cookies[0].Value == "" {
				t.Fatal("successful login did not emit a session token")
			}
			if sessionToken != "" {
				if cookies[0].Value == sessionToken {
					t.Fatal("re-login reused the previous token")
				}
				if w := sessionRequest(handler, http.MethodGet, "/api/v1/auth/session", false, cookieName+"="+sessionToken); w.Code != 401 {
					t.Fatalf("old token remained valid after re-login: %d", w.Code)
				}
			}
			sessionToken = cookies[0].Value
			raw, err := base64.RawURLEncoding.DecodeString(sessionToken)
			if err != nil {
				t.Fatal("login did not issue a base64url token")
			}
			hash := sha256.Sum256(raw)
			markers = append(markers, sessionToken, fmt.Sprintf("%x", hash), base64.StdEncoding.EncodeToString(hash[:]))
		}
		if tc.operation == "login" && tc.want == 401 {
			if w := sessionRequest(handler, http.MethodGet, "/api/v1/auth/session", false, cookieName+"="+sessionToken); w.Code != 200 {
				t.Fatalf("failed credentials revoked a valid session: %d", w.Code)
			}
		}
	}
	const sessionPath = "/api/v1/auth/session"
	cookie := cookieName + "=" + sessionToken
	w := sessionRequest(handler, http.MethodGet, sessionPath, false, cookie)
	var payload map[string]string
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &payload) != nil || len(payload) != 2 || payload["userId"] == "" || payload["expiresAt"] == "" {
		t.Fatalf("session returned an unexpected payload: %d", w.Code)
	}
	w = sessionRequest(handler, http.MethodPost, "/api/v1/auth/logout", true, cookie)
	if w.Code != 204 || w.Header().Get("Set-Cookie") != clearingCookie {
		t.Fatalf("logout failed: %d", w.Code)
	}
	w = sessionRequest(handler, http.MethodGet, sessionPath, false, cookie)
	if w.Code != 401 || w.Header().Get("Set-Cookie") != clearingCookie {
		t.Fatalf("logged-out cookie could be replayed: %d", w.Code)
	}
	for _, marker := range append(markers, email, password, wrong, "shortmark") {
		if marker == "" || strings.Contains(logs.String(), marker) {
			t.Fatal("a credential marker was empty or appeared in an authentication log")
		}
	}
}

func TestLoginWithForeignSessionCookiePreservesOtherAccount(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), os.Getenv("DB_TEST_RUNTIME_URL"))
	if err != nil {
		t.Fatalf("could not open test pool: %T", err)
	}
	t.Cleanup(pool.Close)
	service := identity.New(pool, 0)
	var suffix [8]byte
	rand.Read(suffix[:])
	alice := fmt.Sprintf("alice-%x@example.test", suffix)
	bob := fmt.Sprintf("bob-%x@example.test", suffix)
	const password = "fixture-foreign-cookie-passphrase"
	for _, email := range []string{alice, bob} {
		if err := service.Register(t.Context(), email, password); err != nil {
			t.Fatal(err)
		}
	}
	foreign, err := service.Login(t.Context(), bob, password)
	if err != nil {
		t.Fatal(err)
	}
	var aliceID string
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM amuniva.users WHERE email = $1", alice).Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, service, slog.New(slog.DiscardHandler), Options{})
	body := fmt.Sprintf(`{"email":%q,"password":%q}`, alice, password)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Cookie", cookieName+"="+foreign.Token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	response := w.Result()
	defer func() { _ = response.Body.Close() }()
	cookies := response.Cookies()
	if w.Code != http.StatusNoContent || len(cookies) != 1 || cookies[0].Name != cookieName || cookies[0].Value == foreign.Token {
		t.Fatalf("login with foreign cookie failed to issue a new session: %d", w.Code)
	}
	actor, err := service.ValidateSession(t.Context(), cookies[0].Value)
	if err != nil || actor.UserID() != aliceID {
		t.Fatalf("new session does not authenticate the account that logged in: %v", err)
	}
	if _, err := service.ValidateSession(t.Context(), foreign.Token); err != nil {
		t.Fatalf("foreign session ceased to be valid: %v", err)
	}
}
