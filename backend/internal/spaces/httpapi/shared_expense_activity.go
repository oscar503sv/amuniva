package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
)

func RegisterSharedExpenseActivity(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger,
) {
	funding := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		var expense pgtype.UUID
		if raw := r.PathValue("expenseId"); expense.Scan(raw) != nil || !expense.Valid || expense.String() != raw {
			writeNotFound(w)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		data, err := service.Funding(ctx, scope, expense)
		if err != nil {
			writeSharedExpenseError(w, r, logger, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, data)
	})
	mux.Handle("GET /api/v1/spaces/{spaceId}/shared-expense-activity/{expenseId}/funding",
		identityhttp.RequireSession(sessions, logger, RequireSpace(authorizer, logger)(funding)))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		if !scope.IsPersonalOwner() {
			writeNotFound(w)
			return
		}
		before, err := sharedExpenseCursor(r)
		if err != nil {
			writeSharedExpenseError(w, r, logger, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		page, err := service.PersonalActivity(ctx, scope, before)
		if err != nil {
			writeSharedExpenseError(w, r, logger, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, page)
	})
	mux.Handle("GET /api/v1/spaces/{spaceId}/shared-expense-activity",
		identityhttp.RequireSession(sessions, logger, RequireSpace(authorizer, logger)(handler)))
}
