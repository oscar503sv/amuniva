package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/infra/ratelimit"
)

// UserRateLimitKey scopes an authenticated quota to one principal and route
// group. The user identifier never appears in logs.
type UserRateLimitKey struct {
	UserID string
	Group  string
}

// RequireUserRateLimit enforces a per-authenticated-user quota. It must wrap a
// handler after RequireSession has placed the principal in the context and
// before the handler reads the request body.
func RequireUserRateLimit(limiter *ratelimit.Limiter[UserRateLimitKey], group string, logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := PrincipalFromContext(r.Context())
		if !ok {
			logger.ErrorContext(r.Context(), "user rate limit missing principal")
			httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
			return
		}
		retry := limiter.Attempt(UserRateLimitKey{UserID: actor.UserID(), Group: group})
		if retry > 0 {
			httpx.WriteRateLimit(w, retry)
			return
		}
		next.ServeHTTP(w, r)
	})
}
