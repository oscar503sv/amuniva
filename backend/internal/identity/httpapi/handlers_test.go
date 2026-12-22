package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

type fakeService struct {
	registered  bool
	locale      string
	internalErr error
	Service
}

func (s *fakeService) Register(_ context.Context, _, _, _ string, access identity.RegistrationAccess) error {
	s.locale = access.Locale
	if s.internalErr != nil {
		return s.internalErr
	}
	if !s.registered {
		s.registered = true
	}
	return nil
}

var expiry = time.Date(2028, time.January, 2, 3, 4, 5, 0, time.UTC)

func (s *fakeService) LoginReplacingSession(_ context.Context, email, secret, _, _ string) (identity.Session, error) {
	if s.internalErr != nil {
		return identity.Session{}, s.internalErr
	}
	if email == "active@example.test" && secret == "fixture-password" {
		return identity.Session{Token: "fixture-token", ExpiresAt: expiry}, nil
	}
	return identity.Session{}, identity.ErrInvalidCredentials
}

func authRequest(mux *http.ServeMux, operation, body, mediaType string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+operation, strings.NewReader(body))
	req.Header.Set("Content-Type", mediaType)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Forwarded-For", fmt.Sprintf("192.0.2.%d", len(body)%255))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

const input = `{"email":"active@example.test","password":"fixture-password"}`

const registrationInput = `{"email":"active@example.test","password":"fixture-password","acceptedLegalVersion":"` + identity.LegalVersion + `"}`

func TestRegisterResponseParity(t *testing.T) {
	mux := http.NewServeMux()
	service := &fakeService{}
	Register(mux, service, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 100})
	for _, existing := range []bool{false, true} {
		if service.registered != existing {
			t.Fatal("test did not exercise both account states")
		}
		w := authRequest(mux, "register", registrationInput, "application/json")
		if w.Code != http.StatusAccepted || w.Body.Len() != 0 || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("unexpected registration response for existing=%t: %d", existing, w.Code)
		}
	}
}

func TestRegistrationLocale(t *testing.T) {
	for _, tc := range []struct{ field, want string }{
		{"", "es"}, {`,"locale":"es"`, "es"}, {`,"locale":"en"`, "en"},
		{`,"locale":"EN"`, ""}, {`,"locale":""`, ""}, {`,"locale":"en-US"`, ""},
		{`,"locale":null`, ""}, {`,"locale":1`, ""}, {`,"locale":"es","locale":"en"`, ""},
	} {
		mux := http.NewServeMux()
		service := &fakeService{}
		Register(mux, service, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 100})
		body := strings.TrimSuffix(registrationInput, "}") + tc.field + "}"
		w := authRequest(mux, "register", body, "application/json")
		if tc.want == "" {
			if w.Code != http.StatusBadRequest || service.registered {
				t.Errorf("accepted %s", tc.field)
			}
		} else if w.Code != http.StatusAccepted || service.locale != tc.want {
			t.Errorf("locale %q: status %d, got %q", tc.field, w.Code, service.locale)
		}
	}
}

func TestLoginResponses(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, &fakeService{}, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 100})
	var baseline string
	for _, name := range []string{"unknown", "active", "locked", "suspended"} {
		body := fmt.Sprintf(`{"email":"%s@example.test","password":"wrong-fixture-password"}`, name)
		w := authRequest(mux, "login", body, "application/json")
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "INVALID_CREDENTIALS") ||
			w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("%s: unexpected response %d", name, w.Code)
		}
		if baseline != "" && baseline != w.Body.String() {
			t.Fatalf("%s: invalid-credentials response differs", name)
		}
		baseline = w.Body.String()
	}
	w := authRequest(mux, "login", input, "application/json; charset=utf-8")
	want := "__Host-amuniva_session=fixture-token; Path=/; Expires=Sun, 02 Jan 2028 03:04:05 GMT; HttpOnly; Secure; SameSite=Lax"
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 || w.Header().Get("Set-Cookie") != want {
		t.Fatalf("unexpected success response: %d %s", w.Code, w.Header().Get("Set-Cookie"))
	}
}

func TestTrustedProxyUsesForwardedClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.10/32")}
	mux := http.NewServeMux()
	Register(mux, &fakeService{}, slog.New(slog.DiscardHandler), Options{
		RegisterGlobalLimit: 100, TrustedProxies: trusted,
	})
	post := func(xff string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(input))
		req.RemoteAddr = "10.0.0.10:4444"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	for i := range ipLimit {
		if got := post("203.0.113.10"); got != http.StatusNoContent {
			t.Fatalf("trusted proxy client A rejected at attempt %d: %d", i+1, got)
		}
	}
	if got := post("203.0.113.10"); got != http.StatusTooManyRequests {
		t.Fatalf("trusted proxy client A was not rate limited: %d", got)
	}
	if got := post("203.0.113.11"); got != http.StatusNoContent {
		t.Fatalf("trusted proxy client B shared client A's quota: %d", got)
	}
}

func TestUntrustedPeerCannotForgeForwardedClientIP(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, &fakeService{}, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 100})
	for i := range ipLimit {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(input))
		req.RemoteAddr = "192.0.2.50:4444"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("untrusted peer rejected at attempt %d: %d", i+1, w.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(input))
	req.RemoteAddr = "192.0.2.50:4444"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Forwarded-For", "203.0.113.250")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("forged X-Forwarded-For bypassed the peer's limit: %d", w.Code)
	}
}

func TestStrictBodyAndRateLimit(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, &fakeService{}, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 100})
	for _, tc := range []struct {
		body, contentType, code string
		status                  int
	}{
		{input, "text/plain", "VALIDATION_FAILED", 400},
		{`{"email":"active@example.test","password":"fixture-password","user_id":"other"}`, "application/json", "VALIDATION_FAILED", 400},
		{input + " {}", "application/json", "VALIDATION_FAILED", 400},
		{strings.Repeat("x", maxBodyBytes+1), "application/json", "PAYLOAD_TOO_LARGE", 413},
	} {
		w := authRequest(mux, "login", tc.body, tc.contentType)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) || strings.Contains(w.Body.String(), "fixture-password") {
			t.Fatalf("unexpected validation response: %d %s", w.Code, w.Body.String())
		}
	}
	for i := 4; i < ipLimit; i++ {
		if w := authRequest(mux, "login", input, "application/json"); w.Code != http.StatusNoContent {
			t.Fatalf("rate limited early at attempt %d", i+1)
		}
	}
	w := authRequest(mux, "login", input+" ", "application/json")
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "RATE_LIMITED") || w.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got %d", w.Code)
	}
	if w := authRequest(mux, "register", registrationInput, "application/json"); w.Code != http.StatusAccepted {
		t.Fatal("registration and login share an IP bucket")
	}
}

func TestIPLimiterCapacityAndEviction(t *testing.T) {
	l := newIPLimiter()
	now := time.Now()
	for i := range ipCapacity {
		if delay := l.attempt(netip.MustParseAddr(fmt.Sprintf("2001:db8:%x::1", i)), now); delay != 0 {
			t.Fatal("limiter rejected before reaching capacity")
		}
	}
	if delay := l.attempt(netip.MustParseAddr("192.0.2.1"), now.Add(time.Minute)); delay != 14*time.Minute || len(l.buckets) != ipCapacity {
		t.Fatal("limiter did not enforce capacity")
	}
	expiry := now.Add(ipWindow)
	for range ipLimit {
		if delay := l.attempt(netip.MustParseAddr("192.0.2.1"), expiry); delay != 0 {
			t.Fatal("expired buckets blocked a new attempt")
		}
	}
	if len(l.buckets) != 1 || l.expirations.Len() != 1 {
		t.Fatal("expired buckets were retained")
	}
	if delay := l.attempt(netip.MustParseAddr("::ffff:192.0.2.1"), expiry); delay != ipWindow {
		t.Fatal("mapped IPv4 address had a different bucket")
	}
}

func TestAuthRejectsDuplicateJSONKeys(t *testing.T) {
	mux := http.NewServeMux()
	service := &fakeService{}
	Register(mux, service, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 100})
	for _, body := range []string{
		`{"email":"other@example.test","email":"active@example.test","password":"fixture-password"}`,
		`{"email":"active@example.test","password":"wrong","pa\u0073sword":"fixture-password"}`,
		`{"Email":"other@example.test","email":"active@example.test","password":"fixture-password"}`,
	} {
		w := authRequest(mux, "register", body, "application/json")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "VALIDATION_FAILED") || service.registered {
			t.Fatalf("ambiguous JSON reached registration: %d", w.Code)
		}
	}
}

