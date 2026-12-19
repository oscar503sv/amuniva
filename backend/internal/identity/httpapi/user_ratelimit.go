package httpapi

import (
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/infra/ratelimit"
)

const (
	UserRateLimitGroupGeneral     = "general"
	UserRateLimitGroupLedger      = "ledger"
	UserRateLimitGroupObligations = "obligations"
	UserRateLimitGroupReminders   = "reminders"

	UserRateLimitWindow   = time.Minute
	UserRateLimitCapacity = 4096

	UserMutationLimit = 60
	UserReminderLimit = 30
)

// UserRateLimitKey scopes an authenticated quota to one principal and route
// group. The user identifier never appears in logs.
type UserRateLimitKey struct {
	UserID string
	Group  string
}

type userLimiterKey struct {
	group string
	limit int
}

// UserRateLimiters owns the shared per-group limiters for one API process.
// Passing the same instance to all route registrations makes a group quota
// shared across modules while keeping test servers isolated.
type UserRateLimiters struct {
	mu       sync.Mutex
	now      func() time.Time
	limiters map[userLimiterKey]*ratelimit.Limiter[UserRateLimitKey]
}

func NewUserRateLimiters(now func() time.Time) *UserRateLimiters {
	if now == nil {
		now = time.Now
	}
	return &UserRateLimiters{now: now, limiters: make(map[userLimiterKey]*ratelimit.Limiter[UserRateLimitKey])}
}

// ResolveUserRateLimiters returns the supplied shared registry or a fresh one
// for direct route-registration tests that omit it.
func ResolveUserRateLimiters(limits []*UserRateLimiters, now func() time.Time) *UserRateLimiters {
	if len(limits) > 0 && limits[0] != nil {
		return limits[0]
	}
	return NewUserRateLimiters(now)
}

// Guard returns middleware enforcing the group and limit from this registry.
func (u *UserRateLimiters) Guard(group string, limit int, logger *slog.Logger) func(http.Handler) http.Handler {
	u.mu.Lock()
	key := userLimiterKey{group: group, limit: limit}
	limiter := u.limiters[key]
	if limiter == nil {
		limiter = ratelimit.New[UserRateLimitKey](limit, UserRateLimitWindow, UserRateLimitCapacity, u.now)
		u.limiters[key] = limiter
	}
	u.mu.Unlock()
	return func(next http.Handler) http.Handler {
		return RequireUserRateLimit(limiter, group, logger, next)
	}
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
