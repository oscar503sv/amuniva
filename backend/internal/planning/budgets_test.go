package planning

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
)

func TestSummaryMonetaryRange(t *testing.T) {
	row := repository.Budget{
		CurrencyCode: "USD", MinorUnits: 2, TotalLimit: pgtype.Int8{Int64: 1, Valid: true},
	}
	detail, err := summarize(row, []repository.Breakdown{{Spent: math.MaxInt64}})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Totals.Available == nil || *detail.Totals.Available != "-92233720368547758.06" ||
		detail.Unbudgeted.Spent != "92233720368547758.07" {
		t.Fatalf("incorrect calculation at the int64 boundary: %+v", detail)
	}
	for _, rows := range [][]repository.Breakdown{
		{{Spent: math.MaxInt64}, {Spent: 1}},
		{{Allocated: math.MaxInt64}, {Allocated: 1}},
	} {
		if _, err := summarize(row, rows); !errors.Is(err, errSummaryOverflow) {
			t.Fatalf("expected range error, got %v", err)
		}
	}
}

func TestTransientConflictMapping(t *testing.T) {
	for _, code := range []string{"40P01", "40001", "55P03"} {
		if err := posting.MapTransientConflict(&pgconn.PgError{Code: code}); !errors.Is(err, posting.ErrTransientConflict) {
			t.Fatalf("SQLSTATE %s mapped to %v, want transient conflict", code, err)
		}
		if err := posting.MapTransientConflict(fmt.Errorf("wrapped: %w", &pgconn.PgError{Code: code})); !errors.Is(err, posting.ErrTransientConflict) {
			t.Fatalf("wrapped SQLSTATE %s mapped to %v, want transient conflict", code, err)
		}
	}
	other := &pgconn.PgError{Code: "23505"}
	if got := posting.MapTransientConflict(other); !errors.Is(got, other) || errors.Is(got, posting.ErrTransientConflict) {
		t.Fatalf("unrelated PostgreSQL error changed to %v", got)
	}
	plain := errors.New("plain")
	if got := posting.MapTransientConflict(plain); !errors.Is(got, plain) || errors.Is(got, posting.ErrTransientConflict) {
		t.Fatalf("plain error changed to %v", got)
	}
	if posting.MapTransientConflict(nil) != nil {
		t.Fatal("nil error must stay nil")
	}
}

func TestSignedBudgetSummary(t *testing.T) {
	row := repository.Budget{MinorUnits: 2}
	d, err := summarize(row, []repository.Breakdown{{Spent: -100}, {Spent: 25}, {Allocated: 2, Spent: -3}})
	if err != nil || d.Totals.Spent != "-0.78" || d.Unbudgeted.Spent != "-0.75" || d.Allocations[0].Available != "0.05" {
		t.Errorf("mixed signs: %v", err)
	}
	for name, rows := range map[string][]repository.Breakdown{
		"spent underflow":      {{Spent: math.MinInt64}, {Spent: -1}},
		"unbudgeted overflow":  {{Allocated: 1, Spent: -1}, {Spent: math.MaxInt64}, {Spent: 1}},
		"unbudgeted underflow": {{Allocated: 1, Spent: 1}, {Spent: math.MinInt64}, {Spent: -1}},
		"category available":   {{Allocated: 1, Spent: math.MinInt64}},
	} {
		if _, err := summarize(row, rows); !errors.Is(err, errSummaryOverflow) {
			t.Errorf("%s: %v", name, err)
		}
	}
	row.TotalLimit = pgtype.Int8{Int64: 1, Valid: true}
	if _, err := summarize(row, []repository.Breakdown{{Spent: math.MinInt64}}); !errors.Is(err, errSummaryOverflow) {
		t.Errorf("total available: %v", err)
	}
}

func TestHouseholdBudgetPayerRangeAndPrivacy(t *testing.T) {
	row := repository.Budget{MinorUnits: 2}
	category := pgtype.UUID{Valid: true, Bytes: [16]byte{42}}
	categories := []repository.HouseholdBudgetCategoriesRow{{ID: category, Allocated: 100}}
	expenses := []repository.HouseholdBudgetExpensesRow{
		{MemberKey: "first", DisplayName: "Taylor", Amount: 55, CategoryID: category},
		{MemberKey: "second", DisplayName: "Taylor", Amount: 30, CategoryID: category},
		{DisplayName: "private", Amount: 25, CategoryID: category},
		{Amount: -10, CategoryID: category},
	}
	d, err := householdSummary(row, categories, expenses)
	if err != nil || len(d.Contributions) != 3 || d.Contributions[2] != (Contribution{Former: true, Paid: "0.15"}) || d.Totals.Spent != "1.00" || d.Allocations[0].Available != "0.00" {
		t.Fatal("name collision, former payer masking or arithmetic error", err)
	}
	// A single payer can overflow even though the category and total fit.
	for _, amount := range []int64{math.MaxInt64, math.MinInt64} {
		sign := int64(1)
		if amount < 0 {
			sign = -1
		}
		_, err = householdSummary(row, nil, []repository.HouseholdBudgetExpensesRow{
			{MemberKey: "first", Amount: amount}, {MemberKey: "second", Amount: -sign}, {MemberKey: "first", Amount: sign},
		})
		if !errors.Is(err, errSummaryOverflow) {
			t.Fatalf("payer out of range: %v", err)
		}
	}
}

func TestEventBudgetMonetaryRange(t *testing.T) {
	row := repository.ReadEventBudgetsRow{CurrencyCode: "USD", MinorUnits: 2, TargetMinor: 1, Spent: math.MaxInt64}
	result, err := eventBudget(row)
	if err != nil || result.Available != "-92233720368547758.06" || result.Spent != "92233720368547758.07" {
		t.Fatal("lost precision", err)
	}
	row.Spent = math.MinInt64
	if _, err = eventBudget(row); !errors.Is(err, errSummaryOverflow) {
		t.Fatal("unchecked subtraction", err)
	}
}
