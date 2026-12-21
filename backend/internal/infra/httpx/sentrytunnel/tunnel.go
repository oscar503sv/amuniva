// Package sentrytunnel routes the API SDK through the private Caddy listener.
package sentrytunnel

import (
	"net/http"
	"time"
)

// Keep the public DSN in the SDK envelope. Only the network destination changes.
// The private listener accepts the API's network and the configured project only.
type tunnelTransport struct{ next http.RoundTripper }

func (t tunnelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	local := req.Clone(req.Context())
	local.URL.Scheme = "http"
	local.URL.Host = "sentry-proxy:8090"
	local.Host = local.URL.Host
	return t.next.RoundTrip(local)
}

func NewClient() *http.Client {
	return &http.Client{
		Transport:     tunnelTransport{next: &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second}},
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
