package email

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	smtpFixtureFrom  = "Amuniva <no-reply@mail.amuniva.com>"
	smtpFixtureEvent = "fixture-event"
	smtpFixtureToken = "secret-token-value"
)

func normalizeCRLF(value string) string {
	return strings.ReplaceAll(value, "\r\n", "\n")
}

func smtpFixtureMessage(t *testing.T) Message {
	t.Helper()
	message, err := Render(KindVerifyEmail, LocaleES, VerifyEmailData{
		Action: Action{
			To:        recipient,
			ActionURL: "https://amuniva.example/verify-email#token=" + smtpFixtureToken,
		},
		ExpiresInMinutes: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func TestSMTPMessageMIMEAndHeaders(t *testing.T) {
	var logOutput bytes.Buffer
	sender, err := NewSMTPSender("mailpit:1025", smtpFixtureFrom, slog.New(slog.NewJSONHandler(&logOutput, nil)))
	if err != nil {
		t.Fatal(err)
	}
	message := smtpFixtureMessage(t)
	fixedNow := time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC)
	raw, envelopeTo, err := sender.buildMessage(message, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if envelopeTo != recipient {
		t.Fatal("unexpected SMTP envelope recipient")
	}
	if !bytes.Contains(raw, []byte("\r\n")) || bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte("\n")) {
		t.Fatal("SMTP message headers must use CRLF line endings")
	}

	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header.Get("Reply-To") != DefaultSupport {
		t.Fatal("missing Reply-To")
	}
	from, err := mail.ParseAddress(parsed.Header.Get("From"))
	if err != nil || from.Address != "no-reply@mail.amuniva.com" || from.Name != "Amuniva" {
		t.Fatal("unexpected From header")
	}
	toHeader, err := mail.ParseAddress(parsed.Header.Get("To"))
	if err != nil || toHeader.Address != recipient {
		t.Fatalf("unexpected To header %q", parsed.Header.Get("To"))
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || subject != message.Subject {
		t.Fatal("unexpected Subject header")
	}
	if !regexp.MustCompile(`^<[0-9a-f]{32}@mail\.amuniva\.com>$`).MatchString(parsed.Header.Get("Message-ID")) {
		t.Fatal("missing or invalid Message-ID header")
	}
	date, err := mail.ParseDate(parsed.Header.Get("Date"))
	if err != nil || !date.Equal(fixedNow) {
		t.Fatal("unexpected Date header")
	}
	if parsed.Header.Get("MIME-Version") != "1.0" {
		t.Fatal("missing MIME-Version header")
	}
	mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" || params["boundary"] == "" {
		t.Fatal("expected multipart/alternative Content-Type with boundary")
	}

	parts := multipart.NewReader(parsed.Body, params["boundary"])
	textPart, err := parts.NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(textPart.Header.Get("Content-Type"), "text/plain") ||
		textPart.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
		t.Fatal("unexpected plain text part headers")
	}
	textBody, err := io.ReadAll(quotedprintable.NewReader(textPart))
	if err != nil || normalizeCRLF(string(textBody)) != normalizeCRLF(message.Text) {
		t.Fatal("plain text part does not match template output")
	}
	htmlPart, err := parts.NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(htmlPart.Header.Get("Content-Type"), "text/html") ||
		htmlPart.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
		t.Fatal("unexpected HTML part headers")
	}
	htmlBody, err := io.ReadAll(quotedprintable.NewReader(htmlPart))
	if err != nil || normalizeCRLF(string(htmlBody)) != normalizeCRLF(message.HTML) {
		t.Fatal("HTML part does not match template output")
	}
	if _, err := parts.NextRawPart(); err != io.EOF {
		t.Fatal("expected exactly two MIME parts")
	}
	if logOutput.Len() != 0 {
		t.Fatal("message construction must not log")
	}
}

