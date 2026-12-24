package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type movementService interface {
	AdjustBalance(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, transactions.BalanceAdjustment) (transactions.Movement, error)
	RecordLoanPayment(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, transactions.LoanPaymentInput) (transactions.Movement, error)
	RecordLoanDisbursement(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, transactions.LoanDisbursementInput) (transactions.Movement, error)
	RecordReceivableCollection(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, transactions.ReceivableCollectionInput) (transactions.Movement, error)
	RecordReceivableLending(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, transactions.ReceivableLendingInput) (transactions.Movement, error)
	List(context.Context, spaces.AuthorizedSpace, transactions.ListFilter, pgtype.UUID, int32) ([]transactions.Movement, error)
	Get(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (transactions.Movement, error)
	Create(context.Context, spaces.AuthorizedSpace, string, transactions.CreateMovement) (transactions.Movement, error)
	CreateInstallmentPurchase(context.Context, spaces.AuthorizedSpace, pgtype.UUID, string, transactions.CreateInstallmentPurchase) (transactions.Movement, error)
	ListInstallmentPurchases(context.Context, spaces.AuthorizedSpace, pgtype.UUID, int32, string) (transactions.InstallmentPurchaseList, error)
	Update(context.Context, spaces.AuthorizedSpace, pgtype.UUID, transactions.MovementPatch) (transactions.Movement, error)
	Reverse(context.Context, spaces.AuthorizedSpace, string, pgtype.UUID) (transactions.Movement, error)
}

const movementsPath = "/api/v1/spaces/{spaceId}/transactions"

func RegisterMovements(mux httpx.Router, service movementService, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, now func() time.Time, limits ...*identityhttp.UserRateLimiters) {
	handlers := movementHandlers{service: service, logger: logger}
	rateLimits := identityhttp.ResolveUserRateLimiters(limits, now)
	generalGuard := rateLimits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	ledgerGuard := rateLimits.Guard(identityhttp.UserRateLimitGroupLedger, identityhttp.UserMutationLimit, logger)
	wrap := func(fn func(http.ResponseWriter, *http.Request, spaces.AuthorizedSpace), write bool, guard func(http.Handler) http.Handler) http.Handler {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			space, ok := spaceshttp.AuthorizedSpaceFromContext(r.Context())
			if !ok || !space.IsPersonalOwner() {
				handlers.writeError(w, r, spaces.ErrSpaceNotFound)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			fn(w, r.WithContext(ctx), space)
		})
		var guarded http.Handler = handler
		if guard != nil && write {
			guarded = guard(guarded)
		}
		if write {
			guarded = httpx.RequireSameOrigin(origin, guarded)
		}
		guarded = spaceshttp.RequireSpace(authorizer, logger)(guarded)
		return identityhttp.RequireSession(sessions, logger, guarded)
	}
	mux.Handle("GET "+movementsPath, wrap(handlers.list, false, nil))
	mux.Handle("GET "+movementsPath+"/{transactionId}", wrap(handlers.get, false, nil))
	mux.Handle("PATCH "+movementsPath+"/{transactionId}", wrap(handlers.patch, true, generalGuard))
	mux.Handle("POST "+movementsPath, wrap(handlers.create, true, ledgerGuard))
	mux.Handle("POST "+movementsPath+"/{transactionId}/reversal", wrap(handlers.reverse, true, ledgerGuard))
	mux.Handle("GET "+installmentPurchasesPath, wrap(handlers.listInstallmentPurchases, false, nil))
	mux.Handle("POST "+installmentPurchasesPath, wrap(handlers.createInstallmentPurchase, true, ledgerGuard))
	mux.Handle("POST /api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment", wrap(handlers.adjustBalance, true, ledgerGuard))
	mux.Handle("POST /api/v1/spaces/{spaceId}/accounts/{accountId}/loan/payments", wrap(handlers.loanPayment, true, ledgerGuard))
	mux.Handle("POST /api/v1/spaces/{spaceId}/accounts/{accountId}/loan/disbursements", wrap(handlers.loanDisbursement, true, ledgerGuard))
	mux.Handle("POST /api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/collections", wrap(handlers.receivableCollection, true, ledgerGuard))
	mux.Handle("POST /api/v1/spaces/{spaceId}/accounts/{accountId}/receivable/lendings", wrap(handlers.receivableLending, true, ledgerGuard))
}

type movementHandlers struct {
	service movementService
	logger  *slog.Logger
}

