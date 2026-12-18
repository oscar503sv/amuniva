package planning

import (
	"testing"
	"time"
)

func TestDaysUntilDue(t *testing.T) {
	date := func(value string) time.Time {
		t.Helper()
		parsed, err := time.Parse(time.DateOnly, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	for _, tt := range []struct {
		today, due string
		want       int
	}{
		{"2026-12-10", "2026-12-10", 0},
		{"2026-12-10", "2026-12-11", 1},
		{"2026-12-10", "2026-12-08", -2},
		{"2026-12-31", "2027-01-01", 1},
		{"2028-02-28", "2028-03-01", 2},
		{"2026-03-28", "2026-03-30", 2},
	} {
		if got := daysUntilDue(date(tt.today), date(tt.due)); got != tt.want {
			t.Errorf("daysUntilDue(%s, %s) = %d, want %d", tt.today, tt.due, got, tt.want)
		}
	}
	// Only the civil date components matter even when values carry an offset.
	zone := time.FixedZone("UTC-6", -6*60*60)
	today := time.Date(2026, 12, 10, 23, 30, 0, 0, zone)
	due := time.Date(2026, 12, 11, 0, 15, 0, 0, zone)
	if got := daysUntilDue(today, due); got != 1 {
		t.Fatalf("daysUntilDue with offset = %d, want 1", got)
	}
}
