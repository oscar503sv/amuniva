package identity

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/oscar503sv/amuniva/backend/internal/skins"
)

func TestProfileOptionsMatchSQL(t *testing.T) {
	for _, option := range []struct {
		migration string
		column    string
		values    []string
	}{
		{"00025_user_profile.sql", "avatar_icon", avatarIcons},
		{"00025_user_profile.sql", "avatar_color", skins.Colors()},
		{"00026_credit_card_color.sql", "card_color", skins.Colors()},
		{"00025_user_profile.sql", "week_start", weekStarts},
	} {
		migration, err := os.ReadFile("../../db/migrations/" + option.migration)
		if err != nil {
			t.Fatal(err)
		}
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
		{"avatarColor", skins.Colors(), func(v *string) ProfilePatch { return ProfilePatch{SetAvatarColor: true, AvatarColor: v} }},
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
