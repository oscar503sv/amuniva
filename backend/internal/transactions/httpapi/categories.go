package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"

	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type categoryService interface {
	List(context.Context, spaces.AuthorizedSpace, transactions.CategoryKind) ([]transactions.Category, error)
}

func RegisterCategories(mux *http.ServeMux, service categoryService, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger) {
	list := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		space, ok := spaceshttp.AuthorizedSpaceFromContext(r.Context())
		if !ok || !space.IsPersonalOwner() {
			httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
			return
		}
		kind, valid := categoryFilter(r.URL.RawQuery)
		if !valid {
			httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.", map[string][]string{"fields": {"kind"}})
			return
		}
		categories, err := service.List(r.Context(), space, kind)
		if err != nil {
			logger.ErrorContext(r.Context(), "category list failed")
			httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_ = json.NewEncoder(w).Encode(struct {
			Categories []transactions.Category `json:"categories"`
		}{Categories: categories})
	})
	mux.Handle("GET /api/v1/spaces/{spaceId}/categories",
		identityhttp.RequireSession(sessions, logger, spaceshttp.RequireSpace(authorizer, logger)(list)))
}

func categoryFilter(rawQuery string) (transactions.CategoryKind, bool) {
	query, err := url.ParseQuery(rawQuery)
	kinds, supplied := query["kind"]
	kind := transactions.CategoryKind(query.Get("kind"))
	return kind, err == nil && (!supplied || (len(kinds) == 1 && kind.Valid()))
}