func (h movementHandlers) list(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	page, err := movementPage(r.URL.RawQuery)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	rows, err := h.service.List(r.Context(), space, page.filter, page.cursor, page.limit+1)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var next *string
	if len(rows) > int(page.limit) {
		rows = rows[:page.limit]
		value := encodeCursor(transactions.ParseID(rows[len(rows)-1].ID), page.fingerprint)
		next = &value
	}
	writeMovementJSON(w, http.StatusOK, struct {
		Transactions []transactions.Movement `json:"transactions"`
		NextCursor   *string                 `json:"nextCursor"`
	}{Transactions: rows, NextCursor: next})
}

type movementPageQuery struct {
	limit       int32
	filter      transactions.ListFilter
	cursor      pgtype.UUID
	fingerprint [16]byte
}

func movementPage(rawQuery string) (movementPageQuery, error) {
	var page movementPageQuery
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return page, transactions.ValidationError("query")
	}
	fields := make([]string, 0, len(query))
	for field := range query {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		switch field {
		case "limit", "cursor", "accountId", "categoryId", "type", "from", "to":
			if len(query[field]) != 1 {
				return page, transactions.ValidationError(field)
			}
		default:
			return page, transactions.ValidationError("query")
		}
	}
	page.limit = 50
	if values, ok := query["limit"]; ok {
		value, err := strconv.ParseUint(values[0], 10, 8)
		if err != nil || value < 1 || value > 100 {
			return page, transactions.ValidationError("limit")
		}
		page.limit = int32(value)
	}
	if values, ok := query["accountId"]; ok {
		page.filter.AccountID = transactions.ParseID(values[0])
		if !page.filter.AccountID.Valid {
			return page, transactions.ValidationError("accountId")
		}
	}
	if values, ok := query["categoryId"]; ok {
		page.filter.CategoryID = transactions.ParseID(values[0])
		if !page.filter.CategoryID.Valid {
			return page, transactions.ValidationError("categoryId")
		}
	}
	if values, ok := query["type"]; ok {
		types, valid := movementTypes(values[0])
		if !valid {
			return page, transactions.ValidationError("type")
		}
		page.filter.Types = types
	}
	for _, field := range []struct {
		name  string
		value *pgtype.Date
	}{{"from", &page.filter.From}, {"to", &page.filter.To}} {
		if values, ok := query[field.name]; ok {
			date, valid := transactions.ParseFilterDate(values[0])
			if !valid {
				return page, transactions.ValidationError(field.name)
			}
			*field.value = date
		}
	}
	if page.filter.From.Valid && page.filter.To.Valid && page.filter.From.Time.After(page.filter.To.Time) {
		return page, transactions.ValidationError("from")
	}
	page.fingerprint = filterFingerprint(page.filter)
	if values, ok := query["cursor"]; ok {
		cursor, valid := decodeCursor(values[0])
		if !valid {
			return page, transactions.ValidationError("cursor")
		}
		// Version 1 cursors predate filters and are only valid for the
		// unfiltered history; version 2 must match the current filters.
		if cursor.version == legacyCursorVersion {
			if !page.filter.Empty() {
				return page, transactions.ValidationError("cursor")
			}
		} else if cursor.fingerprint != page.fingerprint {
			return page, transactions.ValidationError("cursor")
		}
		page.cursor = cursor.id
	}
	return page, nil
}

