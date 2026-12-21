package sharedexpenses

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func TestMapDatabaseErrorTransient(t *testing.T) {
	if err := mapDatabaseError(idempotency.ErrPurged); !errors.Is(err, ErrTransient) {
		t.Fatalf("purge during replay: got %v, want ErrTransient", err)
	}
	for _, code := range []string{"40P01", "40001", "55P03"} {
		t.Run(code, func(t *testing.T) {
			if err := mapDatabaseError(&pgconn.PgError{Code: code}); !errors.Is(err, ErrTransient) {
				t.Fatalf("got %v, want ErrTransient", err)
			}
		})
	}
}

func TestMapDatabaseLedgerErrors(t *testing.T) {
	for _, tc := range []struct {
		code string
		want error
	}{
		{"AM102", ErrAmount},
		{"AM105", ErrAccount},
		{"AM135", ErrAccount},
		{"AM109", ErrAmount},
		{"AM111", ErrExpenseDate},
		{"AM117", posting.ErrInsufficientCash},
		{"AM122", posting.ErrReceivableOverpayment},
		{"AM132", ErrCommand},
		{"AM134", spaces.ErrHouseholdForbidden},
		{"23514", ErrCommand},
	} {
		t.Run(tc.code, func(t *testing.T) {
			if got := mapDatabaseError(&pgconn.PgError{Code: tc.code}); !errors.Is(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	if got := mapDatabaseError(context.DeadlineExceeded); !errors.Is(got, ErrTransient) {
		t.Fatalf("deadline mapped to %v, want ErrTransient", got)
	}
}
