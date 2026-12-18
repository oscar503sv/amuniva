package httpapi

import (
	"encoding/json"
	"encoding/json/jsontext"
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func (h movementHandlers) patch(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("transactionId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	var fields struct {
		CategoryID  jsontext.Value `json:"categoryId"`
		Description jsontext.Value `json:"description"`
	}
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		h.writeError(w, r, err)
		return
	}
	input := transactions.MovementPatch{SetCategory: len(fields.CategoryID) != 0}
	if input.SetCategory && json.Unmarshal(fields.CategoryID, &input.CategoryID) != nil {
		invalidMovement(w, "categoryId")
		return
	}
	if len(fields.Description) != 0 &&
		(json.Unmarshal(fields.Description, &input.Description) != nil || input.Description == nil) {
		invalidMovement(w, "description")
		return
	}
	if !input.SetCategory && input.Description == nil {
		invalidMovement(w, "body")
		return
	}
	item, err := h.service.Update(r.Context(), space, id, input)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeMovementJSON(w, http.StatusOK, item)
}