func movementTypes(raw string) ([]string, bool) {
	if raw == "" {
		return nil, false
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	types := make([]string, 0, len(parts))
	for _, kind := range parts {
		if !transactions.ValidListType(kind) {
			return nil, false
		}
		if _, duplicate := seen[kind]; duplicate {
			return nil, false
		}
		seen[kind] = struct{}{}
		types = append(types, kind)
	}
	sort.Strings(types)
	return types, true
}

func (h movementHandlers) get(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("transactionId"))
	item, err := h.service.Get(r.Context(), space, id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeMovementJSON(w, http.StatusOK, item)
}

func (h movementHandlers) create(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.CreateMovement
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.Create(r.Context(), space, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) adjustBalance(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("accountId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.BalanceAdjustment
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.AdjustBalance(r.Context(), space, id, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) loanPayment(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("accountId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.LoanPaymentInput
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.RecordLoanPayment(r.Context(), space, id, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) loanDisbursement(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("accountId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.LoanDisbursementInput
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.RecordLoanDisbursement(r.Context(), space, id, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) receivableCollection(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("accountId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.ReceivableCollectionInput
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.RecordReceivableCollection(r.Context(), space, id, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) receivableLending(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("accountId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var input transactions.ReceivableLendingInput
	if err := httpx.DecodeStrictNullableJSON(w, r, &input); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.RecordReceivableLending(r.Context(), space, id, key, input)
	h.created(w, r, space, item, err)
}

func (h movementHandlers) reverse(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace) {
	id := transactions.ParseID(r.PathValue("transactionId"))
	if !id.Valid {
		h.writeError(w, r, spaces.ErrSpaceNotFound)
		return
	}
	key, err := movementKey(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		h.writeError(w, r, err)
		return
	}
	item, err := h.service.Reverse(r.Context(), space, key, id)
	h.created(w, r, space, item, err)
}

func movementKey(r *http.Request) (string, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return "", transactions.ValidationError("Idempotency-Key")
	}
	return keys[0], nil
}

func (h movementHandlers) created(w http.ResponseWriter, r *http.Request, space spaces.AuthorizedSpace, item transactions.Movement, err error) {
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/v1/spaces/"+space.SpaceID().String()+"/transactions/"+item.ID)
	writeMovementJSON(w, http.StatusCreated, item)
}

func writeMovementJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (h movementHandlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid transactions.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, spaces.ErrSpaceNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, transactions.ErrTransientAdjustmentConflict), errors.Is(err, posting.ErrTransientConflict):
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, http.StatusServiceUnavailable, "TRANSIENT_CONFLICT", "Intenta de nuevo en un momento.", nil)
	case errors.Is(err, transactions.ErrAdjustmentAccountArchived), errors.Is(err, transactions.ErrGoalUseAccountArchived):
		httpx.WriteError(w, http.StatusConflict, "ACCOUNT_ARCHIVED", "Reactiva la cuenta para continuar.", nil)
	case errors.Is(err, transactions.ErrGoalUseGoalArchived):
		httpx.WriteError(w, http.StatusConflict, "GOAL_STATE_CONFLICT", "Reactiva la meta para volver a apartar el dinero.", nil)
	case errors.Is(err, transactions.ErrGoalUseInsufficientAvailable):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_AVAILABLE", "Saldo disponible insuficiente para volver a apartar el dinero.", nil)
	case errors.Is(err, transactions.ErrBalanceUnchanged):
		httpx.WriteError(w, http.StatusConflict, "BALANCE_UNCHANGED", "El saldo ya coincide.", nil)
	case errors.Is(err, transactions.ErrBalanceAdjustmentUnavailable):
		httpx.WriteError(w, http.StatusConflict, "BALANCE_ADJUSTMENT_UNAVAILABLE", "La cuenta aún no tiene movimientos.", nil)
	case errors.Is(err, transactions.ErrEventArchived):
		httpx.WriteError(w, http.StatusConflict, "EVENT_BUDGET_ARCHIVED", "Reactiva el evento antes de asignar gastos.", nil)
	case errors.Is(err, transactions.ErrAlreadyReversed):
		httpx.WriteError(w, http.StatusConflict, "ALREADY_REVERSED", "El movimiento ya fue revertido.", nil)
	case errors.Is(err, transactions.ErrSharedExpenseReversal):
		httpx.WriteError(w, http.StatusConflict, "SHARED_EXPENSE_REVERSAL_REQUIRED", "Anula el gasto desde el hogar para revertir este movimiento.", nil)
	case errors.Is(err, transactions.ErrNotReversible):
		httpx.WriteError(w, http.StatusConflict, "NOT_REVERSIBLE", "El movimiento no admite reversión.", nil)
	case errors.Is(err, transactions.ErrNotEditable):
		httpx.WriteError(w, http.StatusConflict, "MOVEMENT_NOT_EDITABLE", "El movimiento no admite edición.", nil)
	case errors.Is(err, transactions.ErrReceivableOverpayment):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "RECEIVABLE_OVERPAYMENT", "La operación supera el saldo pendiente de la cuenta por cobrar.", nil)
	case errors.Is(err, posting.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	case errors.As(err, &invalid):
		invalidMovement(w, string(invalid))
	case errors.Is(err, httpx.ErrJSONContentType):
		invalidMovement(w, "contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		invalidMovement(w, "body")
	default:
		h.logger.ErrorContext(r.Context(), "financial transaction operation failed")
		httpx.WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "Error interno.", nil)
	}
}

func invalidMovement(w http.ResponseWriter, field string) {
	httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.", map[string][]string{"fields": {field}})
}
