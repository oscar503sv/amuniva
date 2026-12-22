// Package resend sends transactional email through the Resend HTTP API.
package resend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
)

const (
	baseURL          = "https://api.resend.com"
	maxResponseBytes = 64 << 10
)

var (
	ErrRetryable = fmt.Errorf("retryable resend error: %w", email.ErrRetryable)
	ErrPermanent = fmt.Errorf("permanent resend error: %w", email.ErrPermanent)
	ErrTimeout   = errors.New("resend transport timed out")
	ErrNetwork   = errors.New("resend network error")
)

type sendError struct {
	class  error
	status int
}

func (err *sendError) Error() string {
	if err.status == 0 {
		return err.class.Error()
	}
	return fmt.Sprintf("%s (HTTP %d)", err.class, err.status)
}

func (err *sendError) Unwrap() error { return err.class }

type Sender struct {
	from, apiKey, baseURL string
	client                http.Client
}

var _ email.Sender = (*Sender)(nil)

func New(from, apiKey string) (*Sender, error) {
	return newSender(from, apiKey, nil)
}

// The override is package-private so production callers always use baseURL.
func newSender(from, apiKey string, testOption func(*Sender)) (*Sender, error) {
	if _, err := mail.ParseAddress(from); err != nil || email.HasHeaderControl(from) {
		return nil, errors.New("EMAIL_FROM must be a valid email address")
	}
	if !visibleASCII(apiKey) {
		return nil, errors.New("RESEND_API_KEY_FILE must contain a valid API key")
	}
	sender := &Sender{
		from: from, apiKey: apiKey, baseURL: baseURL,
		client: http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	if testOption != nil {
		testOption(sender)
	}
	return sender, nil
}

func (sender *Sender) Send(ctx context.Context, message email.Message, idempotencyKey string) error {
	if len(idempotencyKey) > 256 || !visibleASCII(idempotencyKey) {
		return fmt.Errorf("%w: invalid idempotency key", ErrPermanent)
	}
	if err := email.ValidateSubject(message.Subject); err != nil {
		return fmt.Errorf("%w: %w", ErrPermanent, err)
	}
	if !email.ValidSupport(message.ReplyTo) ||
		email.HasHeaderControl(message.To) || email.HasHeaderControl(sender.from) {
		return fmt.Errorf("%w: invalid email address header", ErrPermanent)
	}
	headers, err := message.DeliveryHeaders()
	if err != nil {
		return ErrPermanent
	}
	payload, err := json.Marshal(struct {
		Headers map[string]string `json:"headers,omitempty"`
		From    string            `json:"from"`
		ReplyTo string            `json:"reply_to"`
		To      []string          `json:"to"`
		Subject string            `json:"subject"`
		HTML    string            `json:"html"`
		Text    string            `json:"text"`
	}{headers, sender.from, message.ReplyTo, []string{message.To}, message.Subject, message.HTML, message.Text})
	if err != nil {
		return ErrPermanent
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sender.baseURL+"/emails", bytes.NewReader(payload))
	if err != nil {
		return ErrPermanent
	}
	req.Header.Set("Authorization", "Bearer "+sender.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)
	req.Header.Set("User-Agent", "amuniva-worker")

	response, err := sender.client.Do(req)
	if err != nil {
		return retryableTransportError(ctx, err)
	}
	defer func() { _ = response.Body.Close() }()
	// The status determines the outcome. Discard the bounded body even when
	// it contains echoed request data or the connection ends early. A request
	// timeout or caller cancellation during the read is still a transport
	// failure, not a successful delivery.
	_, copyErr := io.Copy(io.Discard, io.LimitReader(response.Body, maxResponseBytes))
	if copyErr != nil && (ctx.Err() != nil || isTimeout(copyErr)) {
		return retryableTransportError(ctx, copyErr)
	}

	status := response.StatusCode
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusTooManyRequests || (status >= 500 && status < 600):
		return &sendError{class: ErrRetryable, status: status}
	default:
		return &sendError{class: ErrPermanent, status: status}
	}
}

func retryableTransportError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%w: %w", ErrRetryable, ctxErr)
	}
	if isTimeout(err) {
		return fmt.Errorf("%w: %w", ErrRetryable, ErrTimeout)
	}
	return fmt.Errorf("%w: %w", ErrRetryable, ErrNetwork)
}

// isTimeout inspects every wrapper in the chain because url.Error.Timeout only
// checks its direct cause and net/http can wrap transport failures.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	for current := err; current != nil; current = errors.Unwrap(current) {
		var networkErr net.Error
		if errors.As(current, &networkErr) && networkErr.Timeout() {
			return true
		}
	}
	return false
}

func visibleASCII(value string) bool {
	return value != "" && strings.IndexFunc(value, func(r rune) bool {
		return r <= ' ' || r > '~'
	}) == -1
}
