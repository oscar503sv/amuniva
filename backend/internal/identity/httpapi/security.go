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

type securityService interface {
	SessionValidator
	DeletionStatus(context.Context, identity.Principal) ([]string, error)
	RequestDeletion(context.Context, identity.Principal, string, string, string, string) error
	ExportData(context.Context, identity.Principal, string, string, io.Writer) error
	FactorStatus(context.Context, identity.Principal) (identity.FactorStatus, error)
	ManageFactor(context.Context, identity.Principal, string, string, string, string) (identity.FactorResult, error)
	ActiveSessions(context.Context, identity.Principal) ([]identity.ActiveSession, error)
	RevokeSession(context.Context, identity.Principal, string) error
	RevokeOthers(context.Context, identity.Principal) error
	ChangePasswordWithCode(context.Context, identity.Principal, string, string, string, string) error
	RequestEmailChangeWithCode(context.Context, identity.Principal, string, string, string, string) error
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
	download := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if retry := securityIPs.attempt(ips.resolve(r), time.Now()); retry > 0 {
			httpx.WriteRateLimit(w, retry)
			return
		}
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return
		}
		var current, code string
		fields := map[string]*string{"currentPassword": &current, "code": &code}
		if !decodeStringFields(decoder, fields) || fields["currentPassword"] != nil ||
			(fields["code"] == nil && (len(code) < 6 || len(code) > 26)) {
			writeValidation(w, []string{"body"})
			return
		}
		actor, _ := PrincipalFromContext(r.Context())
		dst := &downloadWriter{ResponseWriter: w}
		err := service.ExportData(r.Context(), actor, current, code, dst)
		if err == nil {
			return
		}
		if dst.started {
			panic(http.ErrAbortHandler)
		}
		var limited *identity.ExportLimit
		if errors.As(err, &limited) {
			httpx.WriteRateLimit(w, limited.Retry)
			return
		}
		writeSecurityError(r.Context(), logger, w, err)
	})
	mux.Handle("POST /api/v1/me/export", RequireSession(service, logger, httpx.RequireSameOrigin(opts.AllowedOrigin, credentialGuard(download))))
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

	bind := func(pattern string, status int, field string, action func(context.Context, identity.Principal, string, string, string, string) error) {
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, _ := PrincipalFromContext(r.Context())
			var key, current, value, code string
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
					fields["code"] = &code
				}
				decoder := readJSONBody(w, r)
				if decoder == nil {
					return
				}
				valid := decodeStringFields(decoder, fields)
				delete(fields, "code")
				if !valid || len(fields) != 0 {
					writeValidation(w, []string{"body"})
					return
				}
			} else {
				value = r.PathValue("sessionId")
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			err := action(ctx, actor, key, current, value, code)
			if err != nil {
				writeSecurityError(ctx, logger, w, err)
				return
			}
			if field == "confirmation" {
				clearSessionCookie(w)
				setChallenge(w, "", -1)
			}
			w.WriteHeader(status)
		})
		if field == "" {
			handler = sessionGuard(handler)
		} else {
			handler = credentialGuard(handler)
		}
		mux.Handle(pattern, RequireSession(service, logger, httpx.RequireSameOrigin(opts.AllowedOrigin, handler)))
	}
	mux.Handle("GET /api/v1/me/deletion", RequireSession(service, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		actor, _ := PrincipalFromContext(ctx)
		blockers, err := service.DeletionStatus(ctx, actor)
		if err != nil {
			writeSecurityError(ctx, logger, w, err)
			return
		}
		writeSecurityJSON(w, map[string]any{"status": "ACTIVE", "blockers": blockers})
	})))
	bind("POST /api/v1/me/deletion", 202, "confirmation", service.RequestDeletion)
	bind("POST /api/v1/me/password", 204, "newPassword", service.ChangePasswordWithCode)
	bind("POST /api/v1/me/email-change", 202, "newEmail", service.RequestEmailChangeWithCode)
	bind("POST /api/v1/me/email-change/confirm", 204, "token", func(ctx context.Context, actor identity.Principal, _, _, token, _ string) error {
		return service.ConfirmEmailChange(ctx, actor, token)
	})
	bind("DELETE /api/v1/me/sessions/{sessionId}", 204, "", func(ctx context.Context, actor identity.Principal, _, _, id, _ string) error {
		return service.RevokeSession(ctx, actor, id)
	})
	bind("POST /api/v1/me/sessions/revoke-others", 204, "", func(ctx context.Context, actor identity.Principal, _, _, _, _ string) error {
		return service.RevokeOthers(ctx, actor)
	})

	mux.Handle("GET /api/v1/me/totp", RequireSession(service, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		actor, _ := PrincipalFromContext(ctx)
		status, err := service.FactorStatus(ctx, actor)
		if err != nil {
			writeSecurityError(ctx, logger, w, err)
			return
		}
		writeSecurityJSON(w, status)
	})))
	for _, action := range []string{"setup", "confirm", "regenerate", "disable"} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if retry := securityIPs.attempt(ips.resolve(r), time.Now()); retry > 0 {
				httpx.WriteRateLimit(w, retry)
				return
			}
			if len(r.Header.Values("Idempotency-Key")) != 1 {
				writeValidation(w, []string{"Idempotency-Key"})
				return
			}
			var password, code string
			fields := map[string]*string{}
			if action != "confirm" {
				fields["currentPassword"] = &password
			}
			if action != "setup" {
				fields["code"] = &code
			}
			decoder := readJSONBody(w, r)
			if decoder == nil {
				return
			}
			if !decodeStringFields(decoder, fields) || len(fields) != 0 {
				writeValidation(w, []string{"body"})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			actor, _ := PrincipalFromContext(ctx)
			result, err := service.ManageFactor(ctx, actor, action, r.Header.Get("Idempotency-Key"), password, code)
			if err != nil {
				writeSecurityError(ctx, logger, w, err)
				return
			}
			if action == "disable" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			writeSecurityJSON(w, result)
		})
		mux.Handle("POST /api/v1/me/totp/"+action, RequireSession(service, logger, httpx.RequireSameOrigin(opts.AllowedOrigin, credentialGuard(handler))))
	}
}

func writeSecurityJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = json.NewEncoder(w).Encode(data)
}

func writeSecurityError(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, err error) {
	var blocked *identity.DeletionBlocked
	switch {
	case errors.As(err, &blocked):
		httpx.WriteError(w, http.StatusConflict, blocked.Blockers[0], "Resuelve los pendientes antes de cerrar la cuenta.", blocked)
	case errors.Is(err, identity.ErrUnauthenticated):
		writeInvalidSession(w, true, false)
	case errors.Is(err, identity.ErrInvalidCredentials):
		httpx.WriteError(w, http.StatusBadRequest, "INVALID_CREDENTIALS", "Credenciales inválidas.", nil)
	case errors.Is(err, identity.ErrSessionNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Sesión no encontrada.", nil)
	case errors.Is(err, identity.ErrKeyConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Clave reutilizada.", nil)
	default:
		writeServiceError(ctx, logger, w, err)
	}
}

// Set attachment headers only after authorization and snapshot validation.
type downloadWriter struct {
	http.ResponseWriter
	started bool
}

func (w *downloadWriter) Write(p []byte) (int, error) {
	if !w.started {
		w.started = true
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="amuniva-`+time.Now().UTC().Format(time.DateOnly)+`.zip"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
	return w.ResponseWriter.Write(p)
}
