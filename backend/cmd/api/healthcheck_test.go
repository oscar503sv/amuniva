package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthcheck(t *testing.T) {
	for _, tc := range []struct {
		name, wantError string
		status          int
	}{
		{name: "healthy", status: http.StatusNoContent},
		{name: "unavailable", status: http.StatusServiceUnavailable, wantError: "unexpected status 503"},
		{name: "request failed", wantError: "request failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/ping" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			addr := server.Listener.Addr().String()
			if tc.status == 0 {
				server.Close()
			}
			err := checkHealth(func(key string) (string, bool) {
				return addr, key == "API_LISTEN_ADDR"
			})
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantError {
				t.Fatalf("checkHealth() = %v, want %q", err, tc.wantError)
			}
		})
	}
}
