package split

import (
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
)

func TestAllocate(t *testing.T) {
	for _, test := range []struct {
		name       string
		total      int64
		method     Method
		parameters []int64
		payer      int
		want       []int64
	}{
		{"equal with payer first", 101, Equal, []int64{0, 0, 0}, 2, []int64{34, 33, 34}},
		{"equal without payer", 101, Equal, []int64{0, 0, 0}, -1, []int64{34, 34, 33}},
		{"percentage with payer first", 101, Percent, []int64{5000, 3000, 2000}, 2, []int64{50, 30, 21}},
		{"zero weight payer with remainder", 101, Percent, []int64{5000, 0, 5000}, 1, []int64{51, 0, 50}},
		{"zero weight before remainder recipients", 5, Percent, []int64{0, 2500, 2500, 5000}, -1, []int64{0, 2, 1, 2}},
		{"zero weight", 101, Percent, []int64{10_000, 0}, -1, []int64{101, 0}},
		{"percentage without payer", 101, Percent, []int64{5000, 3000, 2000}, -1, []int64{51, 30, 20}},
		{"amounts", 101, Amounts, []int64{10, 90, 1}, 2, []int64{10, 90, 1}},
		{"one cent", 1, Equal, []int64{0, 0}, 1, []int64{0, 1}},
		{"largest amount", money.MaxPostingMinor, Percent, []int64{10_000}, 0, []int64{money.MaxPostingMinor}},
		{"posting limit", math.MaxInt64, Equal, []int64{0}, 0, nil},
		{"amount sum overflows", money.MaxPostingMinor, Amounts, []int64{1, math.MaxInt64}, 0, nil},
		{"percentage sum overflows", 100, Percent, []int64{1, math.MaxInt64}, 0, nil},
		{"underallocated percentage", 100, Percent, []int64{9999}, 0, nil},
		{"zero explicit amount", 100, Amounts, []int64{100, 0}, 0, nil},
		{"empty", 100, Equal, nil, -1, nil},
		{"unexpected parameter", 100, Equal, []int64{1}, 0, nil},
		{"invalid payer", 100, Equal, []int64{0}, 1, nil},
		{"unknown method", 100, "UNKNOWN", []int64{0}, -1, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := Allocate(test.total, test.method, test.parameters, test.payer)
			if !slices.Equal(got, test.want) || (test.want == nil && !errors.Is(err, ErrInvalid)) ||
				(test.want != nil && err != nil) {
				t.Fatalf("Allocate = %v, %v; want %v", got, err, test.want)
			}
		})
	}
}

func FuzzAllocate(f *testing.F) {
	f.Add(uint64(101), uint16(4999), uint8(2))
	f.Add(uint64(0), uint16(1), uint8(0))
	f.Add(uint64(money.MaxPostingMinor-1), uint16(9998), uint8(1))
	f.Fuzz(func(t *testing.T, rawTotal uint64, rawWeight uint16, rawPayer uint8) {
		total := int64(rawTotal%money.MaxPostingMinor) + 1
		weight := int64(rawWeight)%(BasisPoints-1) + 1
		payer := int(rawPayer%3) - 1

		for _, input := range []struct {
			method     Method
			parameters []int64
			firstFloor int64
		}{
			{Equal, []int64{0, 0}, total / 2},
			{Percent, []int64{weight, BasisPoints - weight}, total * weight / BasisPoints},
			{Amounts, []int64{total}, total},
		} {
			index := payer
			if input.method == Amounts {
				index = -1
			}

			got, err := Allocate(total, input.method, input.parameters, index)
			if err != nil {
				t.Fatal(err)
			}
			var sum int64
			for _, share := range got {
				if share < 0 || share > total {
					t.Fatalf("invalid allocation %d for %d", share, total)
				}
				sum += share
			}
			if sum != total {
				t.Fatalf("allocations %v do not sum to %d", got, total)
			}
			again, err := Allocate(total, input.method, input.parameters, index)
			if err != nil || !slices.Equal(got, again) {
				t.Fatalf("nondeterministic allocations %v and %v", got, again)
			}

			first := input.firstFloor
			if index != 1 && ((input.method == Equal && total%2 != 0) ||
				(input.method == Percent && total*weight%BasisPoints != 0)) {
				first++
			}
			if got[0] != first {
				t.Fatalf("first allocation = %d, want %d", got[0], first)
			}
		}
	})
}

func FuzzPercentageZeroWeight(f *testing.F) {
	f.Add(uint64(101), uint16(4999), uint8(1))
	f.Fuzz(func(t *testing.T, rawTotal uint64, rawWeight uint16, rawPayer uint8) {
		total := int64(rawTotal%money.MaxPostingMinor) + 1
		weight := int64(rawWeight)%(BasisPoints-1) + 1
		payer := int(rawPayer%4) - 1
		parameters := []int64{weight, 0, BasisPoints - weight}
		shares, err := Allocate(total, Percent, parameters, payer)
		if err != nil {
			t.Fatal(err)
		}
		firstFloor := total * weight / BasisPoints
		lastFloor := total * (BasisPoints - weight) / BasisPoints
		remainder := total - firstFloor - lastFloor
		if payer == 2 {
			lastFloor += remainder
		} else {
			firstFloor += remainder
		}
		if want := []int64{firstFloor, 0, lastFloor}; !slices.Equal(shares, want) {
			t.Fatalf("shares %v, want %v for payer %d and total %d", shares, want, payer, total)
		}
	})
}
