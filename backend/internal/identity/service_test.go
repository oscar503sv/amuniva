package identity

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
)

func TestNormalizeEmail(t *testing.T) {
	for _, tc := range []struct {
		input, want string
	}{
		{"  PERSON@Example.COM\t", "person@example.com"},
		{strings.Repeat("a", 250) + "@b.c", strings.Repeat("a", 250) + "@b.c"},
		{"a+b@example.test", "a+b@example.test"},
		{strings.Repeat("a", 251) + "@b.c", ""},
		{"a@@b.example", ""},
		{"CafE\u0301@EXAMPLE.TEST", "café@example.test"},
		{"a.b@sub-1.example.test", "a.b@sub-1.example.test"},
		{".user@example.test", ""},
		{"user.@example.test", ""},
		{"u..ser@example.test", ""},
		{"user@.example.test", ""},
		{"user@example.test.", ""},
		{"user@example..test", ""},
		{"user@localhost", ""},
		{"user@-label.example", ""},
		{"user@label-.example", ""},
		{"user@lab_el.example", ""},
		{"user@mañana.test", ""},
		{"user@K.example", ""},
		{"user@" + strings.Repeat("a", 64) + ".test", ""},
		{"@domain", ""},
		{"user@", ""},
		{"a\u00a0b@example.test", ""},
		{"a@do\x00main.test", ""},
		{"\xff@domain", ""},
	} {
		got, ok := normalizeEmail(tc.input)
		if ok != (tc.want != "") || ok && got != tc.want {
			t.Errorf("normalizeEmail(%q) = %q, %t", tc.input, got, ok)
		}
	}
}

func TestPasswordPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		valid       bool
	}{
		{"11 runes", strings.Repeat("a", 11), false},
		{"12 runes", strings.Repeat("🔒", 12), true},
		{"128 runes and 512 bytes", strings.Repeat("🔒", 128), true},
		{"129 runes", strings.Repeat("a", 129), false},
		{"over 512 bytes", strings.Repeat("🔒", 129), false},
		{"only lowercase", "abcdefghijkl", true},
		{"invalid UTF-8", "abcdefghijkl\xff", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validate("user@example.test", tc.value, 12)
			if tc.valid {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var validation *ValidationError
			if !errors.As(err, &validation) || !slices.Equal(validation.Fields, []string{"password"}) {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestProgressiveLock(t *testing.T) {
	now := time.Now()
	var throttle repository.Throttle
	for batch, duration := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		previous := throttle.Until
		for attempt := int32(1); attempt < 5; attempt++ {
			throttle = afterFailure(throttle, now)
			if throttle.Failures != attempt || throttle.Until != previous {
				t.Fatalf("batch %d attempt %d: %+v", batch, attempt, throttle)
			}
		}
		throttle = afterFailure(throttle, now)
		if throttle.Failures != 0 || throttle.Level != int32(min(batch+1, 4)) || throttle.Until.Sub(now) != duration {
			t.Fatalf("batch %d: %+v", batch, throttle)
		}
		now = throttle.Until
	}
}
