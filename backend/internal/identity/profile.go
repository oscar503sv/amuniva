package identity

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oscar503sv/amuniva/backend/internal/identity/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/infra/email"
	"github.com/oscar503sv/amuniva/backend/internal/skins"
	"golang.org/x/text/unicode/norm"
)

type Profile = repository.Profile

type ProfilePatch = repository.ProfilePatch

var (
	avatarIcons = []string{"leaf", "sprout", "mountain", "sun", "moon", "wave", "cactus", "bird", "fish", "cat", "fox", "owl", "hummingbird", "pineapple", "coffee"}
	weekStarts  = []string{"MONDAY", "SUNDAY"}
)

func (s *Service) GetProfile(ctx context.Context, actor Principal) (Profile, error) {
	if !actor.userID.Valid {
		return Profile{}, ErrUnauthenticated
	}
	profile, err := repository.GetProfile(ctx, s.db, actor.userID)
	return profile, sessionError(err)
}

func (s *Service) UpdateProfile(ctx context.Context, actor Principal, patch ProfilePatch) (Profile, error) {
	if !actor.userID.Valid {
		return Profile{}, ErrUnauthenticated
	}
	patch, err := validateProfilePatch(patch)
	if err != nil {
		return Profile{}, err
	}
	profile, err := repository.UpdateProfile(ctx, s.db, actor.userID, patch)
	return profile, sessionError(err)
}

func validateProfilePatch(patch ProfilePatch) (ProfilePatch, error) {
	var fields []string
	if patch.HouseholdEmails == nil && patch.MarketingEmails == nil &&
		!patch.SetDisplayName && patch.PreferredLocale == nil && patch.TimeZone == nil && patch.RemindersEnabled == nil &&
		!patch.SetAvatarIcon && !patch.SetAvatarColor && patch.WeekStart == nil && patch.HideAmountsByDefault == nil {
		return ProfilePatch{}, &ValidationError{Fields: []string{"body"}}
	}
	if patch.SetDisplayName && patch.DisplayName != nil {
		name, valid := normalizeDisplayName(*patch.DisplayName)
		if !valid {
			fields = append(fields, "displayName")
		}
		patch.DisplayName = &name
	}
	if patch.PreferredLocale != nil && *patch.PreferredLocale != "es" && *patch.PreferredLocale != "en" {
		fields = append(fields, "preferredLocale")
	}
	if patch.TimeZone != nil && !validProfileTimeZone(*patch.TimeZone) {
		fields = append(fields, "timeZone")
	}
	if patch.AvatarIcon != nil && !slices.Contains(avatarIcons, *patch.AvatarIcon) {
		fields = append(fields, "avatarIcon")
	}
	if patch.AvatarColor != nil && !skins.Valid(*patch.AvatarColor) {
		fields = append(fields, "avatarColor")
	}
	if patch.WeekStart != nil && !slices.Contains(weekStarts, *patch.WeekStart) {
		fields = append(fields, "weekStart")
	}
	if len(fields) > 0 {
		return ProfilePatch{}, &ValidationError{Fields: fields}
	}
	return patch, nil
}

func normalizeDisplayName(name string) (string, bool) {
	if !utf8.ValidString(name) {
		return "", false
	}
	// Graphic runes comprise letters, marks, numbers, punctuation, symbols and
	// space separators. Reject controls and line breaks even at the edges.
	for _, r := range name {
		if !unicode.IsGraphic(r) {
			return "", false
		}
	}
	name = strings.TrimSpace(norm.NFC.String(name))
	return name, name != "" && len(name) <= 240 && utf8.RuneCountInString(name) <= 60
}

func validProfileTimeZone(zone string) bool {
	if zone == "" || zone == "Local" || len(zone) > 64 {
		return false
	}
	for _, r := range zone {
		if r > unicode.MaxASCII {
			return false
		}
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}

// Unsubscribe never accepts a session identity or a caller-supplied user ID.
func (s *Service) Unsubscribe(ctx context.Context, key [32]byte, token string) error {
	id, category, valid := email.VerifyUnsubscribe(key, token)
	if !valid {
		return nil
	}
	return repository.Unsubscribe(ctx, s.db, id, string(category))
}
