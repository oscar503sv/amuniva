package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type authorizedSession struct{}

func (authorizedSession) ValidateSession(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, nil
}

type authorizeFunc func(context.Context, identity.Principal, pgtype.UUID) (spaces.AuthorizedSpace, error)

func (f authorizeFunc) Authorize(ctx context.Context, principal identity.Principal, id pgtype.UUID) (spaces.AuthorizedSpace, error) {
	return f(ctx, principal, id)
}

func TestRequireSpace(t *testing.T) {
	const canonicalID = "01234567-89ab-7def-8123-456789abcdef"
	var notFound *httptest.ResponseRecorder
	for _, tc := range []struct {
		name, id, code string
		err            error
		status, calls  int
	}{
		{"nonexistent", canonicalID, "NOT_FOUND", spaces.ErrSpaceNotFound, 404, 1},
		{"nonmember", canonicalID, "NOT_FOUND", spaces.ErrSpaceNotFound, 404, 1},
		{"malformed", "invalid", "NOT_FOUND", nil, 404, 0},
		{"uppercase", strings.ToUpper(canonicalID), "NOT_FOUND", nil, 404, 0},
		{"misplaced hyphens", strings.Replace(canonicalID, "-8", "8-", 1), "NOT_FOUND", nil, 404, 0},
		{"unavailable", canonicalID, "AUTH_UNAVAILABLE", errors.New("database error for " + canonicalID), 503, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			svc := authorizeFunc(func(_ context.Context, _ identity.Principal, id pgtype.UUID) (spaces.AuthorizedSpace, error) {
				calls++
				if id.String() != tc.id {
					t.Errorf("unexpected UUID: %s", id)
				}
				return spaces.AuthorizedSpace{}, tc.err
			})
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected downstream call") })
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, nil))
			handler := identityhttp.RequireSession(authorizedSession{}, logger, RequireSpace(svc, logger)(next))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/spaces/"+tc.id, nil)
			req.SetPathValue("spaceId", tc.id)
			req.Header.Set("Cookie", "__Host-amuniva_session=fixture")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			if w.Code != tc.status || calls != tc.calls || !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, calls, w.Body)
			}
			if tc.status == 503 {
				want := fmt.Sprintf("level=WARN msg=%q error_type=%T", "space authorization unavailable", tc.err)
				if !strings.HasSuffix(logs.String(), want+"\n") || strings.Contains(logs.String(), canonicalID) {
					t.Fatalf("unexpected warning: %q", logs.String())
				}
			}
			if tc.status == 404 {
				if logs.Len() != 0 {
					t.Fatal("404 emitted an authorization diagnostic")
				}
				if notFound == nil {
					notFound = w
				}
				if w.Body.String() != notFound.Body.String() || !reflect.DeepEqual(w.Header(), notFound.Header()) {
					t.Fatal("404 responses differ")
				}
			}
		})
	}
}

func TestSpaceMiddlewareFailsClosedWithoutContext(t *testing.T) {
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected downstream call") })
	const id = "01234567-89ab-7def-8123-456789abcdef"
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	for _, tc := range []struct {
		handler http.Handler
		message string
	}{
		{RequireSpace(nil, logger)(next), "space authorization missing principal"},
		{RequireSpaceRole(logger, spaces.RoleAdmin)(next), "space role check missing authorized space"},
	} {
		logs.Reset()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/spaces/"+id, nil)
		req.SetPathValue("spaceId", id)
		tc.handler.ServeHTTP(w, req)
		if w.Code != 500 || !strings.Contains(w.Body.String(), `"code":"INTERNAL_ERROR"`) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body)
		}
		want := fmt.Sprintf("level=ERROR msg=%q\n", tc.message)
		if !strings.HasSuffix(logs.String(), want) || strings.Contains(logs.String(), id) {
			t.Fatalf("unexpected wiring error log: %q", logs.String())
		}
	}
}
