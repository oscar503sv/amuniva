package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

type recoveryServiceStub struct {
	recoveryService
	requests, verificationRequests int
}

func (s *recoveryServiceStub) RequestPasswordReset(context.Context, string) error {
	s.requests++
	return nil
}

func (s *recoveryServiceStub) RequestVerificationByEmail(context.Context, string) error {
	s.verificationRequests++
	return nil
}

func TestRecoveryTransportRejectsBeforeCallingService(t *testing.T) {
	const origin = "https://amuniva.example.test"
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 100, 100, nil)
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

func TestRecoveryUsesTrustedProxyClientIP(t *testing.T) {
	const origin = "https://amuniva.example.test"
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.10/32")}
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 100, 100, trusted)
	post := func(xff string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password-reset/request",
			strings.NewReader(`{"email":"person@example.test"}`))
		r.RemoteAddr = "10.0.0.10:4444"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Forwarded-For", xff)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	for attempt := range ipLimit {
		if got := post("203.0.113.20"); got != http.StatusAccepted {
			t.Fatalf("trusted proxy client A rejected at attempt %d: %d", attempt+1, got)
		}
	}
	if got := post("203.0.113.20"); got != http.StatusTooManyRequests {
		t.Fatalf("trusted proxy client A was not rate limited: %d", got)
	}
	if got := post("203.0.113.21"); got != http.StatusAccepted {
		t.Fatalf("trusted proxy client B shared client A's quota: %d", got)
	}
}

func TestPasswordResetGlobalLimitAcrossIPs(t *testing.T) {
	const origin = "https://amuniva.example.test"
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 2, 100, nil)
	for _, tc := range []struct {
		ip   string
		want int
	}{
		{"192.0.2.1:1234", http.StatusAccepted},
		{"192.0.2.2:1234", http.StatusAccepted},
		{"192.0.2.3:1234", http.StatusTooManyRequests},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password-reset/request",
			strings.NewReader(`{"email":"person@example.test"}`))
		r.RemoteAddr = tc.ip
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got status %d, want %d with no-store", w.Code, tc.want)
		}
		if w.Code == http.StatusTooManyRequests &&
			(w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"code":"RATE_LIMITED"`)) {
			t.Fatal("global limit must return the standard rate limit response")
		}
	}
	if service.requests != 2 {
		t.Fatalf("service received %d calls, want 2", service.requests)
	}
}

func TestEmailVerificationRequestTransport(t *testing.T) {
	const origin = "https://amuniva.example.test"
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 100, 100, nil)
	post := func(body, requestOrigin, remote string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/email-verification/request", strings.NewReader(body))
		r.RemoteAddr = remote
		r.Header.Set("Origin", requestOrigin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	const body = `{"email":"person@example.test"}`
	if got := post(body, "https://other.example.test", "192.0.2.1:1234"); got.Code != http.StatusForbidden || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("foreign origin status %d", got.Code)
	}
	for _, malformed := range []string{`[]`, `{"email":42}`, `{"email":"a","email":"b"}`, `{"email":"a","Email":"b"}`} {
		if got := post(malformed, origin, "192.0.2.1:1234"); got.Code != http.StatusBadRequest || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("malformed request status %d", got.Code)
		}
	}
	if service.verificationRequests != 0 {
		t.Fatal("rejected requests reached service")
	}
	got := post(body, origin, "192.0.2.1:1234")
	if got.Code != http.StatusAccepted || got.Body.Len() != 0 || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("accepted request status %d body %q", got.Code, got.Body.String())
	}
	if service.verificationRequests != 1 {
		t.Fatalf("service received %d calls, want 1", service.verificationRequests)
	}
}

func TestEmailVerificationRequestPerIPLimit(t *testing.T) {
	const origin = "https://amuniva.example.test"
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 100, 100, nil)
	post := func(remote string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/email-verification/request",
			strings.NewReader(`{"email":"person@example.test"}`))
		r.RemoteAddr = remote
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for attempt := range ipLimit {
		if got := post("192.0.2.10:1234"); got.Code != http.StatusAccepted {
			t.Fatalf("attempt %d returned %d", attempt+1, got.Code)
		}
	}
	if got := post("192.0.2.10:1234"); got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") == "" {
		t.Fatalf("per-IP limit not enforced: %d", got.Code)
	}
	if got := post("192.0.2.11:1234"); got.Code != http.StatusAccepted {
		t.Fatalf("different IP shared the quota: %d", got.Code)
	}
	// The new route must not exhaust the password reset bucket.
	reset := httptest.NewRequest(http.MethodPost, "/api/v1/auth/password-reset/request",
		strings.NewReader(`{"email":"person@example.test"}`))
	reset.RemoteAddr = "192.0.2.10:1234"
	reset.Header.Set("Origin", origin)
	reset.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, reset)
	if w.Code != http.StatusAccepted {
		t.Fatalf("password reset shared the verification bucket: %d", w.Code)
	}
	if service.verificationRequests != ipLimit+1 {
		t.Fatalf("service received %d verification calls, want %d", service.verificationRequests, ipLimit+1)
	}
}

func TestEmailVerificationRequestGlobalLimitAcrossIPs(t *testing.T) {
	const origin = "https://amuniva.example.test"
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 100, 2, nil)
	for _, tc := range []struct {
		ip   string
		want int
	}{
		{"192.0.2.1:1234", http.StatusAccepted},
		{"192.0.2.2:1234", http.StatusAccepted},
		{"192.0.2.3:1234", http.StatusTooManyRequests},
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/email-verification/request",
			strings.NewReader(`{"email":"person@example.test"}`))
		r.RemoteAddr = tc.ip
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got status %d, want %d with no-store", w.Code, tc.want)
		}
		if w.Code == http.StatusTooManyRequests &&
			(w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"code":"RATE_LIMITED"`)) {
			t.Fatal("global limit must return the standard rate limit response")
		}
	}
	if service.verificationRequests != 2 {
		t.Fatalf("service received %d calls, want 2", service.verificationRequests)
	}
}

func TestEmailVerificationRequestUsesTrustedProxyClientIP(t *testing.T) {
	const origin = "https://amuniva.example.test"
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.10/32")}
	mux := http.NewServeMux()
	service := &recoveryServiceStub{}
	RegisterRecovery(mux, service, slog.New(slog.DiscardHandler), origin, 100, 100, trusted)
	post := func(xff string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/email-verification/request",
			strings.NewReader(`{"email":"person@example.test"}`))
		r.RemoteAddr = "10.0.0.10:4444"
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Forwarded-For", xff)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	for attempt := range ipLimit {
		if got := post("203.0.113.20"); got != http.StatusAccepted {
			t.Fatalf("trusted proxy client A rejected at attempt %d: %d", attempt+1, got)
		}
	}
	if got := post("203.0.113.20"); got != http.StatusTooManyRequests {
		t.Fatalf("trusted proxy client A was not rate limited: %d", got)
	}
	if got := post("203.0.113.21"); got != http.StatusAccepted {
		t.Fatalf("trusted proxy client B shared client A's quota: %d", got)
	}
}
