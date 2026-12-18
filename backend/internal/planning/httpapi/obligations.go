package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"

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

const obligationsPath = "/api/v1/spaces/{spaceId}/obligations"
const occurrencesPath = "/api/v1/spaces/{spaceId}/obligation-occurrences"
const remindersPath = "/api/v1/spaces/{spaceId}/reminders"

type obligationHandlers struct {
	service *planning.Obligations
	logger  *slog.Logger
}

func RegisterObligations(mux httpx.Router, service *planning.Obligations, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string) {
	h := obligationHandlers{service: service, logger: logger}
	wrap := ownerHandlers(authorizer, sessions, logger, origin, h.writeError)
	item := obligationsPath + "/{obligationId}"
	occurrence := occurrencesPath + "/{occurrenceId}"
	reminder := remindersPath + "/{occurrenceId}"
	mux.Handle("GET "+obligationsPath, wrap(h.list, false))
	mux.Handle("POST "+obligationsPath, wrap(h.create, true))
	mux.Handle("GET "+item, wrap(h.get, false))
	mux.Handle("PATCH "+item, wrap(h.patch, true))
	mux.Handle("DELETE "+item, wrap(h.archive, true))
	mux.Handle("GET "+occurrencesPath, wrap(h.listOccurrences, false))
	mux.Handle("POST "+occurrence+"/link", wrap(h.link, true))
	mux.Handle("DELETE "+occurrence+"/link", wrap(occurrenceTransition(service.Unlink), true))
	mux.Handle("POST "+occurrence+"/pay", wrap(h.pay, true))
	mux.Handle("POST "+occurrence+"/skip", wrap(occurrenceTransition(service.Skip), true))
	mux.Handle("DELETE "+occurrence+"/skip", wrap(occurrenceTransition(service.Unskip), true))
	mux.Handle("PATCH "+occurrence, wrap(h.adjustEstimate, true))
	mux.Handle("GET "+remindersPath, wrap(h.listReminders, false))
	mux.Handle("POST "+reminder+"/dismiss", wrap(h.dismissReminder, true))
	mux.Handle("POST "+reminder+"/snooze", wrap(h.snoozeReminder, true))
}

func readQuery(raw string, allowed ...string) (url.Values, error) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return nil, planning.ValidationError("query")
	}
	for name, values := range query {
		if !slices.Contains(allowed, name) || len(values) != 1 || values[0] == "" {
			return nil, planning.ValidationError("query")
		}
	}
	return query, nil
}

func (h obligationHandlers) list(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	query, err := readQuery(r.URL.RawQuery, "cursor")
	if err != nil {
		return err
	}
	page, err := h.service.List(r.Context(), space, query.Get("cursor"))
	if err == nil {
		writeJSON(w, http.StatusOK, page)
	}
	return err
}

func (h obligationHandlers) get(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	item, err := h.service.Get(r.Context(), space, planning.ParseID(r.PathValue("obligationId")))
	if err == nil {
		writeJSON(w, http.StatusOK, item)
	}
	return err
}

func requestKey(r *http.Request) (string, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return "", planning.ValidationError("Idempotency-Key")
	}
	return keys[0], nil
}

func (h obligationHandlers) create(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	key, err := requestKey(r)
	if err != nil {
		return err
	}
	var fields planning.ObligationFields
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		return err
	}
	item, err := h.service.Create(r.Context(), space, key, fields)
	if err == nil {
		w.Header().Set("Location", "/api/v1/spaces/"+space.SpaceID().String()+"/obligations/"+item.ID)
		writeJSON(w, http.StatusCreated, item)
	}
	return err
}

func (h obligationHandlers) patch(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var fields planning.ObligationFields
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		return err
	}
	return noContent(w, h.service.Update(r.Context(), space, planning.ParseID(r.PathValue("obligationId")), fields))
}

func (h obligationHandlers) archive(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	status := "ARCHIVED"
	fields := planning.ObligationFields{Status: planning.Field[string]{Present: true, Value: &status}}
	return noContent(w, h.service.Update(r.Context(), space, planning.ParseID(r.PathValue("obligationId")), fields))
}

func (h obligationHandlers) listOccurrences(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	query, err := readQuery(r.URL.RawQuery, "from", "to", "status", "cursor")
	if err != nil {
		return err
	}
	page, err := h.service.ListOccurrences(r.Context(), space, query.Get("from"), query.Get("to"), query.Get("status"), query.Get("cursor"))
	if err == nil {
		writeJSON(w, http.StatusOK, page)
	}
	return err
}

func (h obligationHandlers) link(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	key, err := requestKey(r)
	if err != nil {
		return err
	}
	var input struct {
		TransactionID string `json:"transactionId"`
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	return noContent(w, h.service.Link(r.Context(), space, planning.ParseID(r.PathValue("occurrenceId")), planning.ParseID(input.TransactionID), key))
}

func (h obligationHandlers) pay(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	key, err := requestKey(r)
	if err != nil {
		return err
	}
	var input planning.ExpensePayment
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		return err
	}
	return noContent(w, h.service.Pay(r.Context(), space, planning.ParseID(r.PathValue("occurrenceId")), key, input))
}

func (h obligationHandlers) adjustEstimate(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var input struct {
		ExpectedAmount string `json:"expectedAmount"`
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	return noContent(w, h.service.AdjustEstimate(r.Context(), space, planning.ParseID(r.PathValue("occurrenceId")), input.ExpectedAmount))
}

func (h obligationHandlers) listReminders(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	if _, err := readQuery(r.URL.RawQuery); err != nil {
		return err
	}
	reminders, err := h.service.ListReminders(r.Context(), space)
	if err == nil {
		writeJSON(w, http.StatusOK, reminders)
	}
	return err
}

func (h obligationHandlers) dismissReminder(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	return noContent(w, h.service.DismissReminder(r.Context(), space, planning.ParseID(r.PathValue("occurrenceId"))))
}

func (h obligationHandlers) snoozeReminder(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var input struct {
		Days int `json:"days"`
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	return noContent(w, h.service.SnoozeReminder(r.Context(), space, planning.ParseID(r.PathValue("occurrenceId")), input.Days))
}

func occurrenceTransition(run func(context.Context, spaces.AuthorizedSpace, pgtype.UUID) error) ownerHandler {
	return func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
		return noContent(w, run(r.Context(), space, planning.ParseID(r.PathValue("occurrenceId"))))
	}
}

func (h obligationHandlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid planning.ValidationError
	var invalidMovement transactions.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, spaces.ErrSpaceNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, planning.ErrObligationState):
		httpx.WriteError(w, http.StatusConflict, "OBLIGATION_STATE_CONFLICT", "La operación no es compatible con el estado actual.", nil)
	case errors.Is(err, transactions.ErrAlreadyReversed):
		httpx.WriteError(w, http.StatusConflict, "ALREADY_REVERSED", "El movimiento ya fue revertido.", nil)
	case errors.Is(err, posting.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	case errors.As(err, &invalid):
		invalidField(w, string(invalid))
	case errors.As(err, &invalidMovement):
		invalidField(w, string(invalidMovement))
	case errors.Is(err, httpx.ErrJSONContentType):
		invalidField(w, "contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		invalidField(w, "body")
	default:
		h.logger.ErrorContext(r.Context(), "obligation operation failed")
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}
