package httpapi

import (
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/planning"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func (h goalHandlers) registerHouseholdGoals(mux httpx.Router, owner, home func(ownerHandler, bool) http.Handler) {
	const root = "/api/v1/spaces/{spaceId}/household-goals"
	mux.Handle("GET /api/v1/spaces/{spaceId}/household-earmarks", owner(func(w http.ResponseWriter, r *http.Request, s spaces.AuthorizedSpace) error {
		rows, err := h.service.PrivateEarmarks(r.Context(), s)
		if err == nil {
			writeJSON(w, 200, rows)
		}
		return err
	}, false))
	mux.Handle("GET "+root, home(func(w http.ResponseWriter, r *http.Request, s spaces.AuthorizedSpace) error {
		rows, err := h.service.HouseholdGoals(r.Context(), s)
		if err == nil {
			writeJSON(w, 200, rows)
		}
		return err
	}, false))
	mux.Handle("POST "+root, home(func(w http.ResponseWriter, r *http.Request, s spaces.AuthorizedSpace) error {
		return h.saveHomeGoal(w, r, s, pgtype.UUID{})
	}, true))
	mux.Handle("PUT "+root+"/{goalId}", home(goalItem(h.saveHomeGoal), true))
	mux.Handle("GET "+root+"/{goalId}/contributions", home(goalItem(h.homeHistory), false))
	mux.Handle("POST "+root+"/{goalId}/contributions", home(goalItem(h.fundHomeGoal), true))
}

type goalReference struct {
	ID string `json:"id"`
}

func (h goalHandlers) saveHomeGoal(w http.ResponseWriter, r *http.Request, s spaces.AuthorizedSpace, id pgtype.UUID) error {
	var input planning.HouseholdGoalInput
	var key string
	var err error
	status := http.StatusOK
	if !id.Valid {
		key, err = goalKey(r)
		if err != nil {
			return err
		}
		status = http.StatusCreated
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	saved, err := h.service.SaveHouseholdGoal(r.Context(), s, id, key, input)
	if err == nil {
		writeJSON(w, status, goalReference{saved.String()})
	}
	return err
}

func (h goalHandlers) fundHomeGoal(w http.ResponseWriter, r *http.Request, s spaces.AuthorizedSpace, id pgtype.UUID) error {
	key, err := goalKey(r)
	if err != nil {
		return err
	}
	var input planning.CreateGoalContribution
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	if err := h.service.FundHouseholdGoal(r.Context(), s, id, key, input); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, goalReference{id.String()})
	return nil
}

func (h goalHandlers) homeHistory(w http.ResponseWriter, r *http.Request, s spaces.AuthorizedSpace, id pgtype.UUID) error {
	query, err := goalQuery(r, "cursor")
	if err != nil {
		return err
	}
	page, err := h.service.HouseholdHistory(r.Context(), s, id, query.Get("cursor"))
	if err == nil {
		writeJSON(w, http.StatusOK, page)
	}
	return err
}
