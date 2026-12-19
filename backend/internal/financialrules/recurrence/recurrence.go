package recurrence

import "time"

type Recurrence struct {
	Frequency   string `json:"frequency"`
	Interval    int16  `json:"interval"`
	DayOfMonth  *int16 `json:"dayOfMonth"`
	DayOfWeek   *int16 `json:"dayOfWeek"`
	MonthOfYear *int16 `json:"monthOfYear"`
}

type Schedule struct {
	Recurrence
	Start time.Time
	End   time.Time
}

func (r Recurrence) Valid() bool {
	if r.Interval < 1 || r.Interval > 12 {
		return false
	}
	switch r.Frequency {
	case "WEEKLY":
		return r.DayOfMonth == nil && r.MonthOfYear == nil && r.DayOfWeek != nil && *r.DayOfWeek >= 1 && *r.DayOfWeek <= 7
	case "MONTHLY":
		return r.DayOfWeek == nil && r.MonthOfYear == nil && r.DayOfMonth != nil && *r.DayOfMonth >= 1 && *r.DayOfMonth <= 31
	case "YEARLY":
		return r.DayOfWeek == nil && r.MonthOfYear != nil && *r.MonthOfYear >= 1 && *r.MonthOfYear <= 12 &&
			r.DayOfMonth != nil && *r.DayOfMonth >= 1 && int(*r.DayOfMonth) <= monthDays(2000, time.Month(*r.MonthOfYear))
	default:
		return false
	}
}

func monthDays(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// LocalDate selects a calendar day in the caller's zone. UTC is used only
// as a representation of a date, so iterating dates does not cross DST gaps.
func LocalDate(now time.Time, zone *time.Location) time.Time {
	year, month, day := now.In(zone).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func isoWeekday(day time.Time) int {
	return (int(day.Weekday())+6)%7 + 1
}

func (s Schedule) Dates(from, to time.Time) []time.Time {
	from = later(from, s.Start)
	if !s.End.IsZero() && s.End.Before(to) {
		to = s.End
	}
	var result []time.Time
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		if s.matches(day) {
			result = append(result, day)
		}
	}
	return result
}

func (s Schedule) matches(day time.Time) bool {
	year, month, date := day.Date()
	startYear, startMonth, _ := s.Start.Date()
	interval := int(s.Interval)
	switch s.Frequency {
	case "WEEKLY":
		firstMonday := s.Start.AddDate(0, 0, 1-isoWeekday(s.Start))
		week := (day.Unix() - firstMonday.Unix()) / (7 * 24 * 60 * 60)
		return week%int64(interval) == 0 && isoWeekday(day) == int(*s.DayOfWeek)
	case "MONTHLY":
		delta := (year-startYear)*12 + int(month-startMonth)
		return delta%interval == 0 && date == min(int(*s.DayOfMonth), monthDays(year, month))
	case "YEARLY":
		return (year-startYear)%interval == 0 && month == time.Month(*s.MonthOfYear) &&
			date == min(int(*s.DayOfMonth), monthDays(year, month))
	default:
		return false
	}
}

const (
	HorizonDays  = 90
	BackfillDays = 366
)

// Extension bounds an incremental materialization to the retained window.
func (s Schedule) Extension(from, to, through time.Time) (time.Time, time.Time) {
	from = later(from, s.Start)
	if !through.IsZero() {
		from = later(from, through.AddDate(0, 0, 1))
	}
	if !s.End.IsZero() && s.End.Before(to) {
		to = s.End
	}
	return from, to
}

func later(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}
