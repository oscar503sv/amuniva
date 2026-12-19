package httpapi

import (
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func TestMovementCursor(t *testing.T) {
	id := transactions.ParseID("01980001-0000-7000-8000-000000000000")
	fingerprint := [16]byte{1, 2, 3}
	encoded := encodeCursor(id, fingerprint)
	decoded, ok := decodeCursor(encoded)
	if !ok || decoded.id != id || decoded.fingerprint != fingerprint || decoded.version != cursorVersion {
		t.Fatal("cursor did not round trip")
	}
	// The altered version and a padded value must be rejected.
	wrongVersion := "B" + encoded[1:]
	for _, value := range []string{"", encoded[:len(encoded)-1], encoded + "=", wrongVersion, strings.Repeat("!", len(encoded))} {
		if _, ok := decodeCursor(value); ok {
			t.Errorf("decoded invalid cursor %q", value)
		}
	}
	legacyRaw := make([]byte, legacyCursorSize)
	legacyRaw[0] = legacyCursorVersion
	copy(legacyRaw[1:], id.Bytes[:])
	legacy := base64.RawURLEncoding.EncodeToString(legacyRaw)
	legacyDecoded, ok := decodeCursor(legacy)
	if !ok || legacyDecoded.id != id || legacyDecoded.version != legacyCursorVersion {
		t.Fatalf("legacy cursor did not decode: %+v %v", legacyDecoded, ok)
	}
	// 17 bytes leave two unused bits in the last base64 character.
	nonCanonicalLegacy := legacy[:len(legacy)-1] + "B"
	if _, ok := decodeCursor(nonCanonicalLegacy); ok {
		t.Fatal("decoded legacy cursor with nonzero trailing bits")
	}
}

func TestMovementPageValidation(t *testing.T) {
	const account = "01980001-0000-7000-8000-000000000001"
	const category = "01980001-0000-7000-8000-000000000002"
	for _, query := range []string{
		"limit=100", "accountId=" + account, "categoryId=" + category,
		"type=INCOME", "type=INCOME,EXPENSE,TRANSFER,CARD_PAYMENT,REVERSAL",
		"from=2026-01-01", "to=2026-01-01", "from=2026-01-01&to=2026-01-01",
		"accountId=" + account + "&categoryId=" + category + "&type=INCOME&from=2026-01-01&to=2026-12-31&limit=1",
	} {
		if _, err := movementPage(query); err != nil {
			t.Errorf("valid query %q rejected: %v", query, err)
		}
	}
	page, err := movementPage("type=INCOME,EXPENSE&accountId=" + account + "&from=2026-01-01&to=2026-12-31&limit=7")
	if err != nil || page.limit != 7 || page.filter.AccountID != transactions.ParseID(account) ||
		len(page.filter.Types) != 2 || page.filter.Types[0] != "EXPENSE" || page.filter.Types[1] != "INCOME" ||
		page.filter.From.Time.Format("2006-01-02") != "2026-01-01" || page.filter.To.Time.Format("2006-01-02") != "2026-12-31" {
		t.Fatalf("unexpected parsed page: %+v %v", page, err)
	}
	reordered, err := movementPage("type=EXPENSE,INCOME&accountId=" + account + "&from=2026-01-01&to=2026-12-31&limit=7")
	if err != nil || reordered.fingerprint != page.fingerprint {
		t.Fatal("type order changed the filter fingerprint")
	}
	for _, tc := range []struct {
		query string
		field string
	}{
		{"unknown=1", "query"},
		{"%GG=1", "query"},
		{"limit=0", "limit"}, {"limit=101", "limit"}, {"limit=x", "limit"}, {"limit=", "limit"},
		{"limit=1&limit=2", "limit"}, {"limit=1.5", "limit"},
		{"cursor=invalid", "cursor"}, {"cursor=", "cursor"}, {"cursor=a&cursor=b", "cursor"},
		{"accountId=01980001-0000-7000-8000-00000000000A", "accountId"}, {"accountId=bad", "accountId"},
		{"accountId=" + account + "&accountId=" + account, "accountId"},
		{"categoryId=bad", "categoryId"}, {"categoryId=", "categoryId"},
		{"categoryId=" + category + "&categoryId=" + category, "categoryId"},
		{"type=", "type"}, {"type=OPENING", "type"}, {"type=income", "type"}, {"type=REVERSALX", "type"},
		{"type=INCOME,", "type"}, {"type=,INCOME", "type"}, {"type=INCOME,INCOME", "type"},
		{"type=INCOME, EXPENSE", "type"}, {"type=INCOME&type=EXPENSE", "type"},
		{"from=2026-1-01", "from"}, {"from=2026-02-29", "from"}, {"from=0000-01-01", "from"},
		{"from=garbage", "from"}, {"from=2026-01-01&from=2026-01-02", "from"},
		{"to=2026-13-01", "to"}, {"to=", "to"}, {"to=2026-01-01&to=2026-01-02", "to"},
		{"from=2026-02-01&to=2026-01-31", "from"},
	} {
		if _, err := movementPage(tc.query); !errors.Is(err, transactions.ValidationError(tc.field)) {
			t.Errorf("query %q returned %v, want validation of %s", tc.query, err, tc.field)
		}
	}
}

func TestMovementCursorFilterBinding(t *testing.T) {
	const account = "01980001-0000-7000-8000-000000000001"
	const category = "01980001-0000-7000-8000-000000000002"
	id := transactions.ParseID("01980001-0000-7000-8000-000000000003")
	filterPage, err := movementPage("accountId=" + account)
	if err != nil {
		t.Fatal(err)
	}
	cursor := encodeCursor(id, filterPage.fingerprint)
	page, err := movementPage("accountId=" + account + "&cursor=" + cursor)
	if err != nil || page.cursor != id || page.filter.AccountID != transactions.ParseID(account) {
		t.Fatalf("cursor rejected with original filter: %+v %v", page, err)
	}
	for _, query := range []string{
		"cursor=" + cursor,
		"accountId=" + account + "&categoryId=" + category + "&cursor=" + cursor,
		"accountId=" + category + "&cursor=" + cursor,
		"accountId=" + account + "&limit=10&type=INCOME&cursor=" + cursor,
	} {
		if _, err := movementPage(query); !errors.Is(err, transactions.ValidationError("cursor")) {
			t.Errorf("cursor reused with other filters %q returned %v", query, err)
		}
	}
	// Limit is not part of the filter set and may change between pages.
	if _, err := movementPage("accountId=" + account + "&limit=10&cursor=" + cursor); err != nil {
		t.Fatalf("cursor rejected with another limit: %v", err)
	}
	// Version 1 cursors are accepted only for the unfiltered history.
	legacyRaw := make([]byte, legacyCursorSize)
	legacyRaw[0] = legacyCursorVersion
	copy(legacyRaw[1:], id.Bytes[:])
	legacy := base64.RawURLEncoding.EncodeToString(legacyRaw)
	if page, err := movementPage("cursor=" + legacy); err != nil || page.cursor != id {
		t.Fatalf("legacy cursor rejected without filters: %+v %v", page, err)
	}
	for _, query := range []string{"limit=5&cursor=" + legacy, "type=INCOME&cursor=" + legacy, "accountId=" + account + "&cursor=" + legacy} {
		if query == "limit=5&cursor="+legacy {
			if _, err := movementPage(query); err != nil {
				t.Fatalf("legacy cursor rejected with limit only: %v", err)
			}
			continue
		}
		if _, err := movementPage(query); !errors.Is(err, transactions.ValidationError("cursor")) {
			t.Errorf("legacy cursor accepted with filters %q: %v", query, err)
		}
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

func TestAdjustmentTransientConflictResponse(t *testing.T) {
	h := movementHandlers{logger: slog.New(slog.DiscardHandler)}
	w := httptest.NewRecorder()
	h.writeError(w, httptest.NewRequest(http.MethodPost, "/", nil), transactions.ErrTransientAdjustmentConflict)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "1" ||
		!strings.Contains(w.Body.String(), `"code":"TRANSIENT_CONFLICT"`) {
		t.Fatalf("unexpected response: %d %v %s", w.Code, w.Header(), w.Body)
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
	RegisterMovements(mux, nil, nil, nil, h.logger, "", nil)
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
