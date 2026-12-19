package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
)

type recoveryService interface {
	SessionValidator
	ResendVerification(context.Context, identity.Principal) error
	RequestVerificationByEmail(context.Context, string) error
	ConfirmVerification(context.Context, string) error
	RequestPasswordReset(context.Context, string) error
	ConfirmPasswordReset(context.Context, string, string) error
}

type recoveryInput struct {
	email, token, newPassword string
}

func RegisterRecovery(mux httpx.Router, service recoveryService, logger *slog.Logger, origin string, passwordResetGlobalLimit, verificationGlobalLimit int, trustedProxies []netip.Prefix) {
	clientIPs := newClientIPResolver(trustedProxies)
	bind := func(path string, status int, sessionRequired bool, global *globalLimiter,
		fields func(*recoveryInput) map[string]*string,
		action func(http.ResponseWriter, *http.Request, recoveryInput) error,
	) {
		ipLimit := newIPLimiter()
		sessionLimit := newKeyedLimiter[int64]()
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sessionRequired {
				actor, _ := PrincipalFromContext(r.Context())
				if retry := sessionLimit.attempt(actor.SessionID(), time.Now()); retry > 0 {
					httpx.WriteRateLimit(w, retry)
					return
				}
			}
			var input recoveryInput
			decoder := readJSONBody(w, r)
			if decoder == nil {
				return
			}
			if !decodeStringFields(decoder, fields(&input)) {
				writeValidation(w, []string{"body"})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			err := action(w, r.WithContext(ctx), input)
			switch {
			case errors.Is(err, identity.ErrUnauthenticated):
				writeInvalidSession(w, true, false)
			case err != nil:
				writeServiceError(ctx, logger, w, err)
			default:
				w.WriteHeader(status)
			}
		})
		if sessionRequired {
			handler = RequireSession(service, logger, handler)
		}
		checked := httpx.RequireSameOrigin(origin, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			now := time.Now()
			retry := ipLimit.attempt(clientIPs.resolve(r), now)
			if retry == 0 && global != nil {
				retry = global.attempt(now)
			}
			if retry > 0 {
				httpx.WriteRateLimit(w, retry)
				return
			}
			handler.ServeHTTP(w, r)
		}))
		mux.HandleFunc("POST /api/v1/auth"+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			checked.ServeHTTP(w, r)
		})
	}
	bind("/email-verification/request", http.StatusAccepted, false, &globalLimiter{limit: verificationGlobalLimit},
		func(i *recoveryInput) map[string]*string { return map[string]*string{"email": &i.email} },
		func(_ http.ResponseWriter, r *http.Request, i recoveryInput) error {
			return service.RequestVerificationByEmail(r.Context(), i.email)
		})
	bind("/email-verification/resend", http.StatusAccepted, true, nil,
		func(*recoveryInput) map[string]*string { return nil },
		func(_ http.ResponseWriter, r *http.Request, _ recoveryInput) error {
			actor, _ := PrincipalFromContext(r.Context())
			return service.ResendVerification(r.Context(), actor)
		})
	bind("/email-verification/confirm", http.StatusNoContent, false, nil,
		func(i *recoveryInput) map[string]*string { return map[string]*string{"token": &i.token} },
		func(_ http.ResponseWriter, r *http.Request, i recoveryInput) error {
			return service.ConfirmVerification(r.Context(), i.token)
		})
	bind("/password-reset/request", http.StatusAccepted, false, &globalLimiter{limit: passwordResetGlobalLimit},
		func(i *recoveryInput) map[string]*string { return map[string]*string{"email": &i.email} },
		func(_ http.ResponseWriter, r *http.Request, i recoveryInput) error {
			return service.RequestPasswordReset(r.Context(), i.email)
		})
	bind("/password-reset/confirm", http.StatusNoContent, false, nil,
		func(i *recoveryInput) map[string]*string {
			return map[string]*string{"token": &i.token, "newPassword": &i.newPassword}
		},
		func(w http.ResponseWriter, r *http.Request, i recoveryInput) error {
			if err := service.ConfirmPasswordReset(r.Context(), i.token, i.newPassword); err != nil {
				return err
			}
			if _, present := sessionCookie(r); present {
				clearSessionCookie(w)
			}
			return nil
		})
}
