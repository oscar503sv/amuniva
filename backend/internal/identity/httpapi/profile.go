package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

type profileService interface {
	SessionValidator
	GetProfile(context.Context, identity.Principal) (identity.Profile, error)
	UpdateProfile(context.Context, identity.Principal, identity.ProfilePatch) (identity.Profile, error)
}

func RegisterProfile(mux httpx.Router, service profileService, logger *slog.Logger, origin string, limits ...*UserRateLimiters) {
	rateLimits := ResolveUserRateLimiters(limits, nil)
	profileGuard := rateLimits.Guard(UserRateLimitGroupGeneral, UserMutationLimit, logger)
	mux.Handle("GET /api/v1/me/profile", RequireSession(service, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		actor, _ := PrincipalFromContext(ctx)
		profile, err := service.GetProfile(ctx, actor)
		writeProfile(ctx, logger, w, profile, err)
	})))

	patch := RequireSession(service, logger, httpx.RequireSameOrigin(origin, profileGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return
		}
		input, invalidField := decodeProfilePatch(decoder)
		if invalidField != "" {
			writeValidation(w, []string{invalidField})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		actor, _ := PrincipalFromContext(ctx)
		profile, err := service.UpdateProfile(ctx, actor, input)
		writeProfile(ctx, logger, w, profile, err)
	}))))
	mux.Handle("PATCH /api/v1/me/profile", patch)
}

func decodeProfilePatch(decoder *json.Decoder) (identity.ProfilePatch, string) {
	var patch identity.ProfilePatch
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return patch, "body"
	}
	remaining := map[string]bool{
		"displayName": true, "preferredLocale": true, "timeZone": true, "remindersEnabled": true,
	}
	for decoder.More() {
		token, err := decoder.Token()
		key, isString := token.(string)
		if err != nil || !isString || !remaining[key] {
			return patch, "body"
		}
		delete(remaining, key)
		switch key {
		case "displayName":
			if err := decoder.Decode(&patch.DisplayName); err != nil {
				return patch, key
			}
			patch.SetDisplayName = true
		case "preferredLocale":
			if err := decoder.Decode(&patch.PreferredLocale); err != nil || patch.PreferredLocale == nil {
				return patch, key
			}
		case "timeZone":
			if err := decoder.Decode(&patch.TimeZone); err != nil || patch.TimeZone == nil {
				return patch, key
			}
		case "remindersEnabled":
			if err := decoder.Decode(&patch.RemindersEnabled); err != nil || patch.RemindersEnabled == nil {
				return patch, key
			}
		}
	}
	if closeToken, err := decoder.Token(); err != nil || closeToken != json.Delim('}') {
		return patch, "body"
	}
	if _, err := decoder.Token(); err != io.EOF || len(remaining) == 4 {
		return patch, "body"
	}
	return patch, ""
}

func writeProfile(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, profile identity.Profile, err error) {
	switch {
	case errors.Is(err, identity.ErrUnauthenticated):
		writeInvalidSession(w, true, false)
	case err != nil:
		writeServiceError(ctx, logger, w, err)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_ = json.NewEncoder(w).Encode(struct {
			Email            string  `json:"email"`
			DisplayName      *string `json:"displayName"`
			PreferredLocale  string  `json:"preferredLocale"`
			TimeZone         string  `json:"timeZone"`
			RemindersEnabled bool    `json:"remindersEnabled"`
			EmailVerified    bool    `json:"emailVerified"`
		}(profile))
	}
}
