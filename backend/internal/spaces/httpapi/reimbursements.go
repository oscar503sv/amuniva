package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type reimbursementInput struct {
	Reason         json.RawMessage `json:"reason"`
	Action         string          `json:"action"`
	CounterpartyID pgtype.UUID     `json:"counterpartyId"`
	AccountID      pgtype.UUID     `json:"accountId"`
	EffectiveDate  string          `json:"effectiveDate"`
	AmountMinor    string          `json:"amountMinor"`
}

func RegisterHouseholdReimbursements(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	guard := limits.Guard(identityhttp.UserRateLimitGroupLedger, identityhttp.UserMutationLimit, logger)
	wrap := func(status int, personal bool) http.Handler {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scope, _ := AuthorizedSpaceFromContext(r.Context())
			if !personal && scope.Kind() != spaces.KindHousehold {
				writeNotFound(w)
				return
			}
			keys := r.Header.Values("Idempotency-Key")
			if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
				invalidHouseholdField(w, "Idempotency-Key")
				return
			}
			var id pgtype.UUID
			if raw := r.PathValue("reimbursementId"); status == http.StatusOK {
				if id.Scan(raw) != nil || id.String() != raw {
					writeNotFound(w)
					return
				}
			}
			var input reimbursementInput
			if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}
			command := sharedexpenses.ReimbursementCommand{
				Action: input.Action, ID: id, CounterpartyID: input.CounterpartyID, AccountID: input.AccountID, Date: input.EffectiveDate,
			}
			if len(input.Reason) != 0 &&
				(input.Action != "DISPUTE" || json.Unmarshal(input.Reason, &command.Reason) != nil || command.Reason == "") {
				invalidHouseholdField(w, "reason")
				return
			}
			if status == http.StatusCreated {
				if input.Action != "" {
					invalidHouseholdField(w, "action")
					return
				}
				amount, err := money.Parse(input.AmountMinor, 0)
				if err != nil || amount <= 0 {
					invalidHouseholdField(w, "amountMinor")
					return
				}
				command.Action = "REGISTER"
				command.AmountMinor = amount
			} else if input.AmountMinor != "" || input.Action == "REGISTER" {
				invalidHouseholdField(w, "body")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			var reimbursementID pgtype.UUID
			var err error
			if personal {
				var householdID pgtype.UUID
				raw := r.PathValue("householdId")
				if householdID.Scan(raw) != nil || !householdID.Valid || householdID.String() != raw {
					writeNotFound(w)
					return
				}
				principal, _ := identityhttp.PrincipalFromContext(r.Context())
				reimbursementID, err = service.ExecutePersonalReimbursement(ctx, principal, householdID, keys[0], command)
			} else {
				reimbursementID, err = service.ExecuteReimbursement(ctx, scope, keys[0], command)
			}
			if err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}
			writeJSONStatus(w, status, struct {
				ID string `json:"id"`
			}{ID: reimbursementID.String()})
		})
		guarded := httpx.RequireSameOrigin(origin, guard(handler))
		if !personal {
			guarded = RequireSpace(authorizer, logger)(guarded)
		}
		return identityhttp.RequireSession(sessions, logger, guarded)
	}
	const path = "/api/v1/spaces/{spaceId}/reimbursements"
	read := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, _ := AuthorizedSpaceFromContext(r.Context())
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		payments, err := service.Reimbursements(ctx, scope)
		if err != nil {
			writeSharedExpenseError(w, r, logger, err)
			return
		}
		writeJSONStatus(w, http.StatusOK, payments)
	})
	mux.Handle("GET "+path, identityhttp.RequireSession(sessions, logger, RequireSpace(authorizer, logger)(read)))
	mux.Handle("POST "+path, wrap(http.StatusCreated, false))
	mux.Handle("POST "+path+"/{reimbursementId}/commands", wrap(http.StatusOK, false))
	const personalPath = "/api/v1/me/household-balances"
	mux.Handle("GET "+personalPath, identityhttp.RequireSession(sessions, logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		principal, _ := identityhttp.PrincipalFromContext(r.Context())
		data, err := service.PersonalHouseholdBalances(ctx, principal)
		if err != nil {
			writeSharedExpenseError(w, r, logger, err)
			return
		}
		writeJSON(w, data)
	})))
	mux.Handle("POST "+personalPath+"/{householdId}/reimbursements", wrap(http.StatusCreated, true))
	mux.Handle("POST "+personalPath+"/{householdId}/reimbursements/{reimbursementId}/commands", wrap(http.StatusOK, true))
}
