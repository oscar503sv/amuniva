package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func TestSharedExpenseErrorResponses(t *testing.T) {
	for _, tc := range []struct {
		sqlState string
		err      error
		status   int
		code     string
		field    string
	}{
		{"AM102", sharedexpenses.ErrAmount, 400, "VALIDATION_FAILED", "totalMinor"},
		{"AM105", sharedexpenses.ErrAccount, 400, "VALIDATION_FAILED", "accountId"},
		{"AM106 void", sharedexpenses.ErrFundingAccountArchived, 409, "FUNDING_ACCOUNT_ARCHIVED", ""},
		{"AM109", sharedexpenses.ErrAmount, 400, "VALIDATION_FAILED", "totalMinor"},
		{"AM111", sharedexpenses.ErrExpenseDate, 400, "VALIDATION_FAILED", "expenseDate"},
		{"AM117", posting.ErrInsufficientCash, 422, "INSUFFICIENT_CASH", ""},
		{"AM122", posting.ErrReceivableOverpayment, 422, "RECEIVABLE_OVERPAYMENT", ""},
		{"AM132", sharedexpenses.ErrCommand, 400, "VALIDATION_FAILED", "body"},
		{"AM134", spaces.ErrHouseholdForbidden, 403, "FORBIDDEN", ""},
		{"23514", sharedexpenses.ErrCommand, 400, "VALIDATION_FAILED", "body"},
		{"deadline", sharedexpenses.ErrTransient, 503, "TRANSIENT_CONFLICT", ""},
		{"cursor", sharedexpenses.ErrCursor, 400, "VALIDATION_FAILED", "cursor"},
	} {
		t.Run(tc.sqlState, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeSharedExpenseError(rec, httptest.NewRequest(http.MethodPost, "/shared-expenses", nil), slog.New(slog.DiscardHandler), tc.err)
			var response struct {
				Error struct {
					Code    string
					Details struct{ Fields []string }
				}
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.status || response.Error.Code != tc.code {
				t.Fatalf("got %d %s, want %d %s", rec.Code, response.Error.Code, tc.status, tc.code)
			}
			if tc.field != "" && !slices.Equal(response.Error.Details.Fields, []string{tc.field}) {
				t.Fatalf("fields = %v, want %q", response.Error.Details.Fields, tc.field)
			}
			if tc.status == 503 && rec.Header().Get("Retry-After") != "1" {
				t.Fatal("503 must include Retry-After")
			}
		})
	}
}
