package identity

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestProfilePatchValidation(t *testing.T) {
	for _, tt := range []struct {
		field string
		value string
		valid bool
	}{
		{"preferredLocale", "es", true},
		{"preferredLocale", "en", true},
		{"preferredLocale", "ES", false},
		{"preferredLocale", " en", false},
		{"preferredLocale", "", false},
		{"timeZone", "America/El_Salvador", true},
		{"timeZone", "Europe/Madrid", true},
		{"timeZone", "UTC", true},
		{"timeZone", "Local", false},
		{"timeZone", "", false},
		{"timeZone", "../etc", false},
		{"timeZone", "America/Desconocida", false},
		{"timeZone", "América/Madrid", false},
		{"timeZone", strings.Repeat("a", 65), false},
	} {
		t.Run(tt.field+"/"+tt.value, func(t *testing.T) {
			var patch ProfilePatch
			switch tt.field {
			case "preferredLocale":
				patch.PreferredLocale = &tt.value
			case "timeZone":
				patch.TimeZone = &tt.value
			}
			_, err := validateProfilePatch(patch)
			if tt.valid {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var validation *ValidationError
			if !errors.As(err, &validation) || !reflect.DeepEqual(validation.Fields, []string{tt.field}) {
				t.Fatalf("expected validation error for %s, got %v", tt.field, err)
			}
		})
	}
}

func TestProfileRemindersPatch(t *testing.T) {
	if _, err := validateProfilePatch(ProfilePatch{}); err == nil {
		t.Fatal("empty patch should be rejected")
	}
	disabled := false
	patch, err := validateProfilePatch(ProfilePatch{RemindersEnabled: &disabled})
	if err != nil || patch.RemindersEnabled == nil || *patch.RemindersEnabled {
		t.Fatalf("reminders patch = %+v, %v", patch, err)
	}
}

func TestNormalizeDisplayName(t *testing.T) {
	for _, tt := range []struct {
		label, input, want string
	}{
		{"NFC and trim", " \u00a0Jose\u0301  ", "José"},
		{"spaces", " \u00a0 ", ""},
		{"control", "a\x00b", ""},
		{"zero width", "a\u200bb", ""},
		{"bidi override", "a\u202eb", ""},
		{"unassigned", "a\u0378b", ""},
		{"private use", "a\ue000b", ""},
		{"invalid UTF-8", "a\xed\xa0\x80b", ""},
		{"line separator", "a\u2028b", ""},
		{"paragraph separator at edge", "\u2029ab", ""},
		{"60 runes and 240 bytes", strings.Repeat("😀", 60), strings.Repeat("😀", 60)},
		{"too many runes", strings.Repeat("a", 61), ""},
		{"too many bytes", strings.Repeat("😀", 60) + "a", ""},
	} {
		t.Run(tt.label, func(t *testing.T) {
			// Profile validation must report the API field for invalid names.
			patch, err := validateProfilePatch(ProfilePatch{SetDisplayName: true, DisplayName: &tt.input})
			if tt.want == "" {
				var validation *ValidationError
				if !errors.As(err, &validation) || !reflect.DeepEqual(validation.Fields, []string{"displayName"}) {
					t.Fatalf("expected displayName validation error, got %v", err)
				}
				return
			}
			if err != nil || patch.DisplayName == nil || *patch.DisplayName != tt.want {
				t.Fatalf("expected normalized name, got %v", err)
			}
		})
	}
}
