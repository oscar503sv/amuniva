//go:build integration

package main

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/config"
)

type auditEvent struct {
	action, resourceType, actorID, resourceID, spaceID, requestID string
	occurredAt                                                    time.Time
}

type auditTestEnv struct {
	handler http.Handler
	runtime *pgxpool.Pool
	service *identity.Service
}

func newAuditTestEnv(t *testing.T) *auditTestEnv {
	t.Helper()
	runtime := spaceTestPool(t, "DB_TEST_RUNTIME_URL")
	const origin = "https://amuniva.example.test"
	return &auditTestEnv{
		handler: newServer(config.API{AllowedOrigin: origin, MaxBodyBytes: 1 << 20},
			slog.New(slog.DiscardHandler), runtime).Handler,
		runtime: runtime,
		service: identity.New(runtime, 0),
	}
}

func (e *auditTestEnv) register(t *testing.T) (email, userID, token string) {
	t.Helper()
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	email = "audit-" + hex.EncodeToString(random[:]) + "@example.test"
	const password = "fixture-long-passphrase"
	if err := e.service.Register(t.Context(), email, password); err != nil {
		t.Fatal(err)
	}
	session, err := e.service.Login(t.Context(), email, password)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.runtime.QueryRow(t.Context(), `SELECT id::text FROM amuniva.users WHERE email = $1`,
		email).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	return email, userID, session.Token
}

func (e *auditTestEnv) patch(t *testing.T, token, body, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/me/profile", strings.NewReader(body))
	r.Header.Set("Origin", "https://amuniva.example.test")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "__Host-amuniva_session="+token)
	if requestID != "" {
		r.Header.Set("X-Request-ID", requestID)
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}

func (e *auditTestEnv) events(t *testing.T, resourceID string) []auditEvent {
	t.Helper()
	rows, err := e.runtime.Query(t.Context(), `
		SELECT action, resource_type, actor_user_id::text, resource_id::text,
		       coalesce(space_id::text, ''), coalesce(request_id, ''), occurred_at
		FROM amuniva.audit_events
		WHERE resource_id = $1::uuid
		ORDER BY id`, resourceID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var events []auditEvent
	for rows.Next() {
		var event auditEvent
		if err := rows.Scan(&event.action, &event.resourceType, &event.actorID, &event.resourceID,
			&event.spaceID, &event.requestID, &event.occurredAt); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return events
}

func TestAuditEventsForProfileChanges(t *testing.T) {
	env := newAuditTestEnv(t)

	t.Run("solo displayName cambia", func(t *testing.T) {
		_, userID, token := env.register(t)
		var random [8]byte
		rand.Read(random[:])
		requestID := "audit-name-" + hex.EncodeToString(random[:])
		name := "AuditName-" + hex.EncodeToString(random[:])
		w := env.patch(t, token, `{"displayName":"`+name+`"}`, requestID)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body)
		}
		if got := w.Header().Get("X-Request-ID"); got != requestID {
			t.Fatalf("X-Request-ID = %q, want %q", got, requestID)
		}
		events := env.events(t, userID)
		if len(events) != 1 {
			t.Fatalf("eventos = %d, want 1: %+v", len(events), events)
		}
		got := events[0]
		if got.action != "PROFILE_DISPLAY_NAME_CHANGED" || got.resourceType != "USER" ||
			got.actorID != userID || got.resourceID != userID || got.spaceID != "" ||
			got.requestID != requestID || got.occurredAt.IsZero() {
			t.Fatalf("evento inesperado: %+v", got)
		}
	})

	t.Run("displayName null sobre nombre guardado", func(t *testing.T) {
		_, userID, token := env.register(t)
		var random [8]byte
		rand.Read(random[:])
		stored := "StoredName-" + hex.EncodeToString(random[:])
		if w := env.patch(t, token, `{"displayName":"`+stored+`"}`, ""); w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body)
		}
		if events := env.events(t, userID); len(events) != 1 || events[0].action != "PROFILE_DISPLAY_NAME_CHANGED" {
			t.Fatalf("eventos tras asignar nombre = %+v", events)
		}

		if w := env.patch(t, token, `{"displayName":null}`, ""); w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body)
		}
		events := env.events(t, userID)
		if len(events) != 2 || events[1].action != "PROFILE_DISPLAY_NAME_CHANGED" {
			t.Fatalf("eventos tras borrar nombre = %+v", events)
		}

		// Ya es NULL: repetir el PATCH no debe producir otro evento.
		if w := env.patch(t, token, `{"displayName":null}`, ""); w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body)
		}
		if events := env.events(t, userID); len(events) != 2 {
			t.Fatalf("eventos tras repetir null = %+v", events)
		}
	})

	t.Run("los tres campos cambian", func(t *testing.T) {
		email, userID, token := env.register(t)
		var random [8]byte
		rand.Read(random[:])
		name := "AuditMarker-" + hex.EncodeToString(random[:])
		const zone = "Pacific/Chatham"
		w := env.patch(t, token,
			`{"displayName":"`+name+`","preferredLocale":"en","timeZone":"`+zone+`"}`, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", w.Code, w.Body)
		}
		requestID := w.Header().Get("X-Request-ID")
		events := env.events(t, userID)
		if len(events) != 3 {
			t.Fatalf("eventos = %d, want 3: %+v", len(events), events)
		}
		var actions []string
		for _, event := range events {
			actions = append(actions, event.action)
			if event.resourceType != "USER" || event.actorID != userID || event.resourceID != userID ||
				event.spaceID != "" || event.requestID != requestID {
				t.Fatalf("evento inesperado: %+v", event)
			}
		}
		slices.Sort(actions)
		want := []string{"PROFILE_DISPLAY_NAME_CHANGED", "PROFILE_LOCALE_CHANGED", "PROFILE_TIME_ZONE_CHANGED"}
		if !slices.Equal(actions, want) {
			t.Fatalf("acciones = %v, want %v", actions, want)
		}

		// Marcador: ningún valor del perfil (nombre, zona o email) aparece en
		// ninguna columna de audit_events, incluida una futura columna añadida.
		for _, marker := range []string{name, zone, email} {
			var hits int64
			if err := env.runtime.QueryRow(t.Context(), `
				SELECT count(*) FROM amuniva.audit_events a
				WHERE strpos(row_to_json(a)::text, $1) > 0`, marker).Scan(&hits); err != nil {
				t.Fatal(err)
			}
			if hits != 0 {
				t.Fatalf("audit_events contiene el valor sensible %q en %d filas", marker, hits)
			}
		}
	})

	t.Run("sin cambios reales no hay evento", func(t *testing.T) {
		_, userID, token := env.register(t)
		for range 2 {
			w := env.patch(t, token,
				`{"displayName":null,"preferredLocale":"es","timeZone":"America/El_Salvador"}`, "")
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", w.Code, w.Body)
			}
		}
		if events := env.events(t, userID); len(events) != 0 {
			t.Fatalf("eventos = %d, want 0: %+v", len(events), events)
		}
	})

	t.Run("fallo de validación no escribe auditoría", func(t *testing.T) {
		_, userID, token := env.register(t)
		for _, body := range []string{`{"preferredLocale":"fr"}`, `{"timeZone":"Local"}`, `{}`} {
			if w := env.patch(t, token, body, ""); w.Code != http.StatusBadRequest {
				t.Fatalf("body %s: status = %d, want 400", body, w.Code)
			}
		}
		if events := env.events(t, userID); len(events) != 0 {
			t.Fatalf("eventos = %d, want 0: %+v", len(events), events)
		}
	})
}
