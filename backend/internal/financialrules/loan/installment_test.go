package loan

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestSuggestedInstallmentZeroRateExactSum(t *testing.T) {
	for _, tc := range []struct {
		total int64
		count int
		want  int64
	}{
		{120_000, 12, 10_000},
		{100_000, 3, 33_333},
		{100_001, 3, 33_333},
		{100_002, 3, 33_334},
		{99_999, 7, 14_285},
		{1_000, 60, 16},
		{100, 2, 50},
	} {
		zero := int32(0)
		for _, rate := range []*int32{nil, &zero} {
			got, err := SuggestedInstallment(tc.total, rate, tc.count)
			if err != nil || got != tc.want {
				t.Fatalf("SuggestedInstallment(%d, %d) = %d, %v; want %d", tc.total, tc.count, got, err, tc.want)
			}
			plan := InstallmentPlan{Total: tc.total, Installment: got, Count: tc.count, RateE4: rate,
				FirstDate: date(2026, 1, 10)}
			var sum int64
			for index := 0; index < tc.count; index++ {
				sum += plan.AmountAt(index)
			}
			if sum != tc.total {
				t.Fatalf("zero-rate schedule sum = %d, want %d", sum, tc.total)
			}
		}
	}
	if _, err := SuggestedInstallment(59, nil, 60); !errors.Is(err, ErrInstallment) {
		t.Fatalf("tiny amount returned %v", err)
	}
	if _, err := SuggestedInstallment(100, nil, 1); !errors.Is(err, ErrInstallment) {
		t.Fatalf("count 1 returned %v", err)
	}
	if _, err := SuggestedInstallment(100, nil, 61); !errors.Is(err, ErrInstallment) {
		t.Fatalf("count 61 returned %v", err)
	}
	badRate := int32(-1)
	if _, err := SuggestedInstallment(100, &badRate, 2); !errors.Is(err, ErrRate) {
		t.Fatalf("negative rate returned %v", err)
	}
}

func TestSuggestedInstallmentWithRate(t *testing.T) {
	rate := int32(120_000)
	got, err := SuggestedInstallment(100_000, &rate, 12)
	if err != nil || got != FrenchInstallment(100_000, &rate, 12) || got != 8_885 {
		t.Fatalf("French suggestion = %d, %v", got, err)
	}
}

func TestInstallmentDatesAndNextDate(t *testing.T) {
	jan31 := date(2026, 1, 31)
	if got := AddMonthsClamped(jan31, 1).Format(time.DateOnly); got != "2026-02-28" {
		t.Fatalf("Jan 31 + 1 month = %s", got)
	}
	if got := AddMonthsClamped(jan31, 2).Format(time.DateOnly); got != "2026-03-31" {
		t.Fatalf("Jan 31 + 2 months = %s", got)
	}
	if got := AddMonthsClamped(date(2028, 1, 31), 1).Format(time.DateOnly); got != "2028-02-29" {
		t.Fatalf("leap year clamp = %s", got)
	}
	dueDay := int16(15)
	if got := NextCardInstallmentDate(&dueDay, date(2026, 12, 18)).Format(time.DateOnly); got != "2027-01-15" {
		t.Fatalf("next due after day = %s", got)
	}
	if got := NextCardInstallmentDate(&dueDay, date(2026, 12, 10)).Format(time.DateOnly); got != "2026-12-15" {
		t.Fatalf("next due on month = %s", got)
	}
	if got := NextCardInstallmentDate(nil, date(2026, 12, 18)).Format(time.DateOnly); got != "2027-01-18" {
		t.Fatalf("next without due day = %s", got)
	}
}

