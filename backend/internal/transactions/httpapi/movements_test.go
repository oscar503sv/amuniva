package httpapi

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestMovementCursor(t *testing.T) {
	codec := newCursorCodec()
	space := transactions.ParseID("01980000-0000-7000-8000-000000000000")
	id := transactions.ParseID("01980001-0000-7000-8000-000000000000")
	encoded := codec.encode(space, id)
	if got, ok := codec.decode(space, encoded); !ok || got != id {
		t.Fatal("cursor did not round trip")
	}
	tampered := "A" + encoded[1:]
	if tampered == encoded {
		tampered = "B" + encoded[1:]
	}
	for _, value := range []string{"", encoded + "=", tampered, strings.Repeat("!", len(encoded))} {
		if _, ok := codec.decode(space, value); ok {
			t.Errorf("accepted invalid cursor %q", value)
		}
	}
	if _, ok := codec.decode(id, encoded); ok {
		t.Fatal("accepted a cursor from another space")
	}
	h := movementHandlers{cursors: codec}
	if limit, got, err := h.page(url.Values{"limit": {"100"}, "cursor": {encoded}}, space); err != nil || got != id || limit != 100 {
		t.Fatalf("invalid page: %d %v %v", limit, got, err)
	}
}

func TestMovementStrictJSON(t *testing.T) {
	for _, body := range []string{
		`null`, `[]`, `{"type":"INCOME","type":"EXPENSE"}`, `{"Type":"INCOME"}`, `{"extra":1}`,
		`{"description":null}`, `{"categoryId":null}`, `{"amount":1}`, `{}{}`,
		strings.Repeat(" ", 8<<10) + "{}",
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if err := httpx.DecodeStrictJSON(httptest.NewRecorder(), req, &transactions.CreateMovement{}, false); err == nil {
			t.Errorf("accepted invalid JSON %q", body[:min(60, len(body))])
		}
	}
	for _, body := range []string{"", "{}"} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if err := httpx.DecodeStrictJSON(httptest.NewRecorder(), req, &struct{}{}, true); err != nil {
			t.Errorf("reversal rejected %q: %v", body, err)
		}
	}
}

func TestMovementHTTPResponses(t *testing.T) {
	h := movementHandlers{logger: slog.New(slog.DiscardHandler)}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{spaces.ErrSpaceNotFound, 404, "NOT_FOUND"}, {transactions.ErrAlreadyReversed, 409, "ALREADY_REVERSED"},
		{transactions.ErrNotReversible, 409, "NOT_REVERSIBLE"}, {httpx.ErrJSONBody, 400, "VALIDATION_FAILED"},
	} {
		w := httptest.NewRecorder()
		h.writeError(w, req, tc.err)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`) {
			t.Errorf("invalid error response: %d %s", w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	h.created(w, req, spaces.AuthorizedSpace{}, transactions.Movement{ID: "movement"}, nil)
	if w.Code != 201 || !strings.HasSuffix(w.Header().Get("Location"), "/transactions/movement") {
		t.Fatal("missing creation status or Location")
	}
	mux := http.NewServeMux()
	RegisterMovements(mux, nil, nil, nil, h.logger, "")
	for _, route := range []struct{ method, path string }{
		{"GET", ""}, {"POST", ""}, {"GET", "/invalid"}, {"POST", "/invalid/reversal"},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(route.method, "/api/v1/spaces/invalid/transactions"+route.path, nil))
		if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("missing session rejection or no-store for %v", route)
		}
	}
}
