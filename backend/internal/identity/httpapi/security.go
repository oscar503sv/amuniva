package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

type securityService interface {
	SessionValidator
	ActiveSessions(context.Context, identity.Principal) ([]identity.ActiveSession, error)
	RevokeSession(context.Context, identity.Principal, string) error
	RevokeOthers(context.Context, identity.Principal) error
	ChangePassword(context.Context, identity.Principal, string, string, string) error
	RequestEmailChange(context.Context, identity.Principal, string, string, string) error
	ConfirmEmailChange(context.Context, identity.Principal, string) error
}

func RegisterSecurity(mux httpx.Router, service securityService, logger *slog.Logger, opts Options) {
	limits := opts.RateLimits
	if limits == nil {
		limits = NewUserRateLimiters(time.Now)
	}
	ips := newClientIPResolver(opts.TrustedProxies)
	securityIPs := newIPLimiter()
	credentialGuard := limits.Guard("account-security", 10, logger)
	sessionGuard := limits.Guard(UserRateLimitGroupGeneral, UserMutationLimit, logger)
	mux.Handle("GET /api/v1/me/sessions", RequireSession(service, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		actor, _ := PrincipalFromContext(ctx)
		sessions, err := service.ActiveSessions(ctx, actor)
		if err != nil {
			writeServiceError(ctx, logger, w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_ = json.NewEncoder(w).Encode(sessions)
	})))

	bind := func(pattern string, status int, field string, action func(context.Context, identity.Principal, string, string, string) error) {
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, _ := PrincipalFromContext(r.Context())
			var key, current, value string
			if field != "" {
				if retry := securityIPs.attempt(ips.resolve(r), time.Now()); retry > 0 {
					httpx.WriteRateLimit(w, retry)
					return
				}
				fields := map[string]*string{field: &value}
				if field != "token" {
					if len(r.Header.Values("Idempotency-Key")) != 1 {
						writeValidation(w, []string{"Idempotency-Key"})
						return
					}
					key = r.Header.Get("Idempotency-Key")
					fields["currentPassword"] = &current
				}
				decoder := readJSONBody(w, r)
				if decoder == nil {
					return
				}
				if !decodeStringFields(decoder, fields) || len(fields) != 0 {
					writeValidation(w, []string{"body"})
					return
				}
			} else {
				value = r.PathValue("sessionId")
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			err := action(ctx, actor, key, current, value)
			switch {
			case errors.Is(err, identity.ErrUnauthenticated):
				writeInvalidSession(w, true, false)
			case errors.Is(err, identity.ErrInvalidCredentials):
				httpx.WriteError(w, http.StatusBadRequest, "INVALID_CREDENTIALS", "Credenciales inválidas.", nil)
			case errors.Is(err, identity.ErrSessionNotFound):
				httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Sesión no encontrada.", nil)
			case errors.Is(err, identity.ErrKeyConflict):
				httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Clave reutilizada.", nil)
			case err != nil:
				writeServiceError(ctx, logger, w, err)
			default:
				w.WriteHeader(status)
			}
		})
		if field == "" {
			handler = sessionGuard(handler)
		} else {
			handler = credentialGuard(handler)
		}
		mux.Handle(pattern, RequireSession(service, logger, httpx.RequireSameOrigin(opts.AllowedOrigin, handler)))
	}
	bind("POST /api/v1/me/password", 204, "newPassword", service.ChangePassword)
	bind("POST /api/v1/me/email-change", 202, "newEmail", service.RequestEmailChange)
	bind("POST /api/v1/me/email-change/confirm", 204, "token", func(ctx context.Context, actor identity.Principal, _, _, token string) error {
		return service.ConfirmEmailChange(ctx, actor, token)
	})
	bind("DELETE /api/v1/me/sessions/{sessionId}", 204, "", func(ctx context.Context, actor identity.Principal, _, _, id string) error {
		return service.RevokeSession(ctx, actor, id)
	})
	bind("POST /api/v1/me/sessions/revoke-others", 204, "", func(ctx context.Context, actor identity.Principal, _, _, _ string) error {
		return service.RevokeOthers(ctx, actor)
	})
}
