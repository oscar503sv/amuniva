//go:build integration

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
)

func TestSpaceRoutes(t *testing.T) {
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	migrator := spaceTestPool(t, "DB_TEST_MIGRATE_URL")
	logger := slog.New(slog.DiscardHandler)
	handler := newServer(config.API{MaxBodyBytes: 1 << 20}, logger, runtime).Handler
	sessions := identity.New(runtime, 50*time.Millisecond)

	register := func() (user, personal, token string) {
		t.Helper()
		const password = "fixture-long-passphrase"
		var random [12]byte
		rand.Read(random[:])
		email := fmt.Sprintf("spaces-%x@example.test", random)
		if err := sessions.Register(t.Context(), email, password, identity.LegalVersion, identity.RegistrationAccess{Open: true}); err != nil {
			t.Fatal(err)
		}
		session, err := sessions.Login(t.Context(), email, password)
		if err != nil {
			t.Fatal(err)
		}
		err = runtime.QueryRow(t.Context(), `SELECT u.id::text, s.id::text FROM amuniva.users u
			JOIN amuniva.spaces s ON s.personal_owner_user_id = u.id WHERE u.email = $1`, email).Scan(&user, &personal)
		if err != nil {
			t.Fatal(err)
		}
		return user, personal, session.Token
	}
	a, personalA, tokenA := register()
	b, personalB, tokenB := register()
	var household string
	if err := migrator.QueryRow(t.Context(), `INSERT INTO amuniva.spaces (kind, currency_code, name)
		VALUES ('HOUSEHOLD', 'USD', 'Hogar') RETURNING id::text`).Scan(&household); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := migrator.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO amuniva.households (space_id, created_by_user_id) VALUES ($1, $2)", household, a)
	exec(`INSERT INTO amuniva.space_memberships (space_id, space_kind, user_id, role)
		VALUES ($1, 'HOUSEHOLD', $2, 'ADMIN'), ($1, 'HOUSEHOLD', $3, 'MEMBER')`, household, a, b)

	const base = "/api/v1/spaces"
	request := func(handler http.Handler, path, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("X-Request-ID", "space-fixture")
		if token != "" {
			r.Header.Set("Cookie", "__Host-amuniva_session="+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status=%d want=%d headers=%v", w.Code, status, w.Header().Get("Cache-Control"))
		}
		return w
	}
	personal := func(id string) map[string]string {
		return map[string]string{"id": id, "kind": "PERSONAL", "name": "Espacio personal", "currencyCode": "USD", "role": "OWNER"}
	}
	shared := func(role string) map[string]string {
		return map[string]string{"id": household, "kind": "HOUSEHOLD", "name": "Hogar", "currencyCode": "USD", "role": role}
	}
	for _, tc := range []struct {
		id, token string
		want      map[string]string
	}{
		{personalA, tokenA, personal(personalA)},
		{household, tokenA, shared("ADMIN")},
		{household, tokenB, shared("MEMBER")},
	} {
		w := request(handler, base+"/"+tc.id, tc.token, 200)
		var got map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("unexpected detail fields: %v", err)
		}
	}
	list := func(want ...map[string]string) {
		t.Helper()
		w := request(handler, base, tokenB, 200)
		var got []map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("unexpected list: got %d spaces, wanted %d (%v)", len(got), len(want), err)
		}
	}
	list(personal(personalB), shared("MEMBER"))

	missing := request(handler, base+"/00000000-0000-0000-0000-000000000000", tokenB, 404)
	uniform := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Body.String() != missing.Body.String() || !reflect.DeepEqual(w.Header(), missing.Header()) ||
			!strings.Contains(w.Body.String(), `"code":"NOT_FOUND"`) {
			t.Fatal("404 responses differ")
		}
	}
	uniform(request(handler, base+"/malformed", tokenB, 404))
	uniform(request(handler, base+"/"+personalA, tokenB, 404))

	roleMux := http.NewServeMux()
	roleMux.Handle("GET "+base+"/{spaceId}", identityhttp.RequireSession(sessions, logger,
		spaceshttp.RequireSpace(spaces.New(runtime), logger)(spaceshttp.RequireSpaceRole(logger, spaces.RoleAdmin)(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				grant, ok := spaceshttp.AuthorizedSpaceFromContext(r.Context())
				if !ok || grant.ActorUserID().String() != a || grant.SpaceID().String() != household ||
					grant.Kind() != spaces.KindHousehold || grant.Role() != spaces.RoleAdmin {
					t.Error("unexpected authorized space")
				}
				w.WriteHeader(http.StatusNoContent)
			}),
		)),
	))
	request(roleMux, base+"/"+household, tokenA, 204)
	request(roleMux, base+"/"+personalA, tokenB, 404)
	if w := request(roleMux, base+"/"+household, tokenB, 403); !strings.Contains(w.Body.String(), `"code":"FORBIDDEN"`) {
		t.Fatal("role denial did not return FORBIDDEN")
	}

	for _, status := range []string{"LEFT", "REMOVED"} {
		exec("UPDATE amuniva.space_memberships SET status = $1, left_at = now() WHERE space_id = $2 AND user_id = $3", status, household, b)
		uniform(request(handler, base+"/"+household, tokenB, 404))
		list(personal(personalB))
	}

	actor, err := sessions.ValidateSession(t.Context(), tokenA)
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.Logout(t.Context(), actor); err != nil {
		t.Fatal(err)
	}

	var expired [32]byte
	rand.Read(expired[:])
	hash := sha256.Sum256(expired[:])
	exec(`INSERT INTO amuniva.user_sessions
		(user_id, token_hash, kind, created_at, last_seen_at, idle_expires_at, absolute_expires_at)
		VALUES ($1, $2, 'USER', now() - interval '2 days', now() - interval '2 days',
		        now() - interval '1 day', now() - interval '1 hour')`, a, hash[:])
	for _, token := range []string{"", tokenA, base64.RawURLEncoding.EncodeToString(expired[:])} {
		for _, path := range []string{base, base + "/" + personalA} {
			if w := request(handler, path, token, 401); !strings.Contains(w.Body.String(), `"code":"UNAUTHENTICATED"`) {
				t.Fatal("session denial did not return UNAUTHENTICATED")
			}
		}
	}
}

func spaceTestPool(t *testing.T, variable string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), os.Getenv(variable))
	if err != nil {
		t.Fatalf("could not open %s: %T", variable, err)
	}
	t.Cleanup(pool.Close)
	return pool
}
