package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func RegisterSharedExpenseRules(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	guard := limits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	wrap := func(write bool) http.Handler {
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scope, _ := AuthorizedSpaceFromContext(r.Context())
			if scope.Kind() != spaces.KindHousehold {
				writeNotFound(w)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if write {
				if scope.Role() != spaces.RoleAdmin {
					writeSharedExpenseError(w, r, logger, spaces.ErrHouseholdForbidden)
					return
				}
				var rule sharedexpenses.DefaultSplitRule
				if err := httpx.DecodeStrictJSON(w, r, &rule, false); err != nil {
					writeSharedExpenseError(w, r, logger, err)
					return
				}
				if rule.Weights == nil {
					invalidHouseholdField(w, "weights")
					return
				}
				if err := service.PutDefaultSplit(ctx, scope, rule); err != nil {
					writeSharedExpenseError(w, r, logger, err)
					return
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			rule, err := service.DefaultSplit(ctx, scope)
			if err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}
			writeJSONStatus(w, http.StatusOK, rule)
		})
		if write {
			handler = httpx.RequireSameOrigin(origin, guard(handler))
		}
		return identityhttp.RequireSession(sessions, logger, RequireSpace(authorizer, logger)(handler))
	}
	const path = "/api/v1/spaces/{spaceId}/shared-expenses/default-split"
	mux.Handle("GET "+path, wrap(false))
	mux.Handle("PUT "+path, wrap(true))
}
