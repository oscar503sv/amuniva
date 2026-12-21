package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
)

type accountService interface {
	List(context.Context, spaces.AuthorizedSpace, string) ([]ledger.Account, error)
	Get(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (ledger.Account, error)
	Create(context.Context, spaces.AuthorizedSpace, string, ledger.CreateAccount) (ledger.Account, error)
	Update(context.Context, spaces.AuthorizedSpace, pgtype.UUID, ledger.AccountPatch) (ledger.Account, error)
	CorrectOpeningBalance(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, string) (ledger.Account, error)
	SetArchived(context.Context, spaces.AuthorizedSpace, pgtype.UUID, bool) (ledger.Account, error)
	GetLoan(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (ledger.Loan, error)
	UpdateLoan(context.Context, spaces.AuthorizedSpace, pgtype.UUID, ledger.LoanPatch) (ledger.Loan, error)
	LoanSuggestion(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string) (ledger.LoanSuggestion, error)
	LoanSchedule(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (ledger.LoanSchedule, error)
	GetReceivable(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (ledger.Receivable, error)
	UpdateReceivable(context.Context, spaces.AuthorizedSpace, pgtype.UUID, ledger.ReceivablePatch) (ledger.Receivable, error)
}

const accountsPath = "/api/v1/spaces/{spaceId}/accounts"

func Register(mux httpx.Router, service accountService, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, now func() time.Time, limits ...*identityhttp.UserRateLimiters) {
	rateLimits := identityhttp.ResolveUserRateLimiters(limits, now)
	generalGuard := rateLimits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	ledgerGuard := rateLimits.Guard(identityhttp.UserRateLimitGroupLedger, identityhttp.UserMutationLimit, logger)
	wrap := func(handler http.Handler, write bool, guard func(http.Handler) http.Handler) http.Handler {
		if guard != nil && write {
			handler = guard(handler)
		}
		if write {
			handler = httpx.RequireSameOrigin(origin, handler)
		}
		protected := spaceshttp.RequireSpace(authorizer, logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, ok := spaceshttp.AuthorizedSpaceFromContext(r.Context())
			if !ok || !ledger.CanAccessAccounts(space) {
				writeError(r.Context(), logger, w, ledger.ErrAccountNotFound)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			handler.ServeHTTP(w, r.WithContext(ctx))
		}))
		return identityhttp.RequireSession(sessions, logger, protected)
	}

	mux.Handle("GET "+accountsPath, wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		space, _ := spaceshttp.AuthorizedSpaceFromContext(r.Context())
		query, err := url.ParseQuery(r.URL.RawQuery)
		status := "ACTIVE"
		if values, present := query["status"]; present {
			if len(values) != 1 || values[0] == "" {
				writeError(r.Context(), logger, w, ledger.ValidationError("status"))
				return
			}
			status = values[0]
		}
		if err != nil {
			writeError(r.Context(), logger, w, ledger.ValidationError("status"))
			return
		}
		accounts, err := service.List(r.Context(), space, status)
		if err != nil {
			writeError(r.Context(), logger, w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Accounts []ledger.Account `json:"accounts"`
		}{Accounts: accounts})
	}), false, nil))

	accountHandler := func(operation func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace, pgtype.UUID) (ledger.Account, error)) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, _ := spaceshttp.AuthorizedSpaceFromContext(r.Context())
			raw := r.PathValue("accountId")
			var id pgtype.UUID
			if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
				writeError(r.Context(), logger, w, ledger.ErrAccountNotFound)
				return
			}
			account, err := operation(w, r, space, id)
			if err != nil {
				writeError(r.Context(), logger, w, err)
				return
			}
			writeJSON(w, http.StatusOK, account)
		})
	}
	accountPath := accountsPath + "/{accountId}"
	mux.Handle("GET "+accountPath, wrap(accountHandler(func(_ http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (ledger.Account, error) {
		return service.Get(r.Context(), space, id)
	}), false, nil))
	mux.Handle("PATCH "+accountPath, wrap(accountHandler(func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (ledger.Account, error) {
		patch, err := decodePatch(w, r)
		if err != nil {
			return ledger.Account{}, err
		}
		return service.Update(r.Context(), space, id, patch)
	}), true, generalGuard))
	statusHandler := func(archived bool) http.Handler {
		return accountHandler(func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (ledger.Account, error) {
			if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
				return ledger.Account{}, accountJSONError(err)
			}
			return service.SetArchived(r.Context(), space, id, archived)
		})
	}
	mux.Handle("POST "+accountPath+"/opening-balance-correction", wrap(accountHandler(func(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, id pgtype.UUID) (ledger.Account, error) {
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !ledger.ValidIdempotencyKey(keys[0]) {
			return ledger.Account{}, ledger.ValidationError("Idempotency-Key")
		}
		var input struct {
			OpeningBalance string `json:"openingBalance"`
		}
		if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
			return ledger.Account{}, accountJSONError(err)
		}
		return service.CorrectOpeningBalance(r.Context(), space, id, keys[0], input.OpeningBalance)
	}), true, ledgerGuard))
	mux.Handle("POST "+accountPath+"/archive", wrap(statusHandler(true), true, generalGuard))
	mux.Handle("POST "+accountPath+"/reactivate", wrap(statusHandler(false), true, generalGuard))
	registerLoanRoutes(mux, service, wrap, accountPath, ledgerGuard, logger)
	registerReceivableRoutes(mux, service, wrap, accountPath, ledgerGuard, logger)

	mux.Handle("POST "+accountsPath, wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !ledger.ValidIdempotencyKey(keys[0]) {
			writeError(r.Context(), logger, w, ledger.ValidationError("Idempotency-Key"))
			return
		}
		input, err := decodeCreate(w, r)
		if err != nil {
			writeError(r.Context(), logger, w, err)
			return
		}
		space, _ := spaceshttp.AuthorizedSpaceFromContext(r.Context())
		account, err := service.Create(r.Context(), space, keys[0], input)
		if err != nil {
			writeError(r.Context(), logger, w, err)
			return
		}
		w.Header().Set("Location", "/api/v1/spaces/"+space.SpaceID().String()+"/accounts/"+account.ID)
		writeJSON(w, http.StatusCreated, account)
	}), true, ledgerGuard))
}

