package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/ledger"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	spaceshttp "github.com/oscar503sv/amuniva/backend/internal/spaces/httpapi"
)

type accountService interface {
	List(context.Context, spaces.AuthorizedSpace) ([]ledger.Account, error)
	Get(context.Context, spaces.AuthorizedSpace, pgtype.UUID) (ledger.Account, error)
	Create(context.Context, spaces.AuthorizedSpace, string, ledger.CreateAccount) (ledger.Account, error)
}

const accountsPath = "/api/v1/spaces/{spaceId}/accounts"

func Register(mux *http.ServeMux, service accountService, authorizer spaceshttp.Authorizer, sessions identityhttp.SessionValidator, logger *slog.Logger, origin string) {
	wrap := func(handler http.Handler, write bool) http.Handler {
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
		accounts, err := service.List(r.Context(), space)
		if err != nil {
			writeError(r.Context(), logger, w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Accounts []ledger.Account `json:"accounts"`
		}{Accounts: accounts})
	}), false))

	mux.Handle("GET "+accountsPath+"/{accountId}", wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		space, _ := spaceshttp.AuthorizedSpaceFromContext(r.Context())
		raw := r.PathValue("accountId")
		var id pgtype.UUID
		if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
			writeError(r.Context(), logger, w, ledger.ErrAccountNotFound)
			return
		}
		account, err := service.Get(r.Context(), space, id)
		if err != nil {
			writeError(r.Context(), logger, w, err)
			return
		}
		writeJSON(w, http.StatusOK, account)
	}), false))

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
	}), true))
}

func decodeCreate(w http.ResponseWriter, r *http.Request) (ledger.CreateAccount, error) {
	var input ledger.CreateAccount
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		return input, ledger.ValidationError("contentType")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<10))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return input, err
		}
		return input, ledger.ValidationError("body")
	}
	if err := jsonv2.Unmarshal(data, &input, jsonv2.RejectUnknownMembers(true)); err != nil {
		return input, ledger.ValidationError("body")
	}
	// Optional request fields may be omitted. Null is not a request value.
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	for decoder.PeekKind() != 0 {
		token, err := decoder.ReadToken()
		if err != nil || token.Kind() == 'n' {
			return input, ledger.ValidationError("body")
		}
	}
	return input, nil
}

func writeError(ctx context.Context, logger *slog.Logger, w http.ResponseWriter, err error) {
	var invalid ledger.ValidationError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, ledger.ErrAccountNotFound):
		httpx.WriteError(w, http.StatusNotFound, "NOT_FOUND", "Recurso no encontrado.", nil)
	case errors.Is(err, ledger.ErrIdempotencyConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, ledger.ErrInsufficientCash):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "INSUFFICIENT_CASH", "Saldo de efectivo insuficiente.", nil)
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
