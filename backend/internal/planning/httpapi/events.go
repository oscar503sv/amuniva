package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func (h handlers) registerEvents(mux httpx.Router, wrap func(ownerHandler, bool) http.Handler) {
	const events = "/api/v1/spaces/{spaceId}/event-budgets"
	const item = events + "/{budgetId}"
	const list = item + "/movements"
	const link = list + "/{transactionId}"
	mux.Handle("GET "+events, wrap(h.listEvents, false))
	mux.Handle("POST "+events, wrap(h.createEvent, true))
	mux.Handle("GET "+item, wrap(h.event, false))
	mux.Handle("PUT "+item, wrap(h.changeEvent, true))
	mux.Handle("DELETE "+item, wrap(h.changeEvent, true))
	mux.Handle("GET "+list, wrap(h.eventMovements, false))
	mux.Handle("PUT "+link, wrap(h.linkEvent, true))
	mux.Handle("DELETE "+link, wrap(h.linkEvent, true))
}

func (h handlers) listEvents(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) > 1 || (len(q) == 1 && len(q["status"]) != 1) {
		return planning.ValidationError("query")
	}
	status := "ACTIVE"
	if q.Has("status") {
		status = q.Get("status")
	}
	events, err := h.service.ListEvents(r.Context(), space, status)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		Budgets []planning.EventBudget `json:"budgets"`
	}{events})
	return nil
}

func (h handlers) createEvent(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 {
		return planning.ValidationError("Idempotency-Key")
	}
	var input planning.EventInput
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	event, err := h.service.CreateEvent(r.Context(), space, keys[0], input)
	if err != nil {
		return err
	}
	w.Header().Set("Location", r.URL.Path+"/"+event.ID)
	writeJSON(w, http.StatusCreated, event)
	return nil
}

func (h handlers) event(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	item, err := h.service.GetEvent(r.Context(), space, planning.ParseID(r.PathValue("budgetId")))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, item)
	return nil
}

func (h handlers) changeEvent(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	var input *planning.EventUpdate
	if r.Method == http.MethodPut {
		input = &planning.EventUpdate{}
		if err := httpx.DecodeStrictJSON(w, r, input, false); err != nil {
			return err
		}
	}
	return noContent(w, h.service.ChangeEvent(r.Context(), space, planning.ParseID(r.PathValue("budgetId")), planning.ParseID(budgetVersion(r)), input))
}

func (h handlers) eventMovements(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return planning.ValidationError("query")
	}
	for k, v := range q {
		if (k != "limit" && k != "cursor" && k != "candidates") || len(v) != 1 {
			return planning.ValidationError("query")
		}
	}
	limit := int64(30)
	if q.Has("limit") {
		limit, err = strconv.ParseInt(q.Get("limit"), 10, 32)
		if err != nil {
			return planning.ValidationError("limit")
		}
	}
	cursor := planning.ParseID(q.Get("cursor"))
	if q.Has("cursor") && !cursor.Valid {
		return planning.ValidationError("cursor")
	}
	candidates := q.Get("candidates") == "true"
	if q.Has("candidates") && (space.Kind() != spaces.KindHousehold || (!candidates && q.Get("candidates") != "false")) {
		return planning.ValidationError("candidates")
	}
	page, err := h.service.EventMovements(r.Context(), space, planning.ParseID(r.PathValue("budgetId")), cursor, int32(limit), candidates)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

func (h handlers) linkEvent(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) error {
	return noContent(w, h.service.SetEventMovement(r.Context(), space, planning.ParseID(r.PathValue("budgetId")), planning.ParseID(r.PathValue("transactionId")), r.Method == http.MethodPut))
}
