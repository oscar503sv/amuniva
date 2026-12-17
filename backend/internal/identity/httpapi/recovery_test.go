package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type recoveryServiceStub struct {
	recoveryService
	requests int
}

func (s *recoveryServiceStub) RequestPasswordReset(context.Context, string) error {
	s.requests++
	return nil
}

func TestRecoveryTransportRejectsBeforeCallingService(t *testing.T) {
	const origin = "https://amuniva.example.test"
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin)
	post := func(path, body, requestOrigin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth"+path, strings.NewReader(body))
		r.Header.Set("Origin", requestOrigin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		return w
	}
	const body = `{"email":"person@example.test"}`
	const route = "/password-reset/request"
	if got := post(route, body, "https://other.example.test"); got.Code != 403 {
		t.Fatalf("foreign origin status %d", got.Code)
	}
	for _, malformed := range []string{`[]`, `{"EMAIL":"person@example.test"}`, `{"email":"a","email":"b"}`, `{"email":42}`, body + body} {
		if got := post(route, malformed, origin); got.Code != 400 {
			t.Fatalf("malformed request status %d", got.Code)
		}
	}
	if service.requests != 0 {
		t.Fatal("rejected requests reached service")
	}
	for range ipLimit - 5 {
		if got := post(route, body, origin); got.Code != 202 || got.Body.Len() != 0 {
			t.Fatalf("accepted request status %d", got.Code)
		}
	}
	if got := post(route, body, origin); got.Code != 429 || got.Header().Get("Retry-After") == "" {
		t.Fatal("per-IP bucket was not enforced")
	}
	if got := post("/email-verification/resend", "{}", origin); got.Code != 401 {
		t.Fatal("resend should use a separate bucket and require a session")
	}
}
