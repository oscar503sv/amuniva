package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type Authorizer interface {
	Authorize(context.Context, identity.Principal, pgtype.UUID) (spaces.AuthorizedSpace, error)
}

type authorizedSpaceKey struct{}

func AuthorizedSpaceFromContext(ctx context.Context) (spaces.AuthorizedSpace, bool) {
	space, ok := ctx.Value(authorizedSpaceKey{}).(spaces.AuthorizedSpace)
	return space, ok && space.SpaceID().Valid && space.ActorUserID().Valid
}

func RequireSpace(service Authorizer, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := identityhttp.PrincipalFromContext(r.Context())
			if !ok {
				writeInternalError(r.Context(), logger, w, "space authorization missing principal")
				return
			}
			raw := r.PathValue("spaceId")
			var spaceID pgtype.UUID
			if len(raw) != 36 || spaceID.Scan(raw) != nil || spaceID.String() != raw {
				writeNotFound(w)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			space, err := service.Authorize(ctx, actor, spaceID)
			switch {
			case errors.Is(err, spaces.ErrSpaceNotFound):
				writeNotFound(w)
			case err != nil:
				writeUnavailable(ctx, logger, w, err)
			default:
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authorizedSpaceKey{}, space)))
			}
		})
	}
}

func RequireSpaceRole(logger *slog.Logger, roles ...spaces.Role) func(http.Handler) http.Handler {
	allowed := slices.Clone(roles)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, ok := AuthorizedSpaceFromContext(r.Context())
			switch {
			case !ok:
				writeInternalError(r.Context(), logger, w, "space role check missing authorized space")
			case !slices.Contains(allowed, space.Role()):
				httpx.WriteError(w, http.StatusForbidden, "FORBIDDEN", "Operación no permitida.", nil)
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

func writeNotFound(w http.ResponseWriter) {
	httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
}

func writeInternalError(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, message string) {
	logger.ErrorContext(ctx, message)
	httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
}

func writeUnavailable(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, err error) {
	logger.WarnContext(ctx, "space authorization unavailable", "error_type", fmt.Sprintf("%T", err))
	httpx.WriteError(w, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Autenticación no disponible.", nil)
}
