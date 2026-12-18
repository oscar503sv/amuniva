package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIPResolver resolves the client address used by rate limiters. It only
// trusts X-Forwarded-For when the direct peer is one of the configured proxies.
type clientIPResolver struct {
	trusted []netip.Prefix
}

func newClientIPResolver(trusted []netip.Prefix) clientIPResolver {
	return clientIPResolver{trusted: trusted}
}

func (r clientIPResolver) resolve(req *http.Request) netip.Addr {
	peer := parsePeerAddr(req.RemoteAddr)
	if !peer.IsValid() || !r.isTrusted(peer) {
		return peer
	}
	if ip, ok := r.forwardedFor(req.Header.Values("X-Forwarded-For")); ok {
		return ip
	}
	return peer
}

func (r clientIPResolver) isTrusted(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	for _, prefix := range r.trusted {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// forwardedFor walks the chain from right to left, skipping trusted proxies,
// and returns the first untrusted address. A missing or malformed chain falls
// back to the direct peer. If every hop is trusted, the peer is used as well.
func (r clientIPResolver) forwardedFor(values []string) (netip.Addr, bool) {
	if len(values) == 0 {
		return netip.Addr{}, false
	}
	parsed := make([]netip.Addr, 0, len(values))
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				return netip.Addr{}, false
			}
			ip, err := netip.ParseAddr(part)
			if err != nil || ip.Zone() != "" {
				return netip.Addr{}, false
			}
			parsed = append(parsed, ip.Unmap())
		}
	}
	for i := len(parsed) - 1; i >= 0; i-- {
		if !r.isTrusted(parsed[i]) {
			return parsed[i], true
		}
	}
	return netip.Addr{}, false
}

func parsePeerAddr(remote string) netip.Addr {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return netip.Addr{}
	}
	host := remote
	if splitHost, _, err := net.SplitHostPort(remote); err == nil {
		host = splitHost
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return ip.WithZone("").Unmap()
}