func TestSMTPRejectsHeaderInjection(t *testing.T) {
	for _, from := range []string{
		"Amuniva <no-reply@mail.amuniva.com>\r\nBcc: private@example.com",
		"Amuniva\r\n <no-reply@mail.amuniva.com>",
		"Amuniva <no-reply@mail.amuniva.com>\nX: y",
	} {
		if _, err := NewSMTPSender("127.0.0.1:1025", from, slog.Default()); err == nil {
			t.Fatalf("accepted From header injection %q", from)
		}
	}
	sender, err := NewSMTPSender("127.0.0.1:1025", smtpFixtureFrom, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	message := smtpFixtureMessage(t)
	for _, tc := range []struct {
		name   string
		mutate func(*Message)
	}{
		{"reply-to CRLF", func(m *Message) { m.ReplyTo = recipient + "\r\nBcc: other@example.com" }},
		{"recipient CRLF", func(m *Message) { m.To = recipient + "\r\nBcc: other@example.com" }},
		{"recipient LF", func(m *Message) { m.To = recipient + "\nBcc: other@example.com" }},
		{"subject CRLF", func(m *Message) { m.Subject = "Verify\r\nBcc: other@example.com" }},
		{"subject LF", func(m *Message) { m.Subject = "Verify\nBcc: other@example.com" }},
		{"recipient invalid", func(m *Message) { m.To = "private-input" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := message
			tc.mutate(&invalid)
			err := sender.Send(t.Context(), invalid, smtpFixtureEvent)
			if !errors.Is(err, ErrSMTPPermanent) {
				t.Fatalf("expected permanent rejection, got %v", err)
			}
			for _, secret := range []string{recipient, "private-input", "other@example.com", "Verify"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("header rejection error leaked message data")
				}
			}
			if tc.name == "subject CRLF" || tc.name == "subject LF" {
				if !errors.Is(err, ErrInvalidSubject) {
					t.Fatal("expected typed invalid subject error")
				}
			}
		})
	}

	for _, addr := range []string{"smtp.example.com:25", "10.0.0.2:1025", "mailpit:0", "mailpit", "", "localhoſt:1025"} {
		if _, err := NewSMTPSender(addr, smtpFixtureFrom, slog.Default()); err == nil {
			t.Fatalf("accepted non-local SMTP address %q", addr)
		}
	}
	if _, err := NewSMTPSender("[::ffff:127.0.0.1]:1025", smtpFixtureFrom, slog.Default()); err != nil {
		t.Fatalf("rejected IPv4-mapped loopback SMTP address: %v", err)
	}
}

func TestSMTPSendRejectsInvalidIdempotencyKey(t *testing.T) {
	sender, err := NewSMTPSender("127.0.0.1:1", smtpFixtureFrom, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "bad\nkey", "bad key", strings.Repeat("k", 257)} {
		err := sender.Send(t.Context(), smtpFixtureMessage(t), key)
		if !errors.Is(err, ErrSMTPPermanent) {
			t.Fatalf("accepted invalid idempotency key %q", key)
		}
	}
}

type smtpEnvelope struct {
	from string
	to   []string
	data []byte
}

func startFakeSMTP(t *testing.T, rejectRcpt string) (string, <-chan smtpEnvelope) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	captured := make(chan smtpEnvelope, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(conn)
		writer := bufio.NewWriter(conn)
		write := func(line string) bool {
			if _, err := writer.WriteString(line + "\r\n"); err != nil {
				return false
			}
			return writer.Flush() == nil
		}
		if !write("220 localhost ESMTP") {
			return
		}
		var envelope smtpEnvelope
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				if _, err := writer.WriteString("250-localhost\r\n250 OK\r\n"); err != nil || writer.Flush() != nil {
					return
				}
			case strings.HasPrefix(upper, "MAIL FROM:"):
				envelope.from = smtpEnvelopeAddress(line[len("MAIL FROM:"):])
				if !write("250 OK") {
					return
				}
			case strings.HasPrefix(upper, "RCPT TO:"):
				if rejectRcpt != "" {
					if !write(rejectRcpt) {
						return
					}
					continue
				}
				envelope.to = append(envelope.to, smtpEnvelopeAddress(line[len("RCPT TO:"):]))
				if !write("250 OK") {
					return
				}
			case upper == "DATA":
				if !write("354 End data with <CR><LF>.<CR><LF>") {
					return
				}
				data, err := textproto.NewReader(reader).ReadDotBytes()
				if err != nil {
					return
				}
				envelope.data = data
				if !write("250 OK") {
					return
				}
			case upper == "QUIT":
				_ = write("221 Bye")
				captured <- envelope
				return
			default:
				if !write("500 Unknown command") {
					return
				}
			}
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	return listener.Addr().String(), captured
}

func smtpEnvelopeAddress(value string) string {
	value = strings.TrimSpace(value)
	if index := strings.IndexByte(value, '>'); index >= 0 {
		value = value[:index]
	}
	value = strings.TrimPrefix(value, "<")
	return strings.TrimSpace(value)
}

