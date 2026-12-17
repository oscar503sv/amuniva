package resend

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
)

const (
	fixtureKey   = "fixture-api-key"
	fixtureFrom  = "Amuniva <no-reply@mail.amuniva.com>"
	fixtureEvent = "fixture-event"
)

var fixtureMessage = email.Message{
	To: "private@example.com", Subject: "private subject", HTML: "<p>private HTML</p>", Text: "private plain text",
}

func testSender(t *testing.T, server *httptest.Server) *Sender {
	t.Helper()
	sender, err := newSender(fixtureFrom, fixtureKey, func(sender *Sender) {
		sender.baseURL = server.URL
		sender.client.Transport = server.Client().Transport
	})
	if err != nil {
		t.Fatal(err)
	}
	return sender
}

func TestSend(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		want     error
		oversize bool
	}{
		{"success", 200, nil, false},
		{"rate limited", 429, ErrRetryable, false},
		{"server error", 500, ErrRetryable, false},
		{"bad request", 400, ErrPermanent, false},
		{"invalid payload", 422, ErrPermanent, false},
		{"oversize response", 500, ErrRetryable, true},
		{"redirect", 307, ErrPermanent, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/emails" ||
					r.Header.Get("Authorization") != "Bearer "+fixtureKey ||
					r.Header.Get("Idempotency-Key") != fixtureEvent ||
					r.Header.Get("Content-Type") != "application/json" ||
					r.Header.Get("User-Agent") != "amuniva-worker" {
					t.Error("unexpected Resend method, path or headers")
				}
				var payload map[string]any
				want := map[string]any{
					"from": fixtureFrom, "to": []any{fixtureMessage.To}, "subject": fixtureMessage.Subject,
					"html": fixtureMessage.HTML, "text": fixtureMessage.Text,
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !reflect.DeepEqual(payload, want) {
					t.Error("unexpected Resend request payload")
				}
				w.Header().Set("Location", "/unexpected")
				w.WriteHeader(tc.status)
				if tc.oversize {
					_, _ = io.WriteString(w, strings.Repeat("x", maxResponseBytes+1))
				}
				_, _ = fmt.Fprint(w, fixtureKey, fixtureMessage.To, fixtureMessage.Subject, fixtureMessage.HTML, fixtureMessage.Text)
			}))
			defer server.Close()
			err := testSender(t, server).Send(t.Context(), fixtureMessage, fixtureEvent)
			if !errors.Is(err, tc.want) {
				t.Fatal("unexpected Resend error class")
			}
			if err != nil {
				assertRedacted(t, err)
				if err.Error() != fmt.Sprintf("%s (HTTP %d)", tc.want, tc.status) {
					t.Fatal("unexpected Resend error text")
				}
			}
		})
	}
}

func TestSendTimeout(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()
	sender := testSender(t, server)
	sender.client.Timeout = 100 * time.Millisecond
	if err := sender.Send(t.Context(), fixtureMessage, fixtureEvent); errors.Is(err, ErrRetryable) {
		assertRedacted(t, err)
	} else {
		t.Fatal("expected retryable timeout")
	}
}

func TestInvalidIdempotencyKey(t *testing.T) {
	sender, err := New(fixtureFrom, fixtureKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", " ", strings.Repeat("k", 257), "event\nkey"} {
		if err := sender.Send(t.Context(), fixtureMessage, key); !errors.Is(err, ErrPermanent) {
			t.Fatal("expected permanent error for invalid idempotency key")
		}
	}
}

func assertRedacted(t *testing.T, err error) {
	t.Helper()
	for _, value := range []string{fixtureKey, fixtureMessage.To, fixtureMessage.Subject, fixtureMessage.HTML, fixtureMessage.Text} {
		if strings.Contains(err.Error(), value) {
			t.Fatal("Resend error leaked request data")
		}
	}
}
