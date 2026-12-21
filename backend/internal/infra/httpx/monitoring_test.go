package httpx

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/monitoring"
)

func TestMonitoringEnvelopes(t *testing.T) {
	t.Setenv("SENTRY_API_TUNNEL", "")
	received := make(chan string, 10)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/42/envelope/" {
			t.Error("wrong ingestion path")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		received <- string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()
	t.Setenv("SENTRY_DSN", strings.Replace(collector.URL, "://", "://public@", 1)+"/42")
	t.Setenv("SENTRY_ENVIRONMENT", "test")
	t.Setenv("SENTRY_RELEASE", "abc123")
	ctx, closeClient, err := monitoring.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /test/{id}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("id") {
		case "private-panic":
			panic("private-message 351.42")
		case "private-down":
			WriteError(w, 503, "AUTH_UNAVAILABLE", "private-body", nil)
		case "private-ready":
			WriteError(w, 503, "NOT_READY", "private-body", nil)
		case "private-error":
			WriteError(w, 500, "INTERNAL_ERROR", "private-body", nil)
		case "private-retry":
			WriteError(w, 503, "TRANSIENT_CONFLICT", "private", nil)
		default:
			w.WriteHeader(404)
		}
	})
	handler := Handler(mux, slog.New(slog.DiscardHandler), 1024)
	for _, path := range []string{"private-error", "private-panic", "private-retry", "private-missing", "private-ready", "private-down"} {
		r := httptest.NewRequestWithContext(ctx, "POST", "/test/"+path+"?token=private", strings.NewReader("private@example.test"))
		r.Header.Set("Cookie", "private")
		r.Header.Set("User-Agent", "private")
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}
	closeClient()
	if len(received) != 3 {
		t.Fatalf("got %d envelopes, want only 5xx and panic", len(received))
	}
	var both string
	for range 3 {
		body := <-received
		for _, want := range []string{"POST /test/{id}", `"environment":"test"`, `"release":"abc123"`, `"component":"api"`} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %s", want)
			}
		}
		for _, reject := range []string{"private", "351.42", "token=", "@example.test", `"request":`, `"user":`, `"extra":`} {
			if strings.Contains(body, reject) {
				t.Errorf("envelope contains %s", reject)
			}
		}
		both += body
	}
	if !strings.Contains(both, "HTTP 500") || !strings.Contains(both, "Panic") || !strings.Contains(both, "HTTP 503") {
		t.Error("missing failure kind")
	}
}
