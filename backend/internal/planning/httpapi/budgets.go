package httpapi

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

const path = "/api/v1/spaces/{spaceId}/budgets"

type handlers struct {
	service *planning.Budgets
	logger  *slog.Logger
}

func Register(mux httpx.Router, service *planning.Budgets, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits ...*identityhttp.UserRateLimiters) {
	h := handlers{service: service, logger: logger}
	rateLimits := identityhttp.ResolveUserRateLimiters(limits, nil)
	generalGuard := rateLimits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	personal := ownerHandlers(authorizer, sessions, logger, origin, h.writeError, generalGuard)
	h.register(mux, path, personal)
	h.registerEvents(mux, spaceHandlers(authorizer, sessions, logger, origin, h.writeError, generalGuard, spaces.KindPersonal, spaces.KindHousehold))
	const householdPath = "/api/v1/spaces/{spaceId}/household-budgets"
	wrap := spaceHandlers(authorizer, sessions, logger, origin, h.writeError, generalGuard, spaces.KindHousehold)
	h.register(mux, householdPath, wrap)
	mux.Handle("PUT "+householdPath+"/{budgetId}/expenses/{expenseId}", wrap(h.classify, true))
}

func (h handlers) register(mux httpx.Router, path string, wrap func(ownerHandler, bool) http.Handler) {
	item := path + "/{budgetId}"
	allocation := item + "/allocations/{categoryId}"
	mux.Handle("GET "+path, wrap(h.list, false))
	mux.Handle("POST "+path, wrap(h.create, true))
	mux.Handle("GET "+item, wrap(h.get, false))
	mux.Handle("PATCH "+item, wrap(h.patch, true))
	mux.Handle("DELETE "+item, wrap(h.delete, true))
	mux.Handle("PUT "+allocation, wrap(h.putAllocation, true))
	mux.Handle("DELETE "+allocation, wrap(h.deleteAllocation, true))
}

func ownerHandlers(authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string,
	writeError func(http.ResponseWriter, *http.Request, error), guard func(http.Handler) http.Handler) func(ownerHandler, bool) http.Handler {
	return spaceHandlers(authorizer, sessions, logger, origin, writeError, guard, spaces.KindPersonal)
}

func spaceHandlers(authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string,
	writeError func(http.ResponseWriter, *http.Request, error), guard func(http.Handler) http.Handler, kinds ...spaces.Kind) func(ownerHandler, bool) http.Handler {
	return func(fn ownerHandler, write bool) http.Handler {
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, ok := spaceshttp.AuthorizedSpaceFromContext(r.Context())
			if !ok || !slices.Contains(kinds, space.Kind()) || (space.Kind() == spaces.KindPersonal && !space.IsPersonalOwner()) {
				writeError(w, r, spaces.ErrSpaceNotFound)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := fn(w, r.WithContext(ctx), space); err != nil {
				writeError(w, r, err)
			}
		})
		if guard != nil && write {
			handler = guard(handler)
		}
		if write {
			handler = httpx.RequireSameOrigin(origin, handler)
		}
		handler = spaceshttp.RequireSpace(authorizer, logger)(handler)
		return identityhttp.RequireSession(sessions, logger, handler)
	}
}

type ownerHandler func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace) error

func (h handlers) list(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 2 || len(query["from"]) != 1 || len(query["to"]) != 1 {
		return planning.ValidationError("query")
	}
	budgets, err := h.service.List(r.Context(), space, query.Get("from"), query.Get("to"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		Budgets []planning.Budget `json:"budgets"`
	}{Budgets: budgets})
	return nil
}

func (h handlers) get(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	if space.Kind() == spaces.KindHousehold {
		detail, err := h.service.GetHousehold(r.Context(), space, planning.ParseID(r.PathValue("budgetId")))
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, detail)
		return nil
	}
	detail, err := h.service.Get(r.Context(), space, planning.ParseID(r.PathValue("budgetId")))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, detail)
	return nil
}

func (h handlers) create(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return planning.ValidationError("Idempotency-Key")
	}
	var input planning.CreateBudget
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	budget, err := h.service.Create(r.Context(), space, keys[0], input)
	if err != nil {
		return err
	}
	w.Header().Set("Location", r.URL.Path+"/"+budget.ID)
	writeJSON(w, http.StatusCreated, budget)
	return nil
}

