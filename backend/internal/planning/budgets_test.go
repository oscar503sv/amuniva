package planning

import (
	"errors"
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
