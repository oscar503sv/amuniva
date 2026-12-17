package money

import (
	"math"
	"testing"
)

func TestParse(t *testing.T) {
	for _, test := range []struct {
		input    string
		exponent int
		want     int64
		invalid  bool
	}{
		{"0", 2, 0, false}, {"00.00", 2, 0, false}, {"12.3", 2, 1230, false},
		{"12.34", 2, 1234, false}, {"7", 0, 7, false}, {"0.0001", 4, 1, false},
		{"1000000000000.00", 2, MaxPostingMinor, false},
		{"1000000000000.01", 2, 0, true}, {"18446744073709551616", 0, 0, true},
		{"", 2, 0, true}, {".01", 2, 0, true}, {"1.", 2, 0, true}, {"1.000", 2, 0, true},
		{"1.0", 0, 0, true}, {"1.0.0", 2, 0, true}, {"1e2", 2, 0, true}, {"1,00", 2, 0, true},
		{"+1", 2, 0, true}, {"-0", 2, 0, true}, {" 1", 2, 0, true}, {"1\n", 2, 0, true},
		{"１", 2, 0, true}, {"1", -1, 0, true}, {"1", 7, 0, true},
	} {
		got, err := Parse(test.input, test.exponent)
		if got != test.want || (err != nil) != test.invalid {
			t.Errorf("Parse(%q, %d) = %d, %v", test.input, test.exponent, got, err)
		}
	}
}

func TestFormat(t *testing.T) {
	for _, test := range []struct {
		minor    int64
		exponent int
		want     string
	}{
		{0, 2, "0.00"}, {1, 2, "0.01"}, {100, 2, "1.00"}, {-1, 2, "-0.01"},
		{-10, 0, "-10"}, {1, 4, "0.0001"}, {math.MinInt64, 2, "-92233720368547758.08"},
		{math.MaxInt64, 2, "92233720368547758.07"},
	} {
		if got := Format(test.minor, test.exponent); got != test.want {
			t.Errorf("Format(%d, %d) = %q, want %q", test.minor, test.exponent, got, test.want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("001.2", uint8(2))
	f.Add("1000000000000.00", uint8(2))
	f.Add("1e2", uint8(0))
	f.Fuzz(func(t *testing.T, input string, scale uint8) {
		exponent := int(scale % 5)
		minor, err := Parse(input, exponent)
		if err != nil {
			return
		}
		roundTrip, err := Parse(Format(minor, exponent), exponent)
		if err != nil || roundTrip != minor || minor < 0 || minor > MaxPostingMinor {
			t.Fatalf("amount outside limits or round trip failed: %d, %d, %v", minor, roundTrip, err)
		}
	})
}
