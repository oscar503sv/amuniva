package split

import (
	"math"
	"slices"
	"testing"
)

func TestSavings(t *testing.T) {
	for _, tc := range []struct {
		total   int64
		weights []int64
		payer   int
		want    []int64
		extra   int64
	}{
		{100000, []int64{60000, 40000}, 0, []int64{60000, 40000}, 0},
		{101, []int64{60000, 40000}, 1, []int64{60, 41}, 0},
		{1, []int64{5, 0, 5}, 1, []int64{1, 0, 0}, 0},
		{150, []int64{60, 40}, 0, []int64{60, 40}, 50},
		{100000000000000, []int64{math.MaxInt64 / 2, math.MaxInt64 / 2}, 0, []int64{50000000000000, 50000000000000}, 0},
	} {
		got, extra, err := Savings(tc.total, tc.weights, tc.payer)
		if err != nil || !slices.Equal(tc.want, got) || extra != tc.extra {
			t.Fatalf("Savings = %v %d %v", got, extra, err)
		}
	}
	for _, weights := range [][]int64{{0}, {-1}, {1, math.MaxInt64}} {
		if _, _, err := Savings(1, weights, 0); err == nil {
			t.Error("invalid savings accepted")
		}
	}
}
