package recurrence

import (
	"slices"
	"testing"
	"time"
)

func TestObligationRecurrence(t *testing.T) {
	integer := func(n int16) *int16 { return &n }
	date := func(s string) time.Time {
		t.Helper()
		if s == "" {
			return time.Time{}
		}
		d, err := time.Parse(time.DateOnly, s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	monthly := func(n, day int16) Recurrence {
		return Recurrence{Frequency: "MONTHLY", Interval: n, DayOfMonth: integer(day)}
	}
	weekly := func(n, day int16) Recurrence {
		return Recurrence{Frequency: "WEEKLY", Interval: n, DayOfWeek: integer(day)}
	}
	yearly := func(n, month, day int16) Recurrence {
		return Recurrence{Frequency: "YEARLY", Interval: n, MonthOfYear: integer(month), DayOfMonth: integer(day)}
	}
	tests := []struct {
		name                 string
		r                    Recurrence
		start, end, from, to string
		want                 []string
	}{
		{"31 across short months and leap February", monthly(1, 31), "2024-01-01", "", "2024-01-01", "2024-05-01",
			[]string{"2024-01-31", "2024-02-29", "2024-03-31", "2024-04-30"}},
		{"monthly clamp never moves anchor", monthly(2, 31), "2025-02-01", "2025-06-30", "2025-01-01", "2025-07-01",
			[]string{"2025-02-28", "2025-04-30", "2025-06-30"}},
		{"monthly start after scheduled day", monthly(2, 10), "2025-02-11", "", "2025-02-01", "2025-05-01",
			[]string{"2025-04-10"}},
		{"weekly monday anchor across year", weekly(2, 7), "2025-12-31", "", "2025-12-30", "2026-02-01",
			[]string{"2026-01-04", "2026-01-18", "2026-02-01"}},
		{"weekly skips start week if date already passed", weekly(2, 1), "2026-03-04", "2026-03-16", "2026-03-01", "2026-03-30",
			[]string{"2026-03-16"}},
		{"annual leap day", yearly(1, 2, 29), "2023-01-01", "", "2023-02-01", "2025-03-01",
			[]string{"2023-02-28", "2024-02-29", "2025-02-28"}},
		{"century is not leap", yearly(2, 2, 29), "2098-03-01", "", "2098-02-01", "2104-03-01",
			[]string{"2100-02-28", "2102-02-28", "2104-02-29"}},
		{"maximum interval and distant query", yearly(12, 2, 29), "1900-01-01", "", "2029-01-01", "2034-12-31",
			[]string{"2032-02-29"}},
		{"empty window after end", weekly(1, 1), "2025-01-01", "2025-01-31", "2025-02-01", "2025-03-01", nil},
		{"inclusive same day", monthly(1, 1), "2025-01-01", "2025-01-01", "2025-01-01", "2025-01-01", []string{"2025-01-01"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.r.Valid() {
				t.Fatal("fixture recurrence rejected")
			}
			s := Schedule{tc.r, date(tc.start), date(tc.end)}
			var got []string
			for _, day := range s.Dates(date(tc.from), date(tc.to)) {
				got = append(got, day.Format(time.DateOnly))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}

	for _, r := range []Recurrence{
		monthly(0, 1), monthly(13, 1), monthly(1, 0), monthly(1, 32),
		weekly(1, 0), weekly(1, 8), yearly(1, 2, 30), yearly(1, 4, 31), yearly(1, 13, 1),
		{Frequency: "MONTHLY", Interval: 1}, {Frequency: "WEEKLY", Interval: 1, DayOfWeek: integer(3), DayOfMonth: integer(3)},
	} {
		if r.Valid() {
			t.Errorf("invalid recurrence accepted: %+v", r)
		}
	}
}

func TestObligationLocalDateAndDST(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ utc, civil string }{
		{"2026-03-08T04:59:59Z", "2026-03-07"},
		{"2026-03-08T05:00:00Z", "2026-03-08"},
		{"2026-03-09T03:59:59Z", "2026-03-08"},
		{"2026-03-09T04:00:00Z", "2026-03-09"},
		{"2026-11-01T03:59:59Z", "2026-10-31"},
		{"2026-11-01T05:30:00Z", "2026-11-01"},
		{"2026-11-01T06:30:00Z", "2026-11-01"},
		{"2026-11-02T04:59:59Z", "2026-11-01"},
		{"2026-11-02T05:00:00Z", "2026-11-02"},
	} {
		at, err := time.Parse(time.RFC3339, tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		if got := LocalDate(at, zone).Format(time.DateOnly); got != tc.civil {
			t.Errorf("%s: got %s, want %s", tc.utc, got, tc.civil)
		}
	}
	for _, month := range []time.Month{time.March, time.November} {
		start := LocalDate(time.Date(2026, month, 1, 12, 0, 0, 0, zone), zone)
		sunday := int16(7)
		s := Schedule{Recurrence: Recurrence{Frequency: "WEEKLY", Interval: 1, DayOfWeek: &sunday}, Start: start}
		dates := s.Dates(start, start.AddDate(0, 0, 28))
		if len(dates) != 5 || !dates[1].Equal(dates[0].AddDate(0, 0, 7)) || !dates[4].Equal(dates[0].AddDate(0, 0, 28)) {
			t.Fatalf("wrong dates across DST in %s: %v", month, dates)
		}
	}
}
