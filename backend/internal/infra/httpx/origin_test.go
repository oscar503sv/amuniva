package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRequireSameOrigin(t *testing.T) {
	const allowed = "https://app.example.test"
	for _, tc := range []struct {
		name, method   string
		sites, origins []string
		ok             bool
	}{
		{"same origin", "POST", []string{"same-origin"}, nil, true},
		{"browser navigation", "POST", []string{"none"}, nil, true},
		{"explicit origin", "POST", nil, []string{allowed}, true},
		{"matching origin fallback", "POST", []string{"same-site"}, []string{allowed}, true},
		{"missing headers", "POST", nil, nil, false},
		{"same site sibling", "POST", []string{"same-site"}, nil, false},
		{"cross site", "POST", []string{"cross-site"}, []string{"https://evil.example.test"}, false},
		{"opaque origin", "DELETE", nil, []string{"null"}, false},
		{"duplicate origin", "PATCH", nil, []string{allowed, allowed}, false},
		{"duplicate fetch metadata", "PUT", []string{"same-origin", "cross-site"}, nil, false},
		{"safe method", "GET", nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := RequireSameOrigin(allowed, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(tc.method, "/", nil)
			req.Header["Sec-Fetch-Site"] = tc.sites
			req.Header["Origin"] = tc.origins
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if tc.ok && w.Code != http.StatusNoContent ||
				!tc.ok && (w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "FORBIDDEN_ORIGIN")) {
				t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
			}
		})
	}
}
