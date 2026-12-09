//go:build integration

package httpapi

import (
	"bytes"
	"crypto/rand"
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
	for _, tc := range []struct {
		operation, secret string
		want              int
	}{
		{"register", password, 202},
		{"register", password, 202},
		{"register", "shortmark", 400},
		{"login", password, 204},
		{"login", wrong, 401},
	} {
		body, err := json.Marshal(map[string]string{"email": email, "password": tc.secret})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+tc.operation, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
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
			sessionToken = cookies[0].Value
		}
	}
	for _, marker := range []string{email, password, wrong, "shortmark", sessionToken} {
		if marker == "" || strings.Contains(logs.String(), marker) {
			t.Fatal("a credential marker was empty or appeared in an authentication log")
		}
	}
}
