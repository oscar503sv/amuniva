package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func Register(mux httpx.Router, service *spaces.Service, sessions identityhttp.SessionValidator, logger *slog.Logger) {
	list := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := identityhttp.PrincipalFromContext(r.Context())
		if !ok {
			writeInternalError(r.Context(), logger, w, "space list missing principal")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		items, err := service.ListForUser(ctx, actor)
		if err != nil {
			writeUnavailable(ctx, logger, w, err)
			return
		}
		result := make([]spaceResponse, len(items))
		for i, item := range items {
			result[i] = responseFor(item)
		}
		writeJSON(w, result)
	})
	detail := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		space, ok := AuthorizedSpaceFromContext(r.Context())
		if !ok {
			writeInternalError(r.Context(), logger, w, "space detail missing authorized space")
			return
		}
		writeJSON(w, responseFor(space.Space()))
	})
	mux.Handle("GET /api/v1/spaces", identityhttp.RequireSession(sessions, logger, list))
	mux.Handle("GET /api/v1/spaces/{spaceId}", identityhttp.RequireSession(sessions, logger, RequireSpace(service, logger)(detail)))
}

type spaceResponse struct {
	ID           string      `json:"id"`
	Kind         spaces.Kind `json:"kind"`
	Name         string      `json:"name"`
	CurrencyCode string      `json:"currencyCode"`
	Role         spaces.Role `json:"role"`
}

func responseFor(space spaces.Space) spaceResponse {
	return spaceResponse{
		ID: space.ID.String(), Kind: space.Kind, Name: space.Name,
		CurrencyCode: space.CurrencyCode, Role: space.Role,
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	writeJSONStatus(w, http.StatusOK, value)
}

func writeJSONStatus(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
