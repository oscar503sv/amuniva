package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/oscar503sv/amuniva/backend/internal/infra/requestid"
)

func TestErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/v1/panic", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Private", "private-panic-data")
		panic("private-panic-data")
	})

	for _, tc := range []struct {
		method, path, body, code string
		status                   int
		chunked, readError       bool
	}{
		{"GET", "/api/v1/missing", "", "NOT_FOUND", 404, false, false},
		{"POST", "/api/v1/ping", "", "METHOD_NOT_ALLOWED", 405, false, false},
		{"GET", "/api/v1/ping", "too large", "PAYLOAD_TOO_LARGE", 413, false, false},
		{"GET", "/api/v1/ping", "too large", "PAYLOAD_TOO_LARGE", 413, true, false},
		{"GET", "/api/v1/panic", "", "INTERNAL_ERROR", 500, false, false},
		{"GET", "/api/v1/ping", "", "INVALID_REQUEST", 400, false, true},
		{"POST", "/email/unsubscribe", "", "INVALID_REQUEST", 400, false, true},
	} {
		t.Run(tc.code+tc.path, func(t *testing.T) {
			var logs bytes.Buffer
			handler := Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 4)
			var body io.Reader = strings.NewReader(tc.body)
			if tc.readError {
				body = iotest.ErrReader(io.ErrUnexpectedEOF)
			}
			req := httptest.NewRequest(tc.method, tc.path, body)
			if tc.chunked {
				req.ContentLength = -1
			}
			req.Header.Set("X-Request-ID", "test_123")
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.status {
				t.Fatalf("status = %d, want %d", res.Code, tc.status)
			}
			if got := res.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if tc.status == 405 && res.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("Allow = %q", res.Header().Get("Allow"))
			}
			if res.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
				res.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing JSON security headers")
			}
			var payload struct {
				Error struct {
					Code      string
					Message   string
					RequestID string
					Details   map[string]any
				}
			}
			if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			got := payload.Error
			if got.Code != tc.code || got.Message == "" || got.RequestID != "test_123" ||
				got.Details == nil || len(got.Details) != 0 {
				t.Fatalf("unexpected error envelope: %s", res.Body)
			}
			if strings.Contains(res.Body.String(), "private-panic-data") || res.Header().Get("X-Private") != "" ||
				strings.Contains(logs.String(), "private-panic-data") {
				t.Fatal("panic leaked private data")
			}
			if tc.status == 500 && !strings.Contains(logs.String(), `"stack":`) {
				t.Fatal("panic stack missing from server log")
			}
		})
	}
}

func TestRequestIDAndAccessLog(t *testing.T) {
	mux := http.NewServeMux()
	var contextID string
	mux.HandleFunc("POST /api/v1/spaces/{id}", func(w http.ResponseWriter, r *http.Request) {
		contextID = requestid.FromContext(r.Context())
		if r.PathValue("id") == "" {
			t.Error("ServeMux path value missing")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	for _, id := range []string{"valid_123-ID", "", "unsafe id", strings.Repeat("x", 65)} {
		var logs bytes.Buffer
		req := httptest.NewRequest(http.MethodPost, "/api/v1/spaces/private-id?token=query-secret", strings.NewReader("body"))
		req.Header.Set("X-Request-ID", id)
		req.Header.Set("Cookie", "session=cookie-secret")
		res := httptest.NewRecorder()
		Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 4).ServeHTTP(res, req)
		if res.Code != http.StatusNoContent {
			t.Fatalf("body at limit rejected: %d", res.Code)
		}
		got := res.Header().Get("X-Request-ID")
		if contextID != got {
			t.Fatalf("context request ID = %q, response header = %q", contextID, got)
		}
		if id == "valid_123-ID" {
			if got != id {
				t.Fatalf("request ID = %q, want %q", got, id)
			}
		} else if got == id || len(got) != 32 || !requestid.Valid(got) {
			t.Fatalf("invalid request ID replacement: %q", got)
		}
		var entry struct {
			Method, Route           string
			RequestID               string `json:"request_id"`
			Status, Bytes, Duration int64
		}
		if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
			t.Fatal(err)
		}
		if entry.Method != "POST" || entry.Route != "POST /api/v1/spaces/{id}" ||
			entry.RequestID != got || entry.Status != 204 || entry.Bytes != 0 || entry.Duration <= 0 {
			t.Fatalf("unexpected access log: %s", &logs)
		}
		for _, private := range []string{"private-id", "query-secret", "cookie-secret", "body"} {
			if strings.Contains(logs.String(), private) {
				t.Fatalf("access log contains %q", private)
			}
		}
	}
}

func TestAccessLogOmitsSensitiveRequestData(t *testing.T) {
	const body = `{"amount":"12345.67","description":"SECRET-DESC"}`
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/spaces/{id}/expenses", func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	var logs bytes.Buffer
	req := httptest.NewRequest(http.MethodPost, "/api/v1/spaces/private-space/expenses?token=SECRET-QUERY", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer SECRET-TOKEN")
	req.Header.Set("Cookie", "session=SECRET-COOKIE")
	res := httptest.NewRecorder()
	Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 1<<20).ServeHTTP(res, req)
	if res.Code != http.StatusNoContent {
		t.Fatalf("status = %d", res.Code)
	}
	var entry struct {
		Method, Route           string
		RequestID               string `json:"request_id"`
		Status, Bytes, Duration int64
	}
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.Method != "POST" || entry.Route != "POST /api/v1/spaces/{id}/expenses" ||
		entry.RequestID == "" || entry.Status != 204 || entry.Duration <= 0 {
		t.Fatalf("unexpected access log: %s", &logs)
	}
	for _, private := range []string{
		"SECRET-QUERY", "SECRET-TOKEN", "SECRET-COOKIE", "SECRET-DESC",
		"12345.67", "Bearer", "private-space", "session=", "token=",
	} {
		if strings.Contains(logs.String(), private) {
			t.Fatalf("access log contains %q: %s", private, &logs)
		}
	}
}

func TestResponseControllerFlush(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/stream", func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush failed: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	res := httptest.NewRecorder()
	var logs bytes.Buffer
	Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 4).
		ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/stream", nil))
	if !res.Flushed || res.Code != http.StatusOK || !strings.Contains(logs.String(), `"status":200`) {
		t.Fatalf("flush did not commit status 200: flushed=%t status=%d log=%s", res.Flushed, res.Code, &logs)
	}
}