func TestInstallmentPlanEvaluateAndMonth(t *testing.T) {
	plan := InstallmentPlan{
		Total: 10_000, Installment: 3_333, Count: 3, FirstDate: date(2026, 1, 15),
	}
	state := plan.Evaluate(date(2026, 3, 14))
	if state.Paid != 2 || state.Pending != 1 || state.PendingMinor != 3_334 ||
		state.NextDate == nil || state.NextDate.Format(time.DateOnly) != "2026-03-15" ||
		state.NextInstallmentDue != 3_334 {
		t.Fatalf("unexpected state: %+v", state)
	}
	if due, ok := plan.DueInMonth(2026, time.March); !ok || due != 3_334 {
		t.Fatalf("march due = %d, %v", due, ok)
	}
	if due, ok := plan.DueInMonth(2026, time.February); !ok || due != 3_333 {
		t.Fatalf("february due = %d, %v", due, ok)
	}
	if _, ok := plan.DueInMonth(2026, time.June); ok {
		t.Fatal("plan reported a due installment after its end")
	}
	done := plan.Evaluate(date(2026, 3, 15))
	if done.Paid != 3 || done.Pending != 0 || done.PendingMinor != 0 || done.NextDate != nil {
		t.Fatalf("completed state: %+v", done)
	}

	rate := int32(120_000)
	rated := InstallmentPlan{
		Total: 100_000, Installment: 8_885, Count: 12, RateE4: &rate, FirstDate: date(2026, 1, 15),
	}
	mid := rated.Evaluate(date(2026, 4, 14))
	if mid.Paid != 3 || mid.Pending != 9 || mid.PendingMinor <= 0 || mid.PendingMinor >= rated.Total ||
		mid.NextInstallmentDue != 8_885 {
		t.Fatalf("rated state: %+v", mid)
	}
	last := rated.Evaluate(date(2026, 12, 15))
	if last.Paid != 12 || last.Pending != 0 || last.PendingMinor != 0 {
		t.Fatalf("rated completion: %+v", last)
	}
}

func TestSumDueInMonth(t *testing.T) {
	plans := []InstallmentPlan{
		{Total: 100_000, Installment: 33_333, Count: 3, FirstDate: date(2026, 1, 10)},
		{Total: 90_000, Installment: 30_000, Count: 3, FirstDate: date(2026, 1, 20)},
		{Total: 50_000, Installment: 25_000, Count: 2, FirstDate: date(2026, 3, 5)},
	}
	total, ok, err := SumDueInMonth(plans, 2026, time.January)
	if err != nil || !ok || total != 63_333 {
		t.Fatalf("January sum = %d, %t, %v; want 63_333", total, ok, err)
	}
	total, ok, err = SumDueInMonth(plans, 2026, time.June)
	if err != nil || ok || total != 0 {
		t.Fatalf("June sum = %d, %t, %v; want none", total, ok, err)
	}
	// The final installment absorbs the division remainder.
	total, ok, err = SumDueInMonth(plans, 2026, time.March)
	if err != nil || !ok || total != 88_334 {
		t.Fatalf("March sum = %d, %t, %v; want 88_334", total, ok, err)
	}
	overflow := []InstallmentPlan{
		{Total: 100_000, Installment: 50_000, Count: 2, FirstDate: date(2026, 1, 10)},
		{Total: 100_000, Installment: 50_000, Count: 2, FirstDate: date(2026, 1, 10)},
	}
	if _, _, err := SumDueInMonth(overflow, 2026, time.January); err != nil {
		t.Fatalf("non-overflowing sum failed: %v", err)
	}
	// Sum directly exercises overflow only near MaxInt64, unreachable via DB limits.
	huge := []InstallmentPlan{
		{Total: math.MaxInt64, Installment: math.MaxInt64 / 2, Count: 2, FirstDate: date(2026, 1, 10)},
		{Total: math.MaxInt64, Installment: math.MaxInt64 / 2, Count: 2, FirstDate: date(2026, 1, 10)},
		{Total: math.MaxInt64, Installment: math.MaxInt64 / 2, Count: 2, FirstDate: date(2026, 1, 10)},
	}
	if _, _, err := SumDueInMonth(huge, 2026, time.January); !errors.Is(err, ErrInstallment) {
		t.Fatalf("overflow returned %v", err)
	}
}
