package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
)

func RegisterSharedExpenseGifts(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	guard := limits.Guard(identityhttp.UserRateLimitGroupLedger, identityhttp.UserMutationLimit, logger)
	wrap := func(confirmation string) http.Handler {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			keys := r.Header.Values("Idempotency-Key")
			if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
				invalidHouseholdField(w, "Idempotency-Key")
				return
			}
			var expense pgtype.UUID
			if raw := r.PathValue("expenseId"); expense.Scan(raw) != nil || !expense.Valid || expense.String() != raw {
				writeNotFound(w)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			var err error
			if confirmation != "" {
				var household pgtype.UUID
				if raw := r.PathValue("householdId"); household.Scan(raw) != nil || !household.Valid || household.String() != raw {
					writeNotFound(w)
					return
				}
				principal, _ := identityhttp.PrincipalFromContext(ctx)
				if confirmation == "void" {
					err = service.ConfirmPersonalAdminVoid(ctx, principal, household, expense, keys[0])
				} else {
					err = service.ConfirmGift(ctx, principal, household, expense, keys[0])
				}
			} else {
				var input struct {
					ParticipantID pgtype.UUID `json:"participantId"`
					CategoryID    pgtype.UUID `json:"categoryId"`
				}
				if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
					writeSharedExpenseError(w, r, logger, err)
					return
				}
				scope, _ := AuthorizedSpaceFromContext(ctx)
				err = service.GiftAllocation(ctx, scope, expense, input.ParticipantID, input.CategoryID, keys[0])
			}
			if err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
		guarded := httpx.RequireSameOrigin(origin, guard(handler))
		if confirmation == "" {
			guarded = RequireSpace(authorizer, logger)(guarded)
		}
		return identityhttp.RequireSession(sessions, logger, guarded)
	}
	mux.Handle("POST /api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/gift", wrap(""))
	mux.Handle("POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-gift", wrap("gift"))
	mux.Handle("POST /api/v1/me/shared-expense-inbox/{householdId}/{expenseId}/confirm-void", wrap("void"))
}