func decodeCreate(w http.ResponseWriter, r *http.Request) (ledger.CreateAccount, error) {
	var input ledger.CreateAccount
	err := httpx.DecodeStrictJSON(w, r, &input, false)
	return input, accountJSONError(err)
}

func accountJSONError(err error) error {
	switch {
	case errors.Is(err, httpx.ErrJSONContentType):
		return ledger.ValidationError("contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		return ledger.ValidationError("body")
	default:
		return err
	}
}

func writeError(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, err error) {
	var invalid ledger.ValidationError
	var tooLarge *http.MaxBytesError
	var planLimit *spaces.PlanLimit
	switch {
	case errors.As(err, &planLimit):
		httpx.WriteError(w, http.StatusConflict, "PLAN_LIMIT_REACHED", "El espacio alcanzó el límite del plan.", planLimit)
	case errors.Is(err, ledger.ErrAccountHasEarmarks):
		httpx.WriteError(w, http.StatusConflict, "ACCOUNT_HAS_EARMARKS", "Libera los apartados antes de archivar la cuenta.", nil)
	case errors.Is(err, ledger.ErrAccountNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, ledger.ErrOpeningBalanceNotEditable):
		httpx.WriteError(w, http.StatusConflict, "OPENING_BALANCE_NOT_EDITABLE", "El saldo inicial no admite esta corrección.", nil)
	case errors.Is(err, ledger.ErrIdempotencyConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, ledger.ErrTransientConflict):
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, http.StatusServiceUnavailable, "TRANSIENT_CONFLICT", "Intenta de nuevo en un momento.", nil)
	case errors.Is(err, ledger.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
	case errors.Is(err, ledger.ErrReceivableOverpayment):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "RECEIVABLE_OVERPAYMENT", "La operación supera el saldo pendiente de la cuenta por cobrar.", nil)
	case errors.As(err, &invalid):
		httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.", map[string][]string{"fields": {string(invalid)}})
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	default:
		logger.ErrorContext(ctx, "financial resource operation failed")
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
