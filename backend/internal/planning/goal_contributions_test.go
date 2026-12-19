package planning

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestCivilDayInLocation(t *testing.T) {
	instant := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		zone string
		want string
	}{
		{"UTC", "2026-12-19"},
		{"Pacific/Kiritimati", "2026-12-20"},
		{"Pacific/Pago_Pago", "2026-12-19"},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			location, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			if got := civilDayInLocation(instant, location).Format(time.DateOnly); got != tc.want {
				t.Fatalf("civilDayInLocation(%s) = %s, want %s", tc.zone, got, tc.want)
			}
		})
	}
}

func TestValidateGoalDelta(t *testing.T) {
	for _, tc := range []struct {
		name            string
		progress, delta int64
		want            error
	}{
		{"overflow", math.MaxInt64, 1, ErrGoalProgressOverflow},
		{"negative", 1, -2, ErrGoalProgressNegative},
		{"maximum", math.MaxInt64 - 1, 1, nil},
		{"zero", 1, -1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateGoalDelta(tc.progress, tc.delta); !errors.Is(err, tc.want) {
				t.Fatalf("validateGoalDelta(%d, %d) = %v, want %v", tc.progress, tc.delta, err, tc.want)
			}
		})
	}
}
