package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

const installmentPurchasesPath = "/api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases"

func (h movementHandlers) createInstallmentPurchase(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	cardID := transactions.ParseID(r.PathValue("accountId"))
	if !cardID.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.CreateInstallmentPurchase
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.CreateInstallmentPurchase(r.Context(), space, cardID, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) listInstallmentPurchases(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	cardID := transactions.ParseID(r.PathValue("accountId"))
	if !cardID.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		h.writeError(w, r, transactions.ValidationError("query"))
		return
	}
	for name, values := range query {
		switch name {
		case "cursor", "pageSize":
			if len(values) != 1 || values[0] == "" {
				h.writeError(w, r, transactions.ValidationError(name))
				return
			}
		default:
			h.writeError(w, r, transactions.ValidationError("query"))
			return
		}
	}
	pageSize := transactions.DefaultInstallmentPageSize
	if values, ok := query["pageSize"]; ok {
		value, err := strconv.ParseUint(values[0], 10, 16)
		if err != nil || value < 1 || value > uint64(transactions.MaxInstallmentPageSize) {
			h.writeError(w, r, transactions.ValidationError("pageSize"))
			return
		}
		pageSize = int32(value)
	}
	page, err := h.service.ListInstallmentPurchases(r.Context(), space, cardID, pageSize, query.Get("cursor"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeMovementJSON(w, http.StatusOK, page)
}
