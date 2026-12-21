package httpx

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestMonitoringAdmission(t *testing.T) {
	now := time.Unix(1000, 0)
	mux := http.NewServeMux()
	RegisterMonitoringAdmission(mux, []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}, func() time.Time { return now })
	const edge = "192.0.2.1:5555"
	check := func(peer, ip string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/monitoring/admit", nil)
		req.RemoteAddr = peer
		req.Header.Set("X-Monitoring-Client", ip)
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want || want == 429 && res.Header().Get("Retry-After") == "" {
			t.Fatalf("got %d, want %d with retry on 429", res.Code, want)
		}
	}
	for _, header := range []string{"X-Forwarded-Uri", "X-Forwarded-Method", "query"} {
		req := httptest.NewRequest(http.MethodGet, "/monitoring/admit", nil)
		req.RemoteAddr = edge
		req.Header.Set("X-Monitoring-Client", "192.0.2.42")
		if header == "query" {
			req.URL.RawQuery = "token=PRIVATE"
		} else {
			req.Header.Set(header, "PRIVATE")
		}
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != http.StatusNotFound {
			t.Fatalf("unexpected admission with %s", header)
		}
	}
	check("192.0.2.2:2000", "192.0.2.42", 404)
	check(edge, "bad", 404)
	for range 10 {
		for range 5 {
			check(edge, "2001:db8::1", 204)
		}
		check(edge, "2001:db8::2", 429)
		now = now.Add(time.Minute)
	}
	check(edge, "2001:db8::3", 429)
	check(edge, "2001:db8:1::1", 204)
	check(edge, "192.0.2.42", 204)
	now = now.Add(24 * time.Hour)
	check(edge, "2001:db8::1", 204)
}
