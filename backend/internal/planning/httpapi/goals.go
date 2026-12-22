package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type goalHandlers struct {
	service *planning.Goals
	logger  *slog.Logger
}

func RegisterGoals(mux httpx.Router, service *planning.Goals, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits ...*identityhttp.UserRateLimiters) {
	h := goalHandlers{service: service, logger: logger}
	rateLimits := identityhttp.ResolveUserRateLimiters(limits, nil)
	guard := rateLimits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	wrap := ownerHandlers(authorizer, sessions, logger, origin, h.writeError, guard)
	h.registerHouseholdGoals(mux, wrap, spaceHandlers(authorizer, sessions, logger, origin, h.writeError, guard, spaces.KindHousehold))
	const root = "/api/v1/spaces/{spaceId}/goals"
	const item = root + "/{goalId}"
	const contributions = item + "/contributions"
	mux.Handle("GET "+root, wrap(h.list, false))
	mux.Handle("POST "+root, wrap(h.create, true))
	mux.Handle("GET "+item, wrap(goalItem(h.get), false))
	mux.Handle("PATCH "+item, wrap(goalItem(h.patch), true))
	mux.Handle("GET "+contributions, wrap(goalItem(h.listContributions), false))
	mux.Handle("POST "+item+"/uses", wrap(goalItem(h.use), true))
	mux.Handle("POST "+contributions, wrap(goalItem(h.addContribution), true))
	mux.Handle("POST "+contributions+"/{contributionId}/void", wrap(goalItem(h.voidContribution), true))
}

func goalItem(fn func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace, pgtype.UUID) error) ownerHandler {
	return func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
		id := planning.ParseID(r.PathValue("goalId"))
		if !id.Valid {
			return spaces.ErrSpaceNotFound
		}
		return fn(w, r, space, id)
	}
}

func goalQuery(r *http.Request, allowed ...string) (url.Values, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, planning.ValidationError("query")
	}
	for key, values := range query {
		valid := false
		for _, field := range allowed {
			valid = valid || key == field
		}
		if !valid || len(values) != 1 || values[0] == "" {
			return nil, planning.ValidationError("query")
		}
	}
	return query, nil
}

func goalKey(r *http.Request) (string, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return "", planning.ValidationError("Idempotency-Key")
	}
	return keys[0], nil
}

func (h goalHandlers) list(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	query, err := goalQuery(r, "status")
	if err != nil {
		return err
	}
	status := query.Get("status")
	if status == "" {
		status = "ACTIVE"
	}
	goals, err := h.service.List(r.Context(), space, status)
	if err == nil {
		writeJSON(w, http.StatusOK, struct {
			Goals []planning.Goal `json:"goals"`
		}{Goals: goals})
	}
	return err
}

func (h goalHandlers) create(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	key, err := goalKey(r)
	if err != nil {
		return err
	}
	var input planning.CreateGoal
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	goal, err := h.service.Create(r.Context(), space, key, input)
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/spaces/"+space.SpaceID().String()+"/goals/"+goal.ID)
	writeJSON(w, http.StatusCreated, goal)
	return nil
}

func (h goalHandlers) get(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	goal, err := h.service.Get(r.Context(), space, id)
	if err == nil {
		writeJSON(w, http.StatusOK, goal)
	}
	return err
}

func (h goalHandlers) patch(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	var input planning.GoalFields
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		return err
	}
	goal, err := h.service.Update(r.Context(), space, id, input)
	if err == nil {
		writeJSON(w, http.StatusOK, goal)
	}
	return err
}

func (h goalHandlers) listContributions(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	query, err := goalQuery(r, "cursor", "pageSize")
	if err != nil {
		return err
	}
	size := int64(20)
	if raw := query.Get("pageSize"); raw != "" {
		size, err = strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return planning.ValidationError("pageSize")
		}
	}
	page, err := h.service.ListContributions(r.Context(), space, id, query.Get("cursor"), int32(size))
	if err == nil {
		writeJSON(w, http.StatusOK, page)
	}
	return err
}