func TestSMTPSendToFakeServer(t *testing.T) {
	addr, captured := startFakeSMTP(t, "")
	var logOutput bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	sender, err := NewSMTPSender(addr, smtpFixtureFrom, logger)
	if err != nil {
		t.Fatal(err)
	}
	message := smtpFixtureMessage(t)
	if err := sender.Send(t.Context(), message, smtpFixtureEvent); err != nil {
		t.Fatal(err)
	}
	var envelope smtpEnvelope
	select {
	case envelope = <-captured:
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP server did not receive the message")
	}
	if envelope.from != "no-reply@mail.amuniva.com" || len(envelope.to) != 1 || envelope.to[0] != recipient {
		t.Fatal("unexpected SMTP envelope")
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(envelope.data))
	if err != nil {
		t.Fatal(err)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || subject != message.Subject {
		t.Fatal("unexpected delivered subject")
	}
	_, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	parts := multipart.NewReader(parsed.Body, params["boundary"])
	textPart, err := parts.NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	textBody, err := io.ReadAll(quotedprintable.NewReader(textPart))
	if err != nil || normalizeCRLF(string(textBody)) != normalizeCRLF(message.Text) {
		t.Fatal("delivered text part does not match")
	}
	htmlPart, err := parts.NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	htmlBody, err := io.ReadAll(quotedprintable.NewReader(htmlPart))
	if err != nil || normalizeCRLF(string(htmlBody)) != normalizeCRLF(message.HTML) {
		t.Fatal("delivered HTML part does not match")
	}
	if !strings.Contains(string(htmlBody), smtpFixtureToken) {
		t.Fatal("action link missing from delivered HTML")
	}

	for _, metadata := range []string{
		`"level":"INFO"`, `"email_kind":"verify_email"`, `"locale":"es"`,
		`"idempotency_key":"fixture-event"`,
	} {
		if !strings.Contains(logOutput.String(), metadata) {
			t.Fatal("missing SMTP log metadata", metadata)
		}
	}
	for _, private := range []string{
		recipient, message.Subject, smtpFixtureToken, message.Text, message.HTML,
	} {
		if strings.Contains(logOutput.String(), private) {
			t.Fatal("SMTP log leaked email data")
		}
	}
}

func TestSMTPServerErrorsRedacted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reply   string
		wantErr error
	}{
		{"permanent", "550 5.1.1 <" + recipient + "> rejected", ErrSMTPPermanent},
		{"temporary", "451 4.3.0 <" + recipient + "> try later", ErrSMTPRetryable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr, _ := startFakeSMTP(t, tc.reply)
			sender, err := NewSMTPSender(addr, smtpFixtureFrom, slog.Default())
			if err != nil {
				t.Fatal(err)
			}
			err = sender.Send(t.Context(), smtpFixtureMessage(t), smtpFixtureEvent)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("unexpected SMTP error class: %v", err)
			}
			if errors.Is(tc.wantErr, ErrSMTPPermanent) {
				if !IsPermanent(err) || IsRetryable(err) {
					t.Fatal("expected permanent SMTP error classification")
				}
			} else if !IsRetryable(err) || IsPermanent(err) {
				t.Fatal("expected retryable SMTP error classification")
			}
			for _, private := range []string{recipient, smtpFixtureToken, smtpFixtureEvent} {
				if strings.Contains(err.Error(), private) {
					t.Fatal("SMTP error leaked private data")
				}
			}
		})
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := listener.Addr().String()
	_ = listener.Close()
	sender, err := NewSMTPSender(closedAddr, smtpFixtureFrom, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(t.Context(), smtpFixtureMessage(t), smtpFixtureEvent); !errors.Is(err, ErrSMTPRetryable) {
		t.Fatal("expected retryable connection error")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sender.Send(canceled, smtpFixtureMessage(t), smtpFixtureEvent); !errors.Is(err, context.Canceled) {
		t.Fatal("expected canceled context error")
	}
	expired, cancelExpired := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelExpired()
	err = sender.Send(expired, smtpFixtureMessage(t), smtpFixtureEvent)
	if !errors.Is(err, ErrSMTPRetryable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected retryable deadline error, got %v", err)
	}
}

func TestSMTPSendRespectsContextDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(io.Discard, conn)
	}()
	sender, err := NewSMTPSender(listener.Addr().String(), smtpFixtureFrom, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	err = sender.Send(ctx, smtpFixtureMessage(t), smtpFixtureEvent)
	if !errors.Is(err, ErrSMTPRetryable) {
		t.Fatalf("expected retryable error when deadline expires, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("Send ignored the context deadline: took %s", elapsed)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("slow SMTP connection was not closed")
	}
}
