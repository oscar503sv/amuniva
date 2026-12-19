package identity

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestProfileOptionsMatchSQL(t *testing.T) {
	migration, err := os.ReadFile("../../db/migrations/00025_user_profile.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, option := range []struct {
		column string
		values []string
	}{
		{"avatar_icon", avatarIcons},
		{"avatar_color", avatarColors},
		{"week_start", weekStarts},
	} {
		check := regexp.MustCompile(`CHECK \(` + option.column + ` IN \(([^)]+)\)\)`)
		matches := check.FindStringSubmatch(string(migration))
		if len(matches) != 2 {
			t.Fatalf("missing CHECK for %s", option.column)
		}
		values := strings.Split(strings.ReplaceAll(matches[1], "'", ""), ", ")
		slices.Sort(values)
		want := slices.Clone(option.values)
		slices.Sort(want)
		if !slices.Equal(values, want) {
			t.Errorf("%s SQL = %v, Go = %v", option.column, values, want)
		}
	}
}

func TestValidateProfileOptions(t *testing.T) {
	for _, option := range []struct {
		field  string
		values []string
		patch  func(*string) ProfilePatch
	}{
		{"avatarIcon", avatarIcons, func(v *string) ProfilePatch { return ProfilePatch{SetAvatarIcon: true, AvatarIcon: v} }},
		{"avatarColor", avatarColors, func(v *string) ProfilePatch { return ProfilePatch{SetAvatarColor: true, AvatarColor: v} }},
		{"weekStart", weekStarts, func(v *string) ProfilePatch { return ProfilePatch{WeekStart: v} }},
	} {
		for _, value := range option.values {
			if _, err := validateProfilePatch(option.patch(&value)); err != nil {
				t.Errorf("%s rejected permitted value %q: %v", option.field, value, err)
			}
		}
		bad := "unexpected"
		_, err := validateProfilePatch(option.patch(&bad))
		var invalid *ValidationError
		if !errors.As(err, &invalid) || !slices.Equal(invalid.Fields, []string{option.field}) {
			t.Errorf("%s returned %v for unknown value", option.field, err)
		}
	}
}
