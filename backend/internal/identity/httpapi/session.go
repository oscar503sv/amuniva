package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

type SessionValidator interface {
	ValidateSession(context.Context, string) (identity.Principal, error)
}

type principalKey struct{}

func PrincipalFromContext(ctx context.Context) (identity.Principal, bool) {
	actor, ok := ctx.Value(principalKey{}).(identity.Principal)
	return actor, ok
}

// Detect duplicate names even if net/http would drop a malformed value.
func sessionCookie(r *http.Request) (raw string, present bool) {
	return uniqueCookie(r, cookieName)
}

func uniqueCookie(r *http.Request, cookie string) (raw string, present bool) {
	for _, line := range r.Header.Values("Cookie") {
		for part := range strings.SplitSeq(line, ";") {
			name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
			if strings.TrimSpace(name) != cookie {
				continue
			}
			if present {
				return "", true
			}
			raw, present = value, true
		}
	}
	return raw, present
}

func setSessionCookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", Expires: expires, MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	// net/http serializes a negative MaxAge as Max-Age=0.
	setSessionCookie(w, "", time.Unix(0, 0).UTC(), -1)
}

func RequireSession(service SessionValidator, logger *slog.Logger, next http.Handler) http.Handler {
	return withSession(service, logger, false, next)
}

func withSession(service SessionValidator, logger *slog.Logger, allowInvalid bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		raw, present := sessionCookie(r)
		if raw == "" {
			writeInvalidSession(w, present, allowInvalid)
			return
		}
		actor, err := service.ValidateSession(ctx, raw)
		switch {
		case errors.Is(err, identity.ErrUnauthenticated):
			writeInvalidSession(w, present, allowInvalid)
		case err != nil:
			writeSessionUnavailable(ctx, logger, w, err)
		case actor.LegalRequired() && !allowedBeforeAcceptance(r.Pattern):
			httpx.WriteError(w, http.StatusForbidden, "LEGAL_ACCEPTANCE_REQUIRED", "Acepta la versión vigente para continuar.", nil)
		default:
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, actor)))
		}
	})
}

// Match registered patterns, never URL prefixes or user-controlled path values.
func allowedBeforeAcceptance(pattern string) bool {
	switch pattern {
	case "GET /api/v1/auth/session", "POST /api/v1/auth/logout", "POST /api/v1/auth/logout-all",
		"GET /api/v1/me/totp", "POST /api/v1/me/password", "POST /api/v1/me/legal-acceptance",
		"GET /api/v1/me/deletion", "POST /api/v1/me/deletion", "POST /api/v1/me/export":
		return true
	}
	return false
}

func writeInvalidSession(w http.ResponseWriter, present, allowInvalid bool) {
	if present || allowInvalid {
		clearSessionCookie(w)
	}
	if allowInvalid {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httpx.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "Sesión no válida.", nil)
}

func writeSessionUnavailable(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, err error) {
	logger.ErrorContext(ctx, "session operation failed", "request_id", w.Header().Get("X-Request-ID"), "error_type", fmt.Sprintf("%T", err))
	httpx.WriteError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Autenticación no disponible.", nil)
}

func registerSessionRoutes(mux httpx.Router, service Service, logger *slog.Logger, origin string, limits *UserRateLimiters) {
	mux.Handle("GET /api/v1/auth/session", RequireSession(service, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, _ := PrincipalFromContext(r.Context())
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_ = json.NewEncoder(w).Encode(struct {
			UserID                  string    `json:"userId"`
			ExpiresAt               time.Time `json:"expiresAt"`
			PreferredLocale         string    `json:"preferredLocale"`
			LegalVersion            string    `json:"legalVersion"`
			LegalAcceptanceRequired bool      `json:"legalAcceptanceRequired"`
		}{actor.UserID(), actor.ExpiresAt().UTC(), actor.PreferredLocale(), identity.LegalVersion, actor.LegalRequired()})
	})))

	accept := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return
		}
		var version string
		if !decodeStringFields(decoder, map[string]*string{"acceptedLegalVersion": &version}) {
			writeValidation(w, []string{"body"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		actor, _ := PrincipalFromContext(ctx)
		if err := service.AcceptLegal(ctx, actor, version); err != nil {
			writeSecurityError(ctx, logger, w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	guard := limits.Guard(UserRateLimitGroupGeneral, UserMutationLimit, logger)
	mux.Handle("POST /api/v1/me/legal-acceptance", RequireSession(service, logger, httpx.RequireSameOrigin(origin, guard(accept))))

	bindLogout := func(pattern string, allowInvalid bool, revoke func(context.Context, identity.Principal) error, guard func(http.Handler) http.Handler) {
		var next http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			actor, _ := PrincipalFromContext(ctx)
			err := revoke(ctx, actor)
			switch {
			case errors.Is(err, identity.ErrUnauthenticated):
				writeInvalidSession(w, true, allowInvalid)
			case err != nil:
				writeSessionUnavailable(ctx, logger, w, err)
			default:
				clearSessionCookie(w)
				w.WriteHeader(http.StatusNoContent)
			}
		})
		if guard != nil {
			next = guard(next)
		}
		handler := httpx.RequireSameOrigin(origin, withSession(service, logger, allowInvalid, next))
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			handler.ServeHTTP(w, r)
		})
	}
	bindLogout("POST /api/v1/auth/logout", true, service.Logout, nil)
	bindLogout("POST /api/v1/auth/logout-all", false, service.LogoutAll,
		limits.Guard(UserRateLimitGroupGeneral, UserMutationLimit, logger))
}
