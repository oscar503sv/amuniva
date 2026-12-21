package sentrytunnel

import (
	"bufio"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
)

type receiver func(*http.Request) (*http.Response, error)

func (r receiver) RoundTrip(req *http.Request) (*http.Response, error) { return r(req) }

func TestSDKEnvelopeThroughTunnel(t *testing.T) {
	const dsn = "https://public@collector.invalid/42"
	client := NewClient()
	delivered := make(chan bool, 1)
	client.Transport = tunnelTransport{next: receiver(func(req *http.Request) (*http.Response, error) {
		defer func() { _ = req.Body.Close() }()
		// Caddy removes authentication headers, so the envelope must remain
		// self-contained and readable without Content-Encoding.
		var header struct{ Dsn string }
		line, err := bufio.NewReader(req.Body).ReadBytes('\n')
		delivered <- req.Method == "POST" && req.URL.String() == "http://sentry-proxy:8090/api/42/envelope/" &&
			req.Host == "sentry-proxy:8090" && req.Header.Get("Content-Encoding") == "" &&
			err == nil && json.Unmarshal(line, &header) == nil && header.Dsn == dsn
		return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
	})}
	sdk, err := sentry.NewClient(sentry.ClientOptions{Dsn: dsn, HTTPClient: client, DisableClientReports: true})
	if err != nil {
		t.Fatal("could not configure test SDK")
	}
	defer sdk.Close()
	sdk.CaptureEvent(sentry.NewEvent(), nil, nil)
	if !sdk.Flush(2*time.Second) || len(delivered) != 1 || !<-delivered {
		t.Fatal("expected one authenticated envelope on the private project path")
	}
}