func TestPanicAfterWriteHeaderAbortsResponse(t *testing.T) {
	const privateValue = "private-panic-value"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/panic", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic(privateValue)
	})
	res := httptest.NewRecorder()
	var logs bytes.Buffer
	func() {
		defer func() {
			err, _ := recover().(error)
			if !errors.Is(err, http.ErrAbortHandler) {
				t.Error("committed response was not aborted")
			}
		}()
		Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 4).
			ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/panic", nil))
	}()
	if res.Code != http.StatusAccepted || res.Body.Len() != 0 {
		t.Fatalf("committed response was changed: status=%d body=%q", res.Code, res.Body)
	}
	if strings.Contains(logs.String(), privateValue) || !strings.Contains(logs.String(), `"stack":`) ||
		!strings.Contains(logs.String(), `"status":202`) {
		t.Fatal("expected a redacted panic log and access status 202")
	}
}

type statusRecorder struct {
	*httptest.ResponseRecorder
	statuses []int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.statuses = append(r.statuses, code)
	if code >= 200 {
		r.ResponseRecorder.WriteHeader(code)
	}
}

func TestEarlyHintsPreservesFinalStatus(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/hints", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusNoContent)
	})
	res := &statusRecorder{ResponseRecorder: httptest.NewRecorder()}
	var logs bytes.Buffer
	Handler(mux, slog.New(slog.NewJSONHandler(&logs, nil)), 4).
		ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/hints", nil))
	if !slices.Equal(res.statuses, []int{http.StatusEarlyHints, http.StatusNoContent}) {
		t.Fatalf("forwarded status codes = %v", res.statuses)
	}
	if !strings.Contains(logs.String(), `"status":204`) || strings.Contains(logs.String(), `"status":103`) {
		t.Fatalf("access log did not capture final status: %s", &logs)
	}
}

func TestAPICachePolicy(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=60")
		switch r.URL.Path {
		case "/api/v1/implicit":
			return
		case "/api/v1/error", "/other/error":
			writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "Error")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})
	handler := Handler(mux, slog.New(slog.DiscardHandler), 4)
	for path, want := range map[string]struct {
		status int
		cache  string
	}{
		"/api/v1":          {204, "no-store"},
		"/api/v1/implicit": {200, "no-store"},
		"/api/v1/new":      {204, "no-store"},
		"/api/v1/error":    {400, "no-store"},
		"//api/v1/ping":    {307, "no-store"},
		"/api/v1//ping":    {307, "no-store"},
		"/api/v1/./ping":   {307, "no-store"},
		"///api/v1":        {307, "no-store"},
		"/api/v1/../other": {307, "no-store"},
		"/other/error":     {400, "public, max-age=60"},
		"/api/v10/new":     {204, "public, max-age=60"},
		"/other":           {204, "public, max-age=60"},
	} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			res := w.Result()
			_ = res.Body.Close()
			if res.StatusCode != want.status {
				t.Errorf("status = %d, want %d", res.StatusCode, want.status)
			}
			if got := res.Header.Values("Cache-Control"); !slices.Equal(got, []string{want.cache}) {
				t.Errorf("Cache-Control = %q, want %q", got, want.cache)
			}
		})
	}
}