func TestIPv6SubnetQuota(t *testing.T) {
	l := newIPLimiter()
	now := time.Now()
	for i := range ipLimit {
		if delay := l.attempt(netip.MustParseAddr(fmt.Sprintf("2001:db8:1:2::%x", i+1)), now); delay != 0 {
			t.Fatalf("throttled subnet early at attempt %d", i+1)
		}
	}
	if l.attempt(netip.MustParseAddr("2001:db8:1:2::abcd"), now) != ipWindow {
		t.Fatal("addresses in the same /64 must share the quota")
	}
	if l.attempt(netip.MustParseAddr("2001:db8:1:3::abcd"), now) != 0 {
		t.Fatal("different /64 prefixes must have independent quotas")
	}
}

func TestRegisterGlobalRateLimit(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, &fakeService{}, slog.New(slog.DiscardHandler), Options{RegisterGlobalLimit: 2})
	for i, want := range []int{202, 202, 429} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(registrationInput))
		req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i+1)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("request %d: expected %d, got %d", i+1, want, w.Code)
		}
		if want == 429 && (w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "RATE_LIMITED")) {
			t.Fatal("global limit did not return the common rate-limit response")
		}
	}
	if w := authRequest(mux, "login", input, "application/json"); w.Code != http.StatusNoContent {
		t.Fatal("registration exhausted the login limit")
	}

	limit := &globalLimiter{limit: 1}
	now := time.Now()
	if limit.attempt(now) != 0 || limit.attempt(now.Add(time.Minute)) != 14*time.Minute ||
		limit.attempt(now.Add(ipWindow)) != 0 {
		t.Fatal("incorrect global window reset")
	}
}

func TestAuthRoutesEnforceOrigin(t *testing.T) {
	for _, operation := range []string{"register", "login"} {
		for _, tc := range []struct {
			name, origin, site string
			rejected           bool
		}{
			{"absent", "", "", true},
			{"opaque", "null", "", true},
			{"cross-site", "https://other.example.test", "cross-site", true},
			{"same-origin", "", "same-origin", false},
		} {
			t.Run(operation+"/"+tc.name, func(t *testing.T) {
				mux := http.NewServeMux()
				logger := slog.New(slog.DiscardHandler)
				Register(mux, &fakeService{}, logger, Options{
					AllowedOrigin: "https://app.example.test", RegisterGlobalLimit: 100,
				})
				req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+operation, strings.NewReader(map[string]string{"login": input, "register": registrationInput}[operation]))
				req.Header.Set("Content-Type", "application/json")
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.site != "" {
					req.Header.Set("Sec-Fetch-Site", tc.site)
				}
				w := httptest.NewRecorder()
				httpx.Handler(mux, logger, 1<<20).ServeHTTP(w, req)
				if got := w.Header().Get("Cache-Control"); got != "no-store" {
					t.Errorf("Cache-Control = %q for HTTP %d, want no-store", got, w.Code)
				}
				if tc.rejected {
					if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "FORBIDDEN_ORIGIN") {
						t.Fatalf("origin was not rejected: %d %s", w.Code, w.Body.String())
					}
				} else if operation == "register" && w.Code != http.StatusAccepted ||
					operation == "login" && w.Code != http.StatusNoContent {
					t.Fatalf("same-origin request failed: %d", w.Code)
				}
			})
		}
	}
}

