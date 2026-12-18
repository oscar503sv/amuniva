package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIPResolver(t *testing.T) {
	trusted := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.10/32"),
		netip.MustParsePrefix("10.0.0.11/32"),
		netip.MustParsePrefix("2001:db8:ffff::/48"),
	}
	resolver := newClientIPResolver(trusted)
	tests := []struct {
		name   string
		remote string
		xff    []string
		want   netip.Addr
	}{
		{
			name:   "untrusted peer ignores forged xff",
			remote: "192.0.2.10:1234",
			xff:    []string{"203.0.113.5"},
			want:   netip.MustParseAddr("192.0.2.10"),
		},
		{
			name:   "trusted peer uses single xff address",
			remote: "10.0.0.10:5000",
			xff:    []string{"203.0.113.7"},
			want:   netip.MustParseAddr("203.0.113.7"),
		},
		{
			name:   "chain skips trusted proxies from right to left",
			remote: "10.0.0.10:5000",
			xff:    []string{"198.51.100.4, 203.0.113.9, 10.0.0.11"},
			want:   netip.MustParseAddr("203.0.113.9"),
		},
		{
			name:   "two hops client then traefik with caddy peer",
			remote: "10.0.0.10:5000",
			xff:    []string{"203.0.113.9, 10.0.0.11"},
			want:   netip.MustParseAddr("203.0.113.9"),
		},
		{
			name:   "two hop spoofed leftmost is ignored",
			remote: "10.0.0.10:5000",
			xff:    []string{"198.51.100.4, 203.0.113.9, 10.0.0.11"},
			want:   netip.MustParseAddr("203.0.113.9"),
		},
		{
			name:   "multiple xff header lines are combined",
			remote: "10.0.0.10:5000",
			xff:    []string{"198.51.100.4", "203.0.113.9, 10.0.0.11"},
			want:   netip.MustParseAddr("203.0.113.9"),
		},
		{
			name:   "missing xff uses peer",
			remote: "10.0.0.10:5000",
			want:   netip.MustParseAddr("10.0.0.10"),
		},
		{
			name:   "malformed xff uses peer",
			remote: "10.0.0.10:5000",
			xff:    []string{"203.0.113.7, not-an-ip"},
			want:   netip.MustParseAddr("10.0.0.10"),
		},
		{
			name:   "empty xff entry uses peer",
			remote: "10.0.0.10:5000",
			xff:    []string{"203.0.113.7,"},
			want:   netip.MustParseAddr("10.0.0.10"),
		},
		{
			name:   "xff with port uses peer",
			remote: "10.0.0.10:5000",
			xff:    []string{"203.0.113.7:8080"},
			want:   netip.MustParseAddr("10.0.0.10"),
		},
		{
			name:   "all trusted xff entries uses peer",
			remote: "10.0.0.10:5000",
			xff:    []string{"10.0.0.11"},
			want:   netip.MustParseAddr("10.0.0.10"),
		},
		{
			name:   "ipv6 trusted proxy chain",
			remote: "[2001:db8:ffff::2]:443",
			xff:    []string{"2001:db8:1::5, 2001:db8:ffff::3"},
			want:   netip.MustParseAddr("2001:db8:1::5"),
		},
		{
			name:   "ipv6 untrusted peer ignores xff",
			remote: "[2001:db8:2::2]:443",
			xff:    []string{"2001:db8:1::5"},
			want:   netip.MustParseAddr("2001:db8:2::2"),
		},
		{
			name:   "malformed ipv6 xff uses peer",
			remote: "10.0.0.10:5000",
			xff:    []string{"2001:db8::zz"},
			want:   netip.MustParseAddr("10.0.0.10"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remote
			for _, value := range tt.xff {
				req.Header.Add("X-Forwarded-For", value)
			}
			if got := resolver.resolve(req); got != tt.want {
				t.Fatalf("resolve() = %s, want %s", got, tt.want)
			}
		})
	}
}
