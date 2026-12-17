package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type movementService interface {
	List(context.Context, spaces.AuthorizedSpace, pgtype.UUID, int32) ([]transactions.Movement, error)
	Get(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (transactions.Movement, error)
	Create(context.Context, spaces.AuthorizedSpace, string, transactions.CreateMovement) (transactions.Movement, error)
	Reverse(context.Context, spaces.AuthorizedSpace, string, pgtype.UUID) (transactions.Movement, error)
}

const movementsPath = "/api/v1/spaces/{spaceId}/transactions"

func RegisterMovements(mux *http.ServeMux, service movementService, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string) {
	handlers := movementHandlers{service: service, logger: logger, cursors: newCursorCodec()}
	wrap := func(fn func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace), write bool) http.Handler {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, ok := spaceshttp.AuthorizedSpaceFromContext(r.Context())
			if !ok || !space.IsPersonalOwner() {
				handlers.writeError(w, r, spaces.ErrSpaceNotFound)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			fn(w, r.WithContext(ctx), space)
		})
		var guarded http.Handler = handler
		if write {
			guarded = httpx.RequireSameOrigin(origin, handler)
		}
		return identityhttp.RequireSession(sessions, logger, spaceshttp.RequireSpace(authorizer, logger)(guarded))
	}
	mux.Handle("GET "+movementsPath, wrap(handlers.list, false))
	mux.Handle("GET "+movementsPath+"/{transactionId}", wrap(handlers.get, false))
	mux.Handle("POST "+movementsPath, wrap(handlers.create, true))
	mux.Handle("POST "+movementsPath+"/{transactionId}/reversal", wrap(handlers.reverse, true))
}

type movementHandlers struct {
	service movementService
	logger  *slog.Logger
	cursors cursorCodec
}

func (h movementHandlers) list(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.writeError(w, r, transactions.ValidationError("query"))
		return
	}
	limit, cursor, err := h.page(query, space.SpaceID())
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	rows, err := h.service.List(r.Context(), space, cursor, limit+1)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		value := h.cursors.encode(space.SpaceID(), transactions.ParseID(rows[len(rows)-1].ID))
		next = &value
	}
	writeMovementJSON(w, http.StatusOK, struct {
		Transactions []transactions.Movement `json:"transactions"`
		NextCursor   *string                 `json:"nextCursor"`
	}{Transactions: rows, NextCursor: next})
}

func (h movementHandlers) page(query url.Values, space pgtype.UUID) (int32, pgtype.UUID, error) {
	var cursor pgtype.UUID
	limit := int32(50)
	for field, values := range query {
		if len(values) != 1 || (field != "limit" && field != "cursor") {
			return 0, cursor, transactions.ValidationError("query")
		}
	}
	if query.Has("limit") {
		value, err := strconv.ParseUint(query.Get("limit"), 10, 8)
		if err != nil || value < 1 || value > 100 {
			return 0, cursor, transactions.ValidationError("limit")
		}
		limit = int32(value)
	}
	if query.Has("cursor") {
		var ok bool
		cursor, ok = h.cursors.decode(space, query.Get("cursor"))
		if !ok {
			return 0, cursor, transactions.ValidationError("cursor")
		}
	}
	return limit, cursor, nil
}

func (h movementHandlers) get(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("transactionId"))
	item, err := h.service.Get(r.Context(), space, id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeMovementJSON(w, http.StatusOK, item)
}

func (h movementHandlers) create(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.CreateMovement
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.Create(r.Context(), space, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) reverse(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("transactionId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.Reverse(r.Context(), space, key, id)
	h.created(w, r, space, item, err)
}

func movementKey(r *http.Request) (string, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return "", transactions.ValidationError("Idempotency-Key")
	}
	return keys[0], nil
}

func (h movementHandlers) created(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, item transactions.Movement, err error) {
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/spaces/"+space.SpaceID().String()+"/transactions/"+item.ID)
	writeMovementJSON(w, http.StatusCreated, item)
}

func writeMovementJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h movementHandlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid transactions.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, spaces.ErrSpaceNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, transactions.ErrAlreadyReversed):
		httpx.WriteError(w, http.StatusConflict, "ALREADY_REVERSED", "El movimiento ya fue revertido.", nil)
	case errors.Is(err, transactions.ErrNotReversible):
		httpx.WriteError(w, http.StatusConflict, "NOT_REVERSIBLE", "El movimiento no admite reversión.", nil)
	case errors.Is(err, posting.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	case errors.As(err, &invalid):
		invalidMovement(w, string(invalid))
	case errors.Is(err, httpx.ErrJSONContentType):
		invalidMovement(w, "contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		invalidMovement(w, "body")
	default:
		h.logger.ErrorContext(r.Context(), "financial transaction operation failed")
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}

func invalidMovement(w http.ResponseWriter, field string) {
	httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.", map[string][]string{"fields": {field}})
}