func TestAuthRoutesDoNotLogCredentials(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	service := &fakeService{}
	mux := http.NewServeMux()
	Register(mux, service, logger, Options{RegisterGlobalLimit: 100})
	handler := httpx.Handler(mux, logger, 1<<20)

	request := func(operation, body, id string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+operation, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("X-Request-ID", id)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", id, w.Code, want)
		}
	}
	request("register", registrationInput, "registration-success", 202)
	request("register", strings.TrimSuffix(registrationInput, "}")+`,"invitationToken":"fixture-invitation"}`, "invitation-success", 202)
	request("login", input, "login-success", 204)
	request("login", `{"email":"active@example.test","password":"fixture-incorrect-password"}`, "login-rejected", 401)

	// Simulate driver errors that include every secret marker. The production
	// logger must emit only the request ID and error type for these errors.
	service.internalErr = errors.New("active@example.test fixture-password fixture-token")
	request("register", registrationInput, "registration-failed", 500)
	request("login", input, "login-failed", 500)

	for _, marker := range []string{"active@example.test", "fixture-password", "fixture-incorrect-password", "fixture-token", "fixture-invitation"} {
		if strings.Contains(logs.String(), marker) {
			t.Fatal("authentication logs contained a credential marker")
		}
	}
	if strings.Count(logs.String(), `"error_type":"*errors.errorString"`) != 2 ||
		!strings.Contains(logs.String(), `"msg":"authentication failed","request_id":"registration-failed"`) ||
		!strings.Contains(logs.String(), `"msg":"authentication failed","request_id":"login-failed"`) {
		t.Fatal("internal failures were not logged with their type and request ID")
	}
}

func TestAuthRejectsDisallowedUnicodeInEmail(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	mux := http.NewServeMux()
	Register(mux, identity.New(nil, 0), logger, Options{RegisterGlobalLimit: 100})
	handler := httpx.Handler(mux, logger, 1<<20)
	for _, operation := range []string{"register", "login"} {
		for _, tc := range []struct {
			name, escape, field string
		}{
			{"bidi embedding", `\u202a`, "email"},
			{"zero-width space", `\u200b`, "email"},
			{"BOM", `\ufeff`, "email"},
			{"private use", `\ue000`, "email"},
			{"unassigned", `\u0378`, "email"},
			{"unpaired surrogate", `\ud800`, "body"},
		} {
			t.Run(operation+"/"+tc.name, func(t *testing.T) {
				body := fmt.Sprintf(`{"email":"per%sson@example.test","password":"fixture-password"}`, tc.escape)
				if operation == "register" {
					body = strings.TrimSuffix(body, "}") + `,"acceptedLegalVersion":"` + identity.LegalVersion + `"}`
				}
				req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/"+operation, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Sec-Fetch-Site", "same-origin")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != http.StatusBadRequest ||
					!strings.Contains(w.Body.String(), `"code":"VALIDATION_FAILED"`) ||
					!strings.Contains(w.Body.String(), `"fields":["`+tc.field+`"]`) {
					t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
				}
			})
		}
	}
}

type challengeFixture struct{ fakeService }

func (*challengeFixture) LoginReplacingSession(context.Context, string, string, string, string) (identity.Session, error) {
	return identity.Session{Challenge: "opaque-fixture"}, nil
}

func (*challengeFixture) CompleteLogin(_ context.Context, _, challenge, _, _, _ string) (identity.Session, error) {
	if challenge != "" {
		return identity.Session{}, errors.New("sensitive marker")
	}
	return identity.Session{}, identity.ErrInvalidCredentials
}

func TestChallengeCookieAndIPLimit(t *testing.T) {
	mux := http.NewServeMux()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	Register(mux, &challengeFixture{}, logger, Options{})
	w := authRequest(mux, "login", input, "application/json")
	if w.Code != 202 || w.Body.Len() != 0 || len(w.Header().Values("Set-Cookie")) != 1 || w.Header().Get("Set-Cookie") != "__Host-amuniva_challenge=opaque-fixture; Path=/; Max-Age=300; HttpOnly; Secure; SameSite=Strict" {
		t.Fatal("invalid challenge cookie")
	}
	handler := httpx.Handler(mux, logger, 1<<20)
	verify := func(cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login/verify", strings.NewReader(`{"email":"marker@example.test","code":"marker-code"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	const cookie = "__Host-amuniva_challenge=opaque-fixture"
	if verify(cookie).Code != 500 {
		t.Fatal("expected sanitized service error")
	}
	for range ipLimit - 1 {
		w := verify(cookie + "; " + cookie)
		if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" {
			t.Fatal("accepted duplicate challenge cookie")
		}
	}
	if w := verify(cookie); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("missing challenge IP quota")
	}
	for _, s := range []string{"opaque-fixture", "marker-code", "marker@example.test", "sensitive marker"} {
		if strings.Contains(logs.String(), s) {
			t.Fatal("private material logged")
		}
	}
}
