package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

const consolePublic platform.Permission = "public"

const (
	consoleCookie    = "__Host-amuniva_console"
	consoleChallenge = "__Host-amuniva_console_challenge"
)

func consoleSet(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

var errResponseWritten = errors.New("response already written")

type consoleAction func(http.ResponseWriter, *http.Request, platform.Actor) (any, error)

func RegisterConsole(mux httpx.Router, auth *identity.Service, admin *platform.Service, logger *slog.Logger, origin string, proxies []netip.Prefix) {
	ips := newClientIPResolver(proxies)
	site, _ := url.Parse(origin)
	bind := func(pattern string, permission platform.Permission, action consoleAction) {
		var limiter *ipLimiter
		if !strings.HasPrefix(pattern, "GET ") {
			limiter = newIPLimiter()
			if permission == platform.Payments {
				// Read-only POST. Allow multiple operators behind one NAT.
				limiter.limit = 300
			}
		}
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			origins := r.Header.Values("Origin")
			write := r.Method != http.MethodGet && r.Method != http.MethodHead
			if site == nil || site.Host == "" || r.Host != site.Host || ((write || len(origins) > 0) && (len(origins) != 1 || origins[0] != origin)) {
				httpx.WriteError(w, 403, "FORBIDDEN_ORIGIN", "Origen no permitido.", nil)
				return
			}
			if limiter != nil {
				if retry := limiter.attempt(ips.resolve(r), time.Now()); retry > 0 {
					httpx.WriteRateLimit(w, retry)
					return
				}
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			var actor platform.Actor
			var err error
			if permission != consolePublic {
				token, _ := uniqueCookie(r, consoleCookie)
				actor, err = admin.Authorize(ctx, token, permission)
			}
			var limited *platform.Limit
			var result any
			if err == nil {
				result, err = action(w, r.WithContext(ctx), actor)
			}
			switch {
			case errors.Is(err, errResponseWritten):
				return
			case errors.Is(err, identity.ErrUnauthenticated):
				httpx.WriteError(w, 401, "UNAUTHENTICATED", "Sesión de consola no válida.", nil)
			case errors.Is(err, identity.ErrConsoleDenied):
				httpx.WriteError(w, 403, "FORBIDDEN", "Acceso denegado.", nil)
			case errors.As(err, &limited):
				httpx.WriteRateLimit(w, limited.Retry)
			case errors.Is(err, platform.ErrPaymentConflict):
				httpx.WriteError(w, 409, "PAYMENT_CONFLICT", "Actualiza el pago y revisa la cobertura antes de confirmar.", nil)
			case errors.Is(err, platform.ErrGrantConflict):
				httpx.WriteError(w, 409, "PLAN_GRANT_CONFLICT", "La concesión cambió. Actualiza la ficha.", nil)
			case errors.Is(err, platform.ErrTicketConflict):
				httpx.WriteError(w, 409, "TICKET_STATE_CONFLICT", "Estado de ticket incompatible.", nil)
			case errors.Is(err, platform.ErrHouseholdConflict):
				httpx.WriteError(w, 409, "HOUSEHOLD_STATE_CONFLICT", "El estado del hogar impide la operación.", nil)
			case errors.Is(err, platform.ErrMissing):
				httpx.WriteError(w, 404, "NOT_FOUND", "Recurso no disponible.", nil)
			case err != nil:
				writeServiceError(ctx, logger, w, err)
			case result == nil:
				w.WriteHeader(http.StatusNoContent)
			default:
				body, err := json.Marshal(result)
				if err != nil {
					logger.ErrorContext(ctx, "console response encoding failed", "request_id", w.Header().Get("X-Request-ID"))
					httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
					return
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = w.Write(append(body, '\n'))
			}
		})
	}
	registerBeta(bind, admin)
	registerPlans(bind, admin)
	registerTickets(bind, admin)
	registerPayments(bind, admin)
	bind("POST /console/api/v1/login", consolePublic, func(w http.ResponseWriter, r *http.Request, _ platform.Actor) (any, error) {
		input, ok := readCredentials(w, r, false)
		if !ok {
			return nil, errResponseWritten
		}
		out, err := auth.BeginConsole(r.Context(), input.Email, input.Password)
		if err != nil {
			return nil, err
		}
		consoleSet(w, consoleChallenge, out.Challenge, 300)
		return out.FactorResult, nil
	})
	bind("POST /console/api/v1/verify", consolePublic, func(w http.ResponseWriter, r *http.Request, _ platform.Actor) (any, error) {
		var code string
		if !consoleFields(w, r, map[string]*string{"code": &code}) {
			return nil, errResponseWritten
		}
		challenge, _ := uniqueCookie(r, consoleChallenge)
		out, err := auth.CompleteConsole(r.Context(), challenge, code, r.UserAgent())
		if err != nil {
			return nil, err
		}
		if out.Challenge != "" {
			consoleSet(w, consoleChallenge, out.Challenge, 300)
		} else {
			consoleSet(w, consoleChallenge, "", -1)
			consoleSet(w, consoleCookie, out.Token, 0)
		}
		return out.FactorResult, nil
	})
	bind("GET /console/api/v1/me", platform.Self, func(_ http.ResponseWriter, _ *http.Request, a platform.Actor) (any, error) { return a.Profile(), nil })
	bind("POST /console/api/v1/logout", platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		if err := admin.Logout(r.Context(), a); err != nil {
			return nil, err
		}
		consoleSet(w, consoleCookie, "", -1)
		consoleSet(w, consoleChallenge, "", -1)
		return nil, nil
	})
	bind("GET /console/api/v1/roles", platform.Roles, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return admin.Assignments(r.Context(), a)
	})
	bind("PUT /console/api/v1/roles", platform.Roles, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		var email, role string
		if !consoleFields(w, r, map[string]*string{"email": &email, "role": &role}) {
			return nil, errResponseWritten
		}
		return nil, admin.Assign(r.Context(), a, email, role)
	})
	bind("DELETE /console/api/v1/roles/{userId}", platform.Roles, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return nil, admin.Revoke(r.Context(), a, r.PathValue("userId"))
	})
	bind("GET /console/api/v1/audit", platform.Audit, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return admin.Events(r.Context(), a)
	})
	bind("POST /console/api/v1/users/search", platform.Directory, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		var query string
		if !consoleFields(w, r, map[string]*string{"query": &query}) {
			return nil, errResponseWritten
		}
		return admin.SearchUser(r.Context(), a, query)
	})
	bind("POST /console/api/v1/households/search", platform.Directory, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		var query string
		if !consoleFields(w, r, map[string]*string{"query": &query}) {
			return nil, errResponseWritten
		}
		return admin.SearchHousehold(r.Context(), a, query)
	})
	for path, action := range map[string]platform.Action{
		"suspend": platform.Suspend, "reactivate": platform.Reactivate,
		"revoke-sessions": platform.RevokeSessions, "resend-verification": platform.Resend,
	} {
		bind("POST /console/api/v1/users/{userId}/"+path, platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
			target := r.PathValue("userId")
			if err := admin.CheckAction(r.Context(), a, target, action); err != nil {
				return nil, err
			}
			var reason string
			if action.Permission() == platform.Moderate && !consoleFields(w, r, map[string]*string{"reason": &reason}) {
				return nil, errResponseWritten
			}
			return nil, admin.Act(r.Context(), a, target, action, reason)
		})
	}
}

func consoleFields(w http.ResponseWriter, r *http.Request, fields map[string]*string) bool {
	decoder := readJSONBody(w, r)
	if decoder == nil {
		return false
	}
	if !decodeStringFields(decoder, fields) || len(fields) != 0 {
		writeValidation(w, []string{"body"})
		return false
	}
	return true
}
