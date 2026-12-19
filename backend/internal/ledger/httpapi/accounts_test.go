package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/ledger"
)

func TestDecodeCreate(t *testing.T) {
	for _, test := range []struct {
		body  string
		valid bool
	}{
		{`{"name":"Cash","type":"CASH","openingBalance":"0"}`, true},
		{`{"name":"Cash","name":"Other"}`, false},
		{`{"Name":"Cash"}`, false},
		{`{"actorUserId":"x"}`, false},
		{`{"openingBalance":0}`, false},
		{`{"includeInOverview":"false"}`, false},
		{`{"creditCard":{"limit":"1","limit":"2"}}`, false},
		{`{"creditCard":{"extra":1}}`, false},
		{`{"creditCard":{"color":"green"}}`, true},
		{`{"creditCard":{"color":null}}`, false},
		{`{"creditCard":{"color":"green","color":"sage"}}`, false},
		{`{"creditCard":{"statementDay":1.5}}`, false},
		{`{"creditCard":null}`, false},
		{`{"includeInOverview":null}`, false},
		{`{} {}`, false},
		{`{"name":"` + strings.Repeat("x", 8192) + `"}`, false},
	} {
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		_, err := decodeCreate(httptest.NewRecorder(), request)
		if (err == nil) != test.valid {
			t.Errorf("decode result for length %d = %v, valid=%v", len(test.body), err, test.valid)
		}
		if len(test.body) > 8192 {
			var maxBytes *http.MaxBytesError
			if !errors.As(err, &maxBytes) {
				t.Error("expected body size error")
			}
		}
	}
}

func TestAccountErrorEnvelope(t *testing.T) {
	for _, test := range []struct {
		err    error
		status int
		code   string
	}{
		{ledger.ErrAccountNotFound, 404, "NOT_FOUND"},
		{ledger.ErrIdempotencyConflict, 409, "IDEMPOTENCY_KEY_REUSED"},
		{ledger.ErrInsufficientCash, 422, "INSUFFICIENT_CASH"},
		{ledger.ErrReceivableOverpayment, 422, "RECEIVABLE_OVERPAYMENT"},
		{ledger.ValidationError("openingBalance"), 400, "VALIDATION_FAILED"},
		{&http.MaxBytesError{Limit: 8192}, 413, "PAYLOAD_TOO_LARGE"},
	} {
		w := httptest.NewRecorder()
		w.Header().Set("X-Request-ID", "test")
		writeError(t.Context(), nil, w, test.err)
		for _, field := range []string{`"code":"` + test.code + `"`, `"requestId":"test"`, `"details":{`, `"message":`} {
			if w.Code != test.status || !strings.Contains(w.Body.String(), field) {
				t.Fatalf("unexpected error response for %s", test.code)
			}
		}
	}
}
