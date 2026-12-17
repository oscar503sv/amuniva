package transactions

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestParseFilterDate(t *testing.T) {
	for _, valid := range []string{"0001-01-01", "1970-01-01", "2024-02-29", "9999-12-31"} {
		date, ok := ParseFilterDate(valid)
		if !ok || !date.Valid || date.Time.Format("2006-01-02") != valid {
			t.Errorf("valid date %q rejected", valid)
		}
	}
	for _, invalid := range []string{"", "2026-1-01", "2026-01-01T00:00:00Z", "2026-02-29", "0000-01-01", "10000-01-01", " 2026-01-01", "2026-01-01 "} {
		if _, ok := ParseFilterDate(invalid); ok {
			t.Errorf("invalid date %q accepted", invalid)
		}
	}
}

func TestListFilterValidation(t *testing.T) {
	from, _ := ParseFilterDate("2026-01-01")
	to, _ := ParseFilterDate("2026-01-31")
	account := ParseID("01980001-0000-7000-8000-000000000001")
	valid := ListFilter{
		AccountID: account, CategoryID: ParseID("01980001-0000-7000-8000-000000000002"),
		Types: []string{"INCOME", "EXPENSE"}, From: from, To: to,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid filter rejected: %v", err)
	}
	earliest, _ := ParseFilterDate("0001-01-01")
	if err := (ListFilter{From: earliest, To: earliest}).Validate(); err != nil {
		t.Fatalf("valid minimum date range rejected: %v", err)
	}
	if valid.Empty() {
		t.Fatal("filter with values reported empty")
	}
	if !(ListFilter{}).Empty() {
		t.Fatal("zero filter did not report empty")
	}
	for _, tc := range []struct {
		field string
		edit  func(*ListFilter)
	}{
		{"type", func(f *ListFilter) { f.Types = []string{"OPENING"} }},
		{"type", func(f *ListFilter) { f.Types = []string{"REVERSAL", "REVERSAL"} }},
		{"from", func(f *ListFilter) { f.From = pgtype.Date{Time: from.Time.Add(24 * 32 * 60 * 60 * 1e9), Valid: true} }},
		{"from", func(f *ListFilter) {
			f.From = pgtype.Date{Time: from.Time, Valid: true}
			f.To = pgtype.Date{Time: from.Time.Add(-24 * 1e9), Valid: true}
		}},
		{"from", func(f *ListFilter) {
			f.From = pgtype.Date{Time: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), Valid: true}
		}},
	} {
		filter := valid
		tc.edit(&filter)
		if err := filter.Validate(); !errors.Is(err, ValidationError(tc.field)) {
			t.Errorf("invalid filter returned %v, want %s", err, tc.field)
		}
	}
}