func (h goalHandlers) addContribution(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	key, err := goalKey(r)
	if err != nil {
		return err
	}
	var input planning.CreateGoalContribution
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	contribution, err := h.service.AddContribution(r.Context(), space, id, key, input)
	if err == nil {
		writeJSON(w, http.StatusCreated, contribution)
	}
	return err
}

func (h goalHandlers) use(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	key, err := goalKey(r)
	if err != nil {
		return err
	}
	var input transactions.CreateGoalUse
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	result, err := h.service.Use(r.Context(), space, id, key, input)
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/spaces/"+space.SpaceID().String()+"/transactions/"+result.Movement.ID)
	writeJSON(w, http.StatusCreated, result)
	return nil
}

func (h goalHandlers) voidContribution(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	contributionID := planning.ParseID(r.PathValue("contributionId"))
	if !contributionID.Valid {
		return spaces.ErrSpaceNotFound
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		return err
	}
	return noContent(w, h.service.VoidContribution(r.Context(), space, id, contributionID))
}

func (h goalHandlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var planLimit *spaces.PlanLimit
	switch {
	case errors.As(err, &planLimit):
		httpx.WriteError(w, http.StatusConflict, "PLAN_LIMIT_REACHED", "El espacio alcanzó el límite del plan.", planLimit)
	case errors.Is(err, planning.ErrGoalAccountArchived), errors.Is(err, transactions.ErrGoalUseAccountArchived):
		httpx.WriteError(w, http.StatusConflict, "ACCOUNT_ARCHIVED", "Reactiva la cuenta para cambiar su apartado.", nil)
	case errors.Is(err, planning.ErrGoalInsufficientAvailable), errors.Is(err, transactions.ErrGoalUseInsufficientAvailable):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_AVAILABLE", "Saldo disponible insuficiente.", nil)
	case errors.Is(err, planning.ErrGoalInsufficientEarmark):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_EARMARK", "El importe supera lo apartado en esta cuenta para la meta.", nil)
	case errors.Is(err, transactions.ErrGoalUseNoEarmark):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "NO_EARMARK", "Esta cuenta ya no tiene dinero apartado para la meta.", nil)
	case errors.Is(err, posting.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
	case errors.Is(err, planning.ErrGoalUseReversalRequired):
		httpx.WriteError(w, http.StatusConflict, "GOAL_USE_REVERSAL_REQUIRED", "Revierte el gasto para volver a apartar el dinero.", nil)
	case errors.Is(err, planning.ErrGoalHasEarmarks):
		httpx.WriteError(w, http.StatusConflict, "GOAL_HAS_EARMARKS", "Libera los apartados antes de archivar la meta.", nil)
	case errors.Is(err, planning.ErrGoalFeatureConflict):
		httpx.WriteError(w, http.StatusConflict, "GOAL_FEATURE_CONFLICT", "Otra meta se destacó al mismo tiempo.", nil)
	case errors.Is(err, planning.ErrGoalArchived), errors.Is(err, transactions.ErrGoalUseGoalArchived):
		httpx.WriteError(w, http.StatusConflict, "GOAL_STATE_CONFLICT", "La meta está archivada.", nil)
	case errors.Is(err, planning.ErrGoalProgressNegative):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "GOAL_PROGRESS_NEGATIVE", "El progreso quedaría por debajo de cero.", nil)
	case errors.Is(err, planning.ErrGoalProgressOverflow):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "GOAL_PROGRESS_OVERFLOW", "El progreso supera el límite permitido.", nil)
	case errors.Is(err, posting.ErrTransientConflict), errors.Is(err, idempotency.ErrPurged):
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, http.StatusServiceUnavailable, "TRANSIENT_CONFLICT", "Intenta de nuevo en un momento.", nil)
	default:
		h.writeCommonError(w, r, err)
	}
}

func (h goalHandlers) writeCommonError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid planning.ValidationError
	var movementInvalid transactions.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, spaces.ErrSpaceNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	case errors.As(err, &invalid):
		invalidField(w, string(invalid))
	case errors.As(err, &movementInvalid):
		invalidField(w, string(movementInvalid))
	case errors.Is(err, httpx.ErrJSONContentType):
		invalidField(w, "contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		invalidField(w, "body")
	default:
		h.logger.ErrorContext(r.Context(), "goal operation failed")
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}
