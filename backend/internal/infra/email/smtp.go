package email

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const smtpTimeout = 10 * time.Second

var (
	// ErrSMTPPermanent identifies an SMTP failure that retrying will not fix.
	ErrSMTPPermanent = fmt.Errorf("permanent smtp email error: %w", ErrPermanent)
	// ErrSMTPRetryable identifies a temporary SMTP transport or server failure.
	ErrSMTPRetryable = fmt.Errorf("retryable smtp email error: %w", ErrRetryable)
)

// SMTPSender delivers email to the local Mailpit sandbox without TLS or auth.
// Construction only accepts Mailpit on the internal Compose network or
// loopback, and the driver is additionally gated by development configuration.
type SMTPSender struct {
	addr           string
	envelopeFrom   string
	envelopeHeader string
	fromDomain     string
	logger         *slog.Logger
	now            func() time.Time
}

var _ Sender = (*SMTPSender)(nil)

func NewSMTPSender(addr, from string, logger *slog.Logger) (*SMTPSender, error) {
	if !validLocalSMTPAddr(addr) {
		return nil, errors.New("SMTP_ADDR must point to mailpit or a loopback host on a valid port")
	}
	if from == "" || HasHeaderControl(from) {
		return nil, errors.New("EMAIL_FROM must be a valid email address")
	}
	address, err := mail.ParseAddress(from)
	if err != nil || address.Address == "" || HasHeaderControl(address.Address) {
		return nil, errors.New("EMAIL_FROM must be a valid email address")
	}
	at := strings.LastIndexByte(address.Address, '@')
	if at <= 0 || at == len(address.Address)-1 || HasHeaderControl(address.Address[at+1:]) {
		return nil, errors.New("EMAIL_FROM must be a valid email address")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &SMTPSender{
		addr:           addr,
		envelopeFrom:   address.Address,
		envelopeHeader: address.String(),
		fromDomain:     address.Address[at+1:],
		logger:         logger,
		now:            time.Now,
	}, nil
}

func validLocalSMTPAddr(addr string) bool {
	if addr == "" || HasHeaderControl(addr) {
		return false
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return false
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return false
	}
	if isASCII(host) {
		lowerHost := strings.ToLower(host)
		if lowerHost == "mailpit" || lowerHost == "localhost" {
			return true
		}
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isASCII(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= 0x80 {
			return false
		}
	}
	return true
}

func validIdempotencyKey(key string) bool {
	if key == "" || len(key) > 256 || !utf8.ValidString(key) {
		return false
	}
	return strings.IndexFunc(key, func(r rune) bool {
		return r <= ' ' || r > '~'
	}) == -1
}

func (sender *SMTPSender) Send(ctx context.Context, message Message, idempotencyKey string) error {
	if !validIdempotencyKey(idempotencyKey) {
		return fmt.Errorf("%w: invalid idempotency key", ErrSMTPPermanent)
	}
	raw, recipient, err := sender.buildMessage(message, sender.now())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSMTPPermanent, err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrSMTPRetryable, err)
	}

	timeout := smtpTimeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("%w: %w", ErrSMTPRetryable, context.DeadlineExceeded)
		}
		if remaining < timeout {
			timeout = remaining
		}
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", sender.addr)
	if err != nil {
		return smtpSendError(ctx, err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return smtpSendError(ctx, err)
	}
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()

	client, err := smtp.NewClient(conn, "localhost")
	if err != nil {
		return smtpSendError(ctx, err)
	}
	if err := client.Mail(sender.envelopeFrom); err != nil {
		return smtpSendError(ctx, err)
	}
	if err := client.Rcpt(recipient); err != nil {
		return smtpSendError(ctx, err)
	}
	writer, err := client.Data()
	if err != nil {
		return smtpSendError(ctx, err)
	}
	if _, err := writer.Write(raw); err != nil {
		_ = writer.Close()
		return smtpSendError(ctx, err)
	}
	if err := writer.Close(); err != nil {
		return smtpSendError(ctx, err)
	}
	_ = client.Quit()
	sender.logger.InfoContext(ctx, "email delivery submitted", "email_kind", message.kind, "locale", message.locale, "idempotency_key", idempotencyKey)
	return nil
}

func (sender *SMTPSender) buildMessage(message Message, now time.Time) ([]byte, string, error) {
	if err := ValidateSubject(message.Subject); err != nil {
		return nil, "", err
	}
	if !ValidSupport(message.ReplyTo) {
		return nil, "", errors.New("invalid reply address")
	}
	if message.To == "" || HasHeaderControl(message.To) {
		return nil, "", errors.New("invalid email recipient")
	}
	recipient, err := mail.ParseAddress(message.To)
	if err != nil || recipient.Address == "" || HasHeaderControl(recipient.Address) ||
		strings.IndexFunc(recipient.Address, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return nil, "", errors.New("invalid email recipient")
	}

	var body bytes.Buffer
	multipartWriter := multipart.NewWriter(&body)
	textPart, err := multipartWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, "", errors.New("could not build email message")
	}
	textWriter := quotedprintable.NewWriter(textPart)
	if _, err := textWriter.Write([]byte(message.Text)); err != nil {
		return nil, "", errors.New("could not build email message")
	}
	if err := textWriter.Close(); err != nil {
		return nil, "", errors.New("could not build email message")
	}
	htmlPart, err := multipartWriter.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, "", errors.New("could not build email message")
	}
	htmlWriter := quotedprintable.NewWriter(htmlPart)
	if _, err := htmlWriter.Write([]byte(message.HTML)); err != nil {
		return nil, "", errors.New("could not build email message")
	}
	if err := htmlWriter.Close(); err != nil {
		return nil, "", errors.New("could not build email message")
	}
	if err := multipartWriter.Close(); err != nil {
		return nil, "", errors.New("could not build email message")
	}

	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		return nil, "", errors.New("could not generate message id")
	}
	messageID := "<" + hex.EncodeToString(idBytes[:]) + "@" + sender.fromDomain + ">"
	contentType := mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": multipartWriter.Boundary()})

	headers, err := message.DeliveryHeaders()
	if err != nil {
		return nil, "", err
	}
	var raw bytes.Buffer
	for name, value := range headers {
		raw.WriteString(name + ": " + value + "\r\n")
	}
	raw.WriteString("Reply-To: " + message.ReplyTo + "\r\n")
	raw.WriteString("From: " + sender.envelopeHeader + "\r\n")
	raw.WriteString("To: " + recipient.String() + "\r\n")
	raw.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", message.Subject) + "\r\n")
	raw.WriteString("Date: " + now.UTC().Format(time.RFC1123Z) + "\r\n")
	raw.WriteString("Message-ID: " + messageID + "\r\n")
	raw.WriteString("MIME-Version: 1.0\r\n")
	raw.WriteString("Content-Type: " + contentType + "\r\n")
	raw.WriteString("\r\n")
	raw.Write(body.Bytes())
	return raw.Bytes(), recipient.Address, nil
}

func smtpSendError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%w: %w", ErrSMTPRetryable, ctxErr)
	}
	var protocolError *textproto.Error
	if errors.As(err, &protocolError) {
		if protocolError.Code >= 500 {
			return fmt.Errorf("%w: smtp server rejected message", ErrSMTPPermanent)
		}
		return fmt.Errorf("%w: smtp server temporary failure", ErrSMTPRetryable)
	}
	return fmt.Errorf("%w: smtp transport failure", ErrSMTPRetryable)
}
