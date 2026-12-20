package httpapi

import (
	"context"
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
	Action         string      `json:"action"`
	CounterpartyID pgtype.UUID `json:"counterpartyId"`
	AccountID      pgtype.UUID `json:"accountId"`
	EffectiveDate  string      `json:"effectiveDate"`
	AmountMinor    string      `json:"amountMinor"`
}

func RegisterHouseholdReimbursements(mux httpx.Router, service *sharedexpenses.Service, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	guard := limits.Guard(identityhttp.UserRateLimitGroupLedger, identityhttp.UserMutationLimit, logger)
	wrap := func(status int) http.Handler {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scope, _ := AuthorizedSpaceFromContext(r.Context())
			if scope.Kind() != spaces.KindHousehold {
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
			reimbursementID, err := service.ExecuteReimbursement(ctx, scope, keys[0], command)
			if err != nil {
				writeSharedExpenseError(w, r, logger, err)
				return
			}
			writeJSONStatus(w, status, struct {
				ID string `json:"id"`
			}{ID: reimbursementID.String()})
		})
		scoped := RequireSpace(authorizer, logger)(httpx.RequireSameOrigin(origin, guard(handler)))
		return identityhttp.RequireSession(sessions, logger, scoped)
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
	mux.Handle("POST "+path, wrap(http.StatusCreated))
	mux.Handle("POST "+path+"/{reimbursementId}/commands", wrap(http.StatusOK))
}
