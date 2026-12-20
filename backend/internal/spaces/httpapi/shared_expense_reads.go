package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func RegisterSharedExpenseReads(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger,
) {
	wrap := func(read func(http.ResponseWriter, *http.Request) error) http.Handler {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scope, _ := AuthorizedSpaceFromContext(r.Context())
			if scope.Kind() != spaces.KindHousehold {
				writeNotFound(w)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := read(w, r.WithContext(ctx)); err != nil {
				writeSharedExpenseError(w, r, logger, err)
			}
		})
		return identityhttp.RequireSession(sessions, logger, RequireSpace(authorizer, logger)(handler))
	}

	const path = "/api/v1/spaces/{spaceId}/shared-expenses"
	mux.Handle("GET "+path, wrap(func(w http.ResponseWriter, r *http.Request) error {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		before, err := sharedExpenseCursor(r)
		if err != nil {
			return err
		}
		page, err := service.List(r.Context(), scope, before)
		if err == nil {
			writeJSONStatus(w, http.StatusOK, page)
		}
		return err
	}))
	mux.Handle("GET "+path+"/contributions", wrap(func(w http.ResponseWriter, r *http.Request) error {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		contributions, err := service.Contributions(r.Context(), scope)
		if err == nil {
			writeJSONStatus(w, http.StatusOK, contributions)
		}
		return err
	}))
	mux.Handle("GET "+path+"/balances", wrap(func(w http.ResponseWriter, r *http.Request) error {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		balances, err := service.PairBalances(r.Context(), scope)
		if err == nil {
			writeJSONStatus(w, http.StatusOK, balances)
		}
		return err
	}))
	mux.Handle("GET "+path+"/{expenseId}", wrap(func(w http.ResponseWriter, r *http.Request) error {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		var id pgtype.UUID
		if raw := r.PathValue("expenseId"); id.Scan(raw) != nil || !id.Valid || id.String() != raw {
			return sharedexpenses.ErrUnavailable
		}
		expense, err := service.Detail(r.Context(), scope, id)
		if err == nil {
			writeJSONStatus(w, http.StatusOK, expense)
		}
		return err
	}))
}

func RegisterSharedExpenseInbox(mux httpx.Router, service *sharedexpenses.Service,
	sessions identityhttp.SessionValidator, logger *slog.Logger,
) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, _ := identityhttp.PrincipalFromContext(r.Context())
		values, err := url.ParseQuery(r.URL.RawQuery)
		cursors, supplied := values["before"]
		if err != nil || (supplied && (len(cursors) != 1 || cursors[0] == "")) {
			writeSharedExpenseError(w, r, logger, sharedexpenses.ErrCursor)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		page, err := service.Inbox(ctx, principal, values.Get("before"))
		if err != nil {
			writeSharedExpenseError(w, r, logger, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, page)
	})
	mux.Handle("GET /api/v1/me/shared-expense-inbox", identityhttp.RequireSession(sessions, logger, handler))
}

func sharedExpenseCursor(r *http.Request) (pgtype.UUID, error) {
	var before pgtype.UUID
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return pgtype.UUID{}, spaces.InvalidHouseholdField("before")
	}
	if cursors, supplied := values["before"]; supplied {
		if len(cursors) != 1 || before.Scan(cursors[0]) != nil || !before.Valid || before.String() != cursors[0] {
			return pgtype.UUID{}, spaces.InvalidHouseholdField("before")
		}
	}
	return before, nil
}
