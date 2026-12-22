package resend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

var fixtureMessage = func() email.Message {
	m, err := email.Render(email.KindWelcome, email.LocaleEN, email.WelcomeData{Action: email.Action{To: "private@example.com", ActionURL: "https://example.test/app"}})
	if err != nil {
		panic(err)
	}
	return m
}()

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
					"from": fixtureFrom, "reply_to": email.DefaultSupport, "to": []any{fixtureMessage.To}, "subject": fixtureMessage.Subject,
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
				if errors.Is(tc.want, ErrPermanent) && (!email.IsPermanent(err) || email.IsRetryable(err)) {
					t.Fatal("expected permanent shared classification")
				}
				if errors.Is(tc.want, ErrRetryable) && (!email.IsRetryable(err) || email.IsPermanent(err)) {
					t.Fatal("expected retryable shared classification")
				}
				if err.Error() != fmt.Sprintf("%s (HTTP %d)", tc.want, tc.status) {
					t.Fatal("unexpected Resend error text")
				}
			}
		})
	}
}

func TestSendTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emails" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		// Hold the response past the client timeout. Returning when
		// r.Context().Done() closes lets net/http emit an implicit 200 OK
		// that can race the timeout and reach the client as a false success.
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	// Warm the pooled TLS connection so the timed request waits for response
	// headers instead of spending its budget on the handshake.
	warmup, err := server.Client().Get(server.URL + "/warmup")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, warmup.Body)
	if err := warmup.Body.Close(); err != nil {
		t.Fatal(err)
	}
	sender := testSender(t, server)
	sender.client.Timeout = 100 * time.Millisecond
	assertTimeout(t, sender.Send(t.Context(), fixtureMessage, fixtureEvent))
}

func TestSendTimeoutHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		<-release
	}()
	defer func() {
		close(release)
		_ = listener.Close()
		<-done
	}()
	sender, err := newSender(fixtureFrom, fixtureKey, func(sender *Sender) {
		sender.baseURL = "https://" + listener.Addr().String()
		sender.client.Transport = &http.Transport{}
	})
	if err != nil {
		t.Fatal(err)
	}
	sender.client.Timeout = 25 * time.Millisecond
	assertTimeout(t, sender.Send(t.Context(), fixtureMessage, fixtureEvent))
}

func TestSendTimeoutBody(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Length", "64")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "partial")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-release
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	sender := testSender(t, server)
	sender.client.Timeout = 50 * time.Millisecond
	assertTimeout(t, sender.Send(t.Context(), fixtureMessage, fixtureEvent))
}

type timeoutTestError struct{}

func (timeoutTestError) Error() string   { return "timeout" }
func (timeoutTestError) Timeout() bool   { return true }
func (timeoutTestError) Temporary() bool { return true }

type staticTransport struct{ err error }

func (transport staticTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, transport.err
}

func TestSendTimeoutWrappedTransportError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"wrapped deadline exceeded", fmt.Errorf("during handshake: %w", context.DeadlineExceeded)},
		{"wrapped net timeout", fmt.Errorf("during headers: %w", timeoutTestError{})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender, err := newSender(fixtureFrom, fixtureKey, func(sender *Sender) {
				sender.client.Transport = staticTransport{err: tc.err}
			})
			if err != nil {
				t.Fatal(err)
			}
			assertTimeout(t, sender.Send(t.Context(), fixtureMessage, fixtureEvent))
		})
	}
}

func TestSendCallerContext(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request reached Resend with a finished context")
	}))
	defer server.Close()
	sender := testSender(t, server)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	for _, ctx := range []context.Context{canceled, expired} {
		err := sender.Send(ctx, fixtureMessage, fixtureEvent)
		if !errors.Is(err, ErrRetryable) || !errors.Is(err, ctx.Err()) ||
			errors.Is(err, ErrTimeout) || errors.Is(err, ErrNetwork) {
			t.Fatal("expected retryable error wrapping the caller context error")
		}
		assertRedacted(t, err)
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New(fixtureKey)
}

func TestSendNetworkError(t *testing.T) {
	sender, err := newSender(fixtureFrom, fixtureKey, func(sender *Sender) {
		sender.client.Transport = failingTransport{}
	})
	if err != nil {
		t.Fatal(err)
	}
	err = sender.Send(t.Context(), fixtureMessage, fixtureEvent)
	if !errors.Is(err, ErrRetryable) || !errors.Is(err, ErrNetwork) || errors.Is(err, ErrTimeout) {
		t.Fatal("expected a retryable network error")
	}
	assertRedacted(t, err)
}

func TestSendRejectsInvalidHeaders(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid email headers reached Resend")
	}))
	defer server.Close()
	sender := testSender(t, server)
	message := fixtureMessage
	message.Subject += "\r\nBcc: inbox@example.com"
	err := sender.Send(t.Context(), message, fixtureEvent)
	if !errors.Is(err, ErrPermanent) || !errors.Is(err, email.ErrInvalidSubject) {
		t.Fatal("expected a permanent invalid subject error")
	}
	assertRedacted(t, err)

	message = fixtureMessage
	message.To += "\r\nBcc: inbox@example.com"
	if err := sender.Send(t.Context(), message, fixtureEvent); !errors.Is(err, ErrPermanent) {
		t.Fatal("expected a permanent invalid recipient error")
	}
	message = fixtureMessage
	message.ReplyTo += "\r\nBcc: inbox@example.com"
	if err := sender.Send(t.Context(), message, fixtureEvent); !errors.Is(err, ErrPermanent) {
		t.Fatal("expected a permanent invalid reply-to error")
	}
	sender.from += "\r\n"
	if err := sender.Send(t.Context(), fixtureMessage, fixtureEvent); !errors.Is(err, ErrPermanent) {
		t.Fatal("expected a permanent invalid sender error")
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

func assertTimeout(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrRetryable) || !errors.Is(err, ErrTimeout) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNetwork) {
		t.Fatal("expected retryable timeout")
	}
	assertRedacted(t, err)
}

func assertRedacted(t *testing.T, err error) {
	t.Helper()
	for _, value := range []string{fixtureKey, fixtureMessage.To, fixtureMessage.Subject, fixtureMessage.HTML, fixtureMessage.Text} {
		if strings.Contains(err.Error(), value) {
			t.Fatal("Resend error leaked request data")
		}
	}
}

func TestOptionalDelivery(t *testing.T) {
	const link = "https://example.test/email/unsubscribe?token=fixture"
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var data struct{ Headers map[string]string }
		if json.NewDecoder(r.Body).Decode(&data) != nil || data.Headers["List-Unsubscribe"] != "<"+link+">" || data.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
			t.Error("missing unsubscribe headers")
		}
		w.WriteHeader(200)
	}))
	defer server.Close()
	sender := testSender(t, server)
	for _, enabled := range []bool{false, true} {
		m, err := email.Render(email.KindJoined, email.LocaleES, email.HouseholdNoticeData{Action: email.Action{To: "demo@example.test", ActionURL: "https://example.test/app"}, HouseholdName: "Casa", Preferences: email.Preferences{Household: enabled}, UnsubscribeURL: link})
		if err != nil {
			t.Fatal(err)
		}
		err = sender.Send(t.Context(), m, fixtureEvent)
		if (err == nil) != enabled {
			t.Fatal("incorrect delivery policy")
		}
	}
	if calls != 1 {
		t.Fatal("unexpected number of requests")
	}
}
