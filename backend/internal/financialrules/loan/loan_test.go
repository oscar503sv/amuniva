package loan

import (
	"errors"
	"testing"
	"time"
)

func TestParseAndFormatRate(t *testing.T) {
	for raw, want := range map[string]int32{
		"0": 0, "5": 50_000, "12.75": 127_500, "012.7500": 127_500,
		"999.9999": 9_999_999, "0.0001": 1,
	} {
		got, err := ParseRate(raw)
		if err != nil || got != want {
			t.Errorf("ParseRate(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "-1", "+1", "1.", ".5", "1.00001", "1000", "999.99991", " 1", "1e2", "abc"} {
		if _, err := ParseRate(raw); !errors.Is(err, ErrRate) {
			t.Errorf("ParseRate(%q) returned %v", raw, err)
		}
	}
	for rate, want := range map[int32]string{0: "0", 50_000: "5", 127_500: "12.75", 1: "0.0001", 9_999_999: "999.9999"} {
		if got := FormatRate(rate); got != want {
			t.Errorf("FormatRate(%d) = %q, want %q", rate, got, want)
		}
	}
}

func TestMonthlyInterestRounding(t *testing.T) {
	rate := int32(127_500) // 12.75% annual -> 1.0625% monthly
	for _, tc := range []struct {
		balance int64
		rate    *int32
		want    int64
	}{
		{100_000, &rate, 1063}, // 1062.5 rounds half up to 1063
		{1000, &rate, 11},      // 10.625 -> 11
		{1001, &rate, 11},      // 10.635625 -> 11
		{100_000, nil, 0},
		{0, &rate, 0},
		{-100, &rate, 0},
	} {
		if got := MonthlyInterest(tc.balance, tc.rate); got != tc.want {
			t.Errorf("MonthlyInterest(%d) = %d, want %d", tc.balance, got, tc.want)
		}
	}
	zero := int32(0)
	if got := MonthlyInterest(100_000, &zero); got != 0 {
		t.Fatalf("zero rate interest = %d", got)
	}
}

func TestFrenchInstallment(t *testing.T) {
	rate := int32(120_000) // 12% annual.
	if got := FrenchInstallment(100_000, &rate, 12); got != 8885 {
		t.Fatalf("12%% 12m payment = %d, want 8885", got)
	}
	if got := FrenchInstallment(100_000, &rate, 1); got != 101_000 {
		t.Fatalf("n=1 payment = %d, want 101000", got)
	}
	zero := int32(0)
	if got := FrenchInstallment(100_000, &zero, 10); got != 10_000 {
		t.Fatalf("zero-rate payment = %d, want 10000", got)
	}
	if got := FrenchInstallment(100_000, nil, 3); got != 33_333 {
		t.Fatalf("nil-rate rounding = %d, want 33333", got)
	}
	if got := FrenchInstallment(0, &rate, 12); got != 0 {
		t.Fatalf("zero principal = %d", got)
	}
}

func date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func TestSuggestionAndRemainingInstallments(t *testing.T) {
	rate := int32(120_000)
	start := date(2026, 1, 10)
	day := int16(15)
	installment := int64(8885)
	term := int16(12)
	onDate := date(2026, 1, 15)
	// Jan 15 counts as elapsed, so 11 remaining.
	got := BuildSuggestion(100_000, &rate, &installment, &term, &start, &day, onDate)
	if got.RemainingInstallments != 11 || got.Interest != 1000 || got.Principal != 7885 || got.Fees != 0 || got.Total != 8885 {
		t.Fatalf("unexpected suggestion: %+v", got)
	}
	// With rate NULL the interest is zero and the full installment is principal.
	noRate := BuildSuggestion(100_000, nil, &installment, &term, &start, &day, onDate)
	if noRate.Interest != 0 || noRate.Principal != 8885 {
		t.Fatalf("unexpected zero-rate suggestion: %+v", noRate)
	}
	// Principal never exceeds the pending balance.
	small := BuildSuggestion(500, &rate, &installment, &term, &start, &day, onDate)
	if small.Principal != 500 || small.Total != 500+small.Interest {
		t.Fatalf("unexpected payoff suggestion: %+v", small)
	}
	// When the installment does not cover interest, principal is zero.
	tooSmall := int64(500)
	bad := BuildSuggestion(100_000, &rate, &tooSmall, &term, &start, &day, onDate)
	if bad.Principal != 0 || bad.Interest != 1000 || bad.Total != 1000 {
		t.Fatalf("unexpected insufficient installment suggestion: %+v", bad)
	}
	// French payment fallback when no installment is configured.
	french := BuildSuggestion(100_000, &rate, nil, &term, &start, &day, date(2025, 12, 1))
	if french.RemainingInstallments != 12 || french.Interest != 1000 || french.Principal != 7885 {
		t.Fatalf("unexpected French suggestion: %+v", french)
	}
	next := NextPaymentDate(&start, &day, onDate)
	if next == nil || next.Format(time.DateOnly) != "2026-01-15" {
		t.Fatalf("next payment on due day = %v", next)
	}
	after := NextPaymentDate(&start, &day, date(2026, 1, 16))
	if after == nil || after.Format(time.DateOnly) != "2026-02-15" {
		t.Fatalf("next payment after due day = %v", after)
	}
	// Payment day clamps to the last day of February.
	feb := NextPaymentDate(&start, func() *int16 { d := int16(31); return &d }(), date(2026, 2, 1))
	if feb == nil || feb.Format(time.DateOnly) != "2026-02-28" {
		t.Fatalf("clamped payment date = %v", feb)
	}
	// Start date after the payment day pushes the first due date to next month.
	lateStart := date(2026, 1, 20)
	first := NextPaymentDate(&lateStart, &day, date(2026, 1, 1))
	if first == nil || first.Format(time.DateOnly) != "2026-02-15" {
		t.Fatalf("first due date after start = %v", first)
	}
}

func TestSchedule(t *testing.T) {
	rate := int32(120_000)
	start := date(2026, 1, 1)
	day := int16(15)
	term := int16(12)
	rows := BuildSchedule(100_000, &rate, nil, &term, &start, &day, date(2026, 1, 1), 600)
	if len(rows) != 12 {
		t.Fatalf("schedule rows = %d, want 12", len(rows))
	}
	if rows[0].Date.Format(time.DateOnly) != "2026-01-15" || rows[11].Balance != 0 || rows[11].Principal <= 0 {
		t.Fatalf("unexpected schedule edges: first=%+v last=%+v", rows[0], rows[11])
	}
	var totalPrincipal, totalInterest int64
	for _, row := range rows {
		totalPrincipal += row.Principal
		totalInterest += row.Interest
		if row.Payment != row.Principal+row.Interest || row.Fees != 0 {
			t.Fatalf("unbalanced schedule row: %+v", row)
		}
	}
	if totalPrincipal != 100_000 || totalInterest <= 0 {
		t.Fatalf("schedule totals = principal %d interest %d", totalPrincipal, totalInterest)
	}
	// Max 600 rows even with a longer term.
	longTerm := int16(600)
	if got := BuildSchedule(100_000_000, &rate, nil, &longTerm, &start, &day, date(2026, 1, 1), 5); len(got) != 5 {
		t.Fatalf("row cap = %d", len(got))
	}
	if got := BuildSchedule(-1, &rate, nil, &term, &start, &day, date(2026, 1, 1), 600); len(got) != 0 {
		t.Fatalf("negative balance schedule = %d rows", len(got))
	}
}

func TestPaidPercentage(t *testing.T) {
	for _, tc := range []struct {
		original, pending int64
		want              string
	}{
		{100_000, 100_000, "0.00"},
		{100_000, 50_000, "50.00"},
		{120_000, 100_000, "16.67"},
		{100_000, 0, "100.00"},
		{100_000, -1, "100.00"},
		{100_000, 120_000, "0.00"},
	} {
		if got := PaidPercentage(tc.original, tc.pending); got != tc.want {
			t.Errorf("PaidPercentage(%d,%d) = %q, want %q", tc.original, tc.pending, got, tc.want)
		}
	}
}
