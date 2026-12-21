package httpx

import (
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/ratelimit"
)

// RegisterMonitoringAdmission authorizes Caddy's bodyless quota subrequest.
// The edge resolves the visitor via trusted_proxies_strict, then replaces ALL
// request headers. Never accept the visitor address from a public peer.
func RegisterMonitoringAdmission(mux Router, proxies []netip.Prefix, now func() time.Time) {
	burst := ratelimit.New[netip.Addr](5, time.Minute, 4096, now)
	daily := ratelimit.New[netip.Addr](50, 24*time.Hour, 16384, now)
	mux.HandleFunc("GET /monitoring/admit", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Fail closed if a proxy change starts forwarding the original URI.
		if r.URL.RawQuery != "" || r.Header.Values("X-Forwarded-Uri") != nil || r.Header.Values("X-Forwarded-Method") != nil {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.")
			return
		}
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !slices.ContainsFunc(proxies, func(p netip.Prefix) bool { return p.Contains(peer.Addr().Unmap()) }) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.")
			return
		}
		ip, err := netip.ParseAddr(r.Header.Get("X-Monitoring-Client"))
		if err != nil || ip.Zone() != "" || len(r.Header.Values("X-Monitoring-Client")) != 1 {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.")
			return
		}
		ip = ip.Unmap()
		if ip.Is6() {
			ip = netip.PrefixFrom(ip, 64).Masked().Addr()
		}
		if retry := burst.Attempt(ip); retry > 0 {
			WriteRateLimit(w, retry)
			return
		}
		if retry := daily.Attempt(ip); retry > 0 {
			WriteRateLimit(w, retry)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
