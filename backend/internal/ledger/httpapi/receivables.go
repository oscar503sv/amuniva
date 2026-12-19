package httpapi

import (
	"encoding/json/jsontext"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
)

func registerReceivableRoutes(mux httpx.Router, service accountService, wrap func(http.Handler, bool, func(http.Handler) http.Handler) http.Handler, accountPath string, ledgerGuard func(http.Handler) http.Handler, logger *slog.Logger) {
	receivablePath := accountPath + "/receivable"
	handler := func(run func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace, pgtype.UUID) (any, error)) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, _ := spaceshttp.AuthorizedSpaceFromContext(r.Context())
			id := parseAccountID(r.PathValue("accountId"))
			if !id.Valid {
				writeError(r.Context(), logger, w, ledger.ErrAccountNotFound)
				return
			}
			value, err := run(w, r, space, id)
			if err != nil {
				writeError(r.Context(), logger, w, err)
				return
			}
			writeJSON(w, http.StatusOK, value)
		})
	}
	mux.Handle("GET "+receivablePath, wrap(handler(func(_ http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (any, error) {
		return service.GetReceivable(r.Context(), space, id)
	}), false, nil))
	mux.Handle("PATCH "+receivablePath, wrap(handler(func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (any, error) {
		patch, err := decodeReceivablePatch(w, r)
		if err != nil {
			return nil, err
		}
		return service.UpdateReceivable(r.Context(), space, id, patch)
	}), true, ledgerGuard))
}

func decodeReceivablePatch(w http.ResponseWriter, r *http.Request) (ledger.ReceivablePatch, error) {
	var fields struct {
		Debtor         jsontext.Value `json:"debtor"`
		OriginalAmount jsontext.Value `json:"originalAmount"`
		ExpectedDate   jsontext.Value `json:"expectedDate"`
		Note           jsontext.Value `json:"note"`
	}
	var patch ledger.ReceivablePatch
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		return patch, accountJSONError(err)
	}
	if err := decodeChange(fields.Debtor, "debtor", false, &patch.Debtor); err != nil {
		return patch, err
	}
	if err := decodeChange(fields.OriginalAmount, "originalAmount", false, &patch.OriginalAmount); err != nil {
		return patch, err
	}
	patch.ExpectedDate.Set = len(fields.ExpectedDate) != 0
	if err := decodeChange(fields.ExpectedDate, "expectedDate", true, &patch.ExpectedDate.Value); err != nil {
		return patch, err
	}
	patch.Note.Set = len(fields.Note) != 0
	if err := decodeChange(fields.Note, "note", true, &patch.Note.Value); err != nil {
		return patch, err
	}
	if patch.Debtor == nil && patch.OriginalAmount == nil && !patch.ExpectedDate.Set && !patch.Note.Set {
		return patch, ledger.ValidationError("body")
	}
	return patch, nil
}