func (h handlers) patch(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var fields struct {
		TotalLimit jsontext.Value `json:"totalLimit"`
	}
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		return err
	}
	var limit *string
	if len(fields.TotalLimit) == 0 || json.Unmarshal(fields.TotalLimit, &limit) != nil {
		return planning.ValidationError("totalLimit")
	}
	if space.Kind() == spaces.KindHousehold {
		return noContent(w, h.service.UpdateHouseholdLimit(r.Context(), space, householdEdit(r), limit))
	}
	err := h.service.UpdateLimit(r.Context(), space, planning.ParseID(r.PathValue("budgetId")), limit)
	return noContent(w, err)
}

func (h handlers) delete(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	if space.Kind() == spaces.KindHousehold {
		return noContent(w, h.service.DeleteHouseholdBudget(r.Context(), space, householdEdit(r)))
	}
	err := h.service.Delete(r.Context(), space, planning.ParseID(r.PathValue("budgetId")))
	return noContent(w, err)
}

func (h handlers) putAllocation(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var input struct {
		Amount string `json:"amount"`
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	if space.Kind() == spaces.KindHousehold {
		return noContent(w, h.service.PutHouseholdAllocation(r.Context(), space, householdEdit(r), planning.ParseID(r.PathValue("categoryId")), input.Amount))
	}
	err := h.service.PutAllocation(r.Context(), space, planning.ParseID(r.PathValue("budgetId")), planning.ParseID(r.PathValue("categoryId")), input.Amount)
	return noContent(w, err)
}

func (h handlers) deleteAllocation(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	if space.Kind() == spaces.KindHousehold {
		return noContent(w, h.service.DeleteHouseholdAllocation(r.Context(), space, householdEdit(r), planning.ParseID(r.PathValue("categoryId"))))
	}
	err := h.service.DeleteAllocation(r.Context(), space, planning.ParseID(r.PathValue("budgetId")), planning.ParseID(r.PathValue("categoryId")))
	return noContent(w, err)
}

func householdEdit(r *http.Request) planning.HouseholdEdit {
	edit := planning.HouseholdEdit{ID: planning.ParseID(r.PathValue("budgetId"))}
	edit.Version = planning.ParseID(budgetVersion(r))
	return edit
}

func budgetVersion(r *http.Request) string {
	if versions := r.Header.Values("Budget-Version"); len(versions) == 1 {
		return versions[0]
	}
	return ""
}

func (h handlers) classify(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var input struct {
		CategoryID jsontext.Value `json:"categoryId"`
	}
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		return err
	}
	var category *string
	if len(input.CategoryID) == 0 || json.Unmarshal(input.CategoryID, &category) != nil {
		return planning.ValidationError("categoryId")
	}
	return noContent(w, h.service.ClassifyExpense(r.Context(), space, householdEdit(r), planning.ParseID(r.PathValue("expenseId")), category))
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h handlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var planLimit *spaces.PlanLimit
	var invalid planning.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, spaces.ErrSpaceNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, posting.ErrTransientConflict):
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, http.StatusServiceUnavailable, "TRANSIENT_CONFLICT", "Intenta de nuevo en un momento.", nil)
	case errors.As(err, &planLimit):
		httpx.WriteError(w, http.StatusConflict, "PLAN_LIMIT_REACHED", "El espacio alcanzó el límite del plan.", planLimit)
	case errors.Is(err, transactions.ErrEventArchived):
		httpx.WriteError(w, http.StatusConflict, "EVENT_BUDGET_ARCHIVED", "Reactiva el evento antes de asignar gastos.", nil)
	case errors.Is(err, transactions.ErrEventIneligible):
		httpx.WriteError(w, http.StatusConflict, "EVENT_EXPENSE_INELIGIBLE", "Solo se admiten gastos vigentes e intereses o cargos de préstamos.", nil)
	case errors.Is(err, transactions.ErrEventShared):
		httpx.WriteError(w, http.StatusConflict, "EVENT_EXPENSE_SHARED", "Los gastos compartidos no se pueden asignar a eventos personales.", nil)
	case errors.Is(err, planning.ErrBudgetVersion):
		httpx.WriteError(w, http.StatusConflict, "BUDGET_VERSION_CONFLICT", "Actualiza el presupuesto antes de editarlo.", nil)
	case errors.Is(err, planning.ErrPeriodExists):
		httpx.WriteError(w, http.StatusConflict, "BUDGET_PERIOD_EXISTS", "Ya existe un presupuesto para ese mes.", nil)
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	case errors.As(err, &invalid):
		invalidField(w, string(invalid))
	case errors.Is(err, httpx.ErrJSONContentType):
		invalidField(w, "contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		invalidField(w, "body")
	default:
		h.logger.ErrorContext(r.Context(), "budget operation failed")
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}

func invalidField(w http.ResponseWriter, field string) {
	httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.", map[string][]string{"fields": {field}})
}
