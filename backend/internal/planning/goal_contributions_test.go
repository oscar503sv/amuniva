package planning

import (
	"errors"
	"math"
	"testing"
)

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
