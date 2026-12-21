package transactions

import (
	"errors"
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
)

func TestParseActualBalance(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  int64
		valid bool
	}{
		{"0", 0, true},
		{"-0.00", 0, true},
		{"0012.3", 1230, true},
		{"-12.34", -1234, true},
		{"92233720368547758.07", math.MaxInt64, true},
		{"-92233720368547758.08", math.MinInt64, true},
		{"92233720368547758.08", 0, false},
		{"-92233720368547758.09", 0, false},
		{"+12", 0, false},
		{"-", 0, false},
		{"1.001", 0, false},
		{"1.", 0, false},
		{"1e2", 0, false},
		{" 1", 0, false},
		{"", 0, false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := parseActualBalance(tc.input, 2)
			if got != tc.want || (err == nil) != tc.valid {
				t.Fatalf("got %d (%v), want %d (valid %v)", got, err, tc.want, tc.valid)
			}
		})
	}
}

func TestValidateBalanceAdjustment(t *testing.T) {
	account := ParseID("019af1d0-0000-7000-8000-000000000001")
	date, note := "2026-11-30", "  Cafe\u0301  "
	command, err := validateAdjustment(account, BalanceAdjustment{"12", &date, &note}, 2)
	if err != nil || command.Account != account || command.ActualBalance != 1200 ||
		command.EffectiveDate != date || !command.Note.Valid || command.Note.String != "Café" {
		t.Fatalf("unexpected normalized command: %+v (%v)", command, err)
	}
	omitted, err := validateAdjustment(account, BalanceAdjustment{ActualBalance: "12"}, 2)
	if err != nil || omitted.EffectiveDate != "" || omitted.Note.Valid {
		t.Fatalf("unexpected optional fields: %+v (%v)", omitted, err)
	}
	for _, bad := range []string{"", "1969-12-31", "2026-02-29", "2026-1-01"} {
		if _, err := validateAdjustment(account, BalanceAdjustment{ActualBalance: "12", EffectiveDate: &bad}, 2); !errors.Is(err, ValidationError("effectiveDate")) {
			t.Errorf("date %q: %v", bad, err)
		}
	}
	for _, bad := range []string{" ", "invalid\nnote"} {
		if _, err := validateAdjustment(account, BalanceAdjustment{ActualBalance: "12", Note: &bad}, 2); !errors.Is(err, ValidationError("note")) {
			t.Errorf("note %q: %v", bad, err)
		}
	}
}

func TestMapAdjustmentRetryError(t *testing.T) {
	for _, code := range []string{"40P01", "40001", "55P03"} {
		err := posting.MapTransientConflict(&pgconn.PgError{Code: code})
		if !errors.Is(err, ErrTransientAdjustmentConflict) {
			t.Errorf("SQLSTATE %s: got %v", code, err)
		}
	}
	unexpected := &pgconn.PgError{Code: "22000"}
	if err := posting.MapTransientConflict(unexpected); !errors.Is(err, unexpected) {
		t.Errorf("unexpected SQLSTATE changed: %v", err)
	}
}
