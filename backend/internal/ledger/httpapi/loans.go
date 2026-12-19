package httpapi

import (
	"encoding/json/jsontext"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
)

func parseAccountID(raw string) pgtype.UUID {
	var id pgtype.UUID
	if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
		return pgtype.UUID{}
	}
	return id
}

func registerLoanRoutes(mux httpx.Router, service accountService, wrap func(http.Handler, bool, func(http.Handler) http.Handler) http.Handler, accountPath string, ledgerGuard func(http.Handler) http.Handler, logger *slog.Logger) {
	loanPath := accountPath + "/loan"
	loanHandler := func(run func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace, pgtype.UUID) (any, error)) http.Handler {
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
	mux.Handle("GET "+loanPath, wrap(loanHandler(func(_ http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (any, error) {
		return service.GetLoan(r.Context(), space, id)
	}), false, nil))
	mux.Handle("PATCH "+loanPath, wrap(loanHandler(func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (any, error) {
		patch, err := decodeLoanPatch(w, r)
		if err != nil {
			return nil, err
		}
		return service.UpdateLoan(r.Context(), space, id, patch)
	}), true, ledgerGuard))
	mux.Handle("GET "+loanPath+"/suggestion", wrap(loanHandler(func(_ http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (any, error) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return nil, ledger.ValidationError("query")
		}
		for name, values := range query {
			if name != "date" || len(values) != 1 || values[0] == "" {
				return nil, ledger.ValidationError("query")
			}
		}
		return service.LoanSuggestion(r.Context(), space, id, query.Get("date"))
	}), false, nil))
	mux.Handle("GET "+loanPath+"/schedule", wrap(loanHandler(func(_ http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (any, error) {
		if r.URL.RawQuery != "" {
			return nil, ledger.ValidationError("query")
		}
		return service.LoanSchedule(r.Context(), space, id)
	}), false, nil))
}

func decodeLoanPatch(w http.ResponseWriter, r *http.Request) (ledger.LoanPatch, error) {
	var fields struct {
		Creditor       jsontext.Value `json:"creditor"`
		OriginalAmount jsontext.Value `json:"originalAmount"`
		AnnualRate     jsontext.Value `json:"annualRate"`
		TermMonths     jsontext.Value `json:"termMonths"`
		Installment    jsontext.Value `json:"installment"`
		PaymentDay     jsontext.Value `json:"paymentDay"`
		StartDate      jsontext.Value `json:"startDate"`
	}
	var patch ledger.LoanPatch
	if err := httpx.DecodeStrictNullableJSON(w, r, &fields); err != nil {
		return patch, accountJSONError(err)
	}
	if err := decodeChange(fields.Creditor, "creditor", false, &patch.Creditor); err != nil {
		return patch, err
	}
	if err := decodeChange(fields.OriginalAmount, "originalAmount", false, &patch.OriginalAmount); err != nil {
		return patch, err
	}
	patch.AnnualRate.Set = len(fields.AnnualRate) != 0
	if err := decodeChange(fields.AnnualRate, "annualRate", true, &patch.AnnualRate.Value); err != nil {
		return patch, err
	}
	patch.TermMonths.Set = len(fields.TermMonths) != 0
	if err := decodeChange(fields.TermMonths, "termMonths", true, &patch.TermMonths.Value); err != nil {
		return patch, err
	}
	patch.Installment.Set = len(fields.Installment) != 0
	if err := decodeChange(fields.Installment, "installment", true, &patch.Installment.Value); err != nil {
		return patch, err
	}
	patch.PaymentDay.Set = len(fields.PaymentDay) != 0
	if err := decodeChange(fields.PaymentDay, "paymentDay", true, &patch.PaymentDay.Value); err != nil {
		return patch, err
	}
	patch.StartDate.Set = len(fields.StartDate) != 0
	if err := decodeChange(fields.StartDate, "startDate", true, &patch.StartDate.Value); err != nil {
		return patch, err
	}
	if patch.Creditor == nil && patch.OriginalAmount == nil && !patch.AnnualRate.Set &&
		!patch.TermMonths.Set && !patch.Installment.Set && !patch.PaymentDay.Set && !patch.StartDate.Set {
		return patch, ledger.ValidationError("body")
	}
	return patch, nil
}
