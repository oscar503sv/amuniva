package monitoring

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
)

func TestBeforeSendRebuildsEvent(t *testing.T) {
	const secret = "Ana ana@example.test 9283.55 #token=private Cookie: session=private 192.0.2.1 account note"
	dirty := &sentry.Event{
		Message: secret, Transaction: secret, ServerName: secret, Release: secret, Environment: secret,
		Request:  &sentry.Request{URL: secret, Data: secret, QueryString: secret, Cookies: secret, Headers: map[string]string{"Authorization": secret}},
		User:     sentry.User{ID: secret, Email: secret, IPAddress: secret},
		Contexts: map[string]sentry.Context{"extra": {"body": secret}}, Tags: map[string]string{"private": secret},
		Exception:   []sentry.Exception{{Type: secret, Value: secret}},
		Breadcrumbs: []*sentry.Breadcrumb{{Message: secret}}, Fingerprint: []string{secret},
		Attachments: []*sentry.Attachment{{Payload: []byte(secret)}},
	}
	filter := beforeSend("test", "abc")
	if filter(dirty, nil) != nil || filter(dirty, &sentry.EventHint{Data: incident{status: 403}}) != nil {
		t.Fatal("unclassified event or 4xx escaped")
	}
	for _, failure := range []incident{{worker: true}, {route: "GET /items/{id}"}, {status: 500}} {
		got := filter(dirty, &sentry.EventHint{Data: failure, RecoveredException: secret})
		if got == nil || got.Transaction != failure.route || got.Request != nil || len(got.Attachments) != 0 {
			t.Fatal("unexpected event")
		}
		data, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range strings.Fields(secret) {
			if strings.Contains(string(data), part) {
				t.Fatal("private event data escaped")
			}
		}
	}
}

func TestDisabledAndInvalidDSN(t *testing.T) {
	t.Setenv("SENTRY_DSN", "")
	ctx, closeClient, err := Start(t.Context())
	if err != nil || ctx.Value(clientKey{}) != nil {
		t.Fatal("empty DSN enabled monitoring")
	}
	WorkerPanic(ctx)
	closeClient()
	for _, dsn := range []string{
		"https://private-key@%", "https://public:private-key@example.test/1",
		"http://public@example.test/1", "https://public@example.test/1?token=private-key",
	} {
		t.Setenv("SENTRY_DSN", dsn)
		if _, _, err := Start(t.Context()); err == nil || strings.Contains(err.Error(), "private-key") {
			t.Fatal("unsafe configuration error")
		}
	}
}
