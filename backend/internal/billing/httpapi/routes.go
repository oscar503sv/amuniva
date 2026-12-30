package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/oscar503sv/amuniva/backend/internal/billing"
	auth "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/infra/ratelimit"
)

const webhook = "/api/v1/billing/wompi/webhook"

func Register(mux httpx.Router, s billing.Service, enabled bool, sessions auth.SessionValidator, logger *slog.Logger, origin string, limits *auth.UserRateLimiters) {
	gate := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if !enabled {
				httpx.WriteError(w, 404, "NOT_FOUND", "No disponible.", nil)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 28*time.Second)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
	write := func(group string, n int, h http.HandlerFunc) http.Handler {
		return auth.RequireSession(sessions, logger, gate(httpx.RequireSameOrigin(origin, limits.Guard(group, n, logger)(h))))
	}
	mux.Handle("GET /api/v1/me/plus", auth.RequireSession(sessions, logger, gate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, _ := auth.PrincipalFromContext(r.Context())
		summary, err := s.Summary(r.Context(), a.UserID())
		respond(w, summary, err)
	}))))
	mux.Handle("POST /api/v1/me/plus/checkout", write("checkout", 6, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Term string `json:"term"`
		}
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !idempotency.ValidKey(keys[0]) || httpx.DecodeStrictJSON(w, r, &in, false) != nil || (in.Term != "MONTH" && in.Term != "YEAR") {
			httpx.WriteError(w, 400, "INVALID_REQUEST", "Solicitud inválida.", nil)
			return
		}
		a, _ := auth.PrincipalFromContext(r.Context())
		checkout, err := s.Checkout(r.Context(), a.UserID(), in.Term, keys[0])
		respond(w, checkout, err)
	}))
	mux.Handle("POST /api/v1/me/plus/return", write("payment-return", 15, func(w http.ResponseWriter, r *http.Request) {
		var in billing.Return
		if httpx.DecodeStrictJSON(w, r, &in, false) != nil {
			httpx.WriteError(w, 400, "INVALID_REQUEST", "Solicitud inválida.", nil)
			return
		}
		a, _ := auth.PrincipalFromContext(r.Context())
		status, err := s.Return(r.Context(), a.UserID(), in)
		if err != nil {
			status = "PENDING"
		}
		respond(w, map[string]string{"status": status}, nil)
	}))
	// Independent buckets. Invalid traffic and replays of one signed request
	// cannot exhaust the quota for other legitimate payments.
	limit := ratelimit.New[string](10, time.Minute, 8192, time.Now)
	mux.Handle("POST "+webhook, gate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if err != nil {
			httpx.WriteError(w, 413, "PAYLOAD_TOO_LARGE", "Cuerpo demasiado grande.", nil)
			return
		}
		id, ok := s.Provider.Webhook(raw, r.Header.Get("wompi_hash"))
		if r.URL.EscapedPath() != webhook || len(r.Header.Values("wompi_hash")) != 1 || !ok {
			httpx.WriteError(w, 400, "INVALID_REQUEST", "Aviso inválido.", nil)
			return
		}
		if retry := limit.Attempt(id); retry > 0 {
			httpx.WriteRateLimit(w, retry)
			return
		}
		if err = s.Enqueue(r.Context(), id); err != nil {
			respond(w, nil, err)
			return
		}
		w.WriteHeader(202)
	})))
}
func respond(w http.ResponseWriter, value any, err error) {
	switch {
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, 409, "IDEMPOTENCY_KEY_REUSED", "Clave ya utilizada.", nil)
	case errors.Is(err, billing.ErrDaily):
		httpx.WriteError(w, 409, "CHECKOUT_DAILY_LIMIT", "Límite de órdenes en 24 horas alcanzado.", nil)
	case errors.Is(err, billing.ErrClosed):
		httpx.WriteError(w, 409, "ORDER_UNAVAILABLE", "Orden no disponible.", nil)
	case err != nil:
		w.Header().Set("Retry-After", "15")
		httpx.WriteError(w, 503, "TRANSIENT_CONFLICT", "Intenta de nuevo.", nil)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}
}
