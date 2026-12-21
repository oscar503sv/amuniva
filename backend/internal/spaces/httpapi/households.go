package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type householdHandlers struct {
	service *spaces.Households
	logger  *slog.Logger
}

type householdHandler func(http.ResponseWriter, *http.Request) error

func RegisterHouseholds(mux httpx.Router, service *spaces.Households, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	h := householdHandlers{service: service, logger: logger}
	guard := limits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	wrap := func(fn householdHandler, write, scoped bool) http.Handler {
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if scoped {
				space, _ := AuthorizedSpaceFromContext(r.Context())
				switch {
				case space.Kind() != spaces.KindHousehold:
					writeNotFound(w)
					return
				case write && space.Role() != spaces.RoleAdmin:
					h.writeError(w, r, spaces.ErrHouseholdForbidden)
					return
				}
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := fn(w, r.WithContext(ctx)); err != nil {
				h.writeError(w, r, err)
			}
		})
		if write {
			handler = httpx.RequireSameOrigin(origin, guard(handler))
		}
		if scoped {
			handler = RequireSpace(authorizer, logger)(handler)
		}
		return identityhttp.RequireSession(sessions, logger, handler)
	}
	const root = "/api/v1/spaces/{spaceId}"
	mux.Handle("POST /api/v1/households", wrap(h.create, true, false))
	mux.Handle("PATCH "+root, wrap(h.rename, true, true))
	mux.Handle("GET "+root+"/members", wrap(h.members, false, true))
	mux.Handle("PATCH "+root+"/members/{memberId}", wrap(h.changeRole, true, true))
	mux.Handle("DELETE "+root+"/members/{memberId}", wrap(h.remove, true, true))
	leave := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		space, _ := AuthorizedSpaceFromContext(r.Context())
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := service.Leave(ctx, space); err != nil {
			h.writeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("DELETE "+root+"/membership", identityhttp.RequireSession(sessions, logger,
		RequireSpace(authorizer, logger)(httpx.RequireSameOrigin(origin, guard(leave)))))

}

type householdNameBody struct {
	Name string `json:"name"`
}

func (h householdHandlers) create(w http.ResponseWriter, r *http.Request) error {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return spaces.InvalidHouseholdField("Idempotency-Key")
	}
	var input householdNameBody
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	space, err := h.service.Create(r.Context(), principal, keys[0], input.Name)
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/api/v1/spaces/"+space.ID.String())
	writeJSONStatus(w, http.StatusCreated, responseFor(space))
	return nil
}

func (h householdHandlers) rename(w http.ResponseWriter, r *http.Request) error {
	var input householdNameBody
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	space, _ := AuthorizedSpaceFromContext(r.Context())
	renamed, err := h.service.Rename(r.Context(), space, input.Name)
	if err == nil {
		writeJSON(w, responseFor(renamed))
	}
	return err
}

func (h householdHandlers) members(w http.ResponseWriter, r *http.Request) error {
	space, _ := AuthorizedSpaceFromContext(r.Context())
	members, err := h.service.ListMembers(r.Context(), space)
	if err == nil {
		writeJSON(w, members)
	}
	return err
}

func householdMemberID(r *http.Request) (pgtype.UUID, error) {
	raw := r.PathValue("memberId")
	var id pgtype.UUID
	if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
		return pgtype.UUID{}, spaces.ErrSpaceNotFound
	}
	return id, nil
}

func (h householdHandlers) changeRole(w http.ResponseWriter, r *http.Request) error {
	id, err := householdMemberID(r)
	if err != nil {
		return err
	}
	var input struct {
		Role spaces.Role `json:"role"`
	}
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	space, _ := AuthorizedSpaceFromContext(r.Context())
	if err := h.service.ChangeMemberRole(r.Context(), space, id, input.Role); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h householdHandlers) remove(w http.ResponseWriter, r *http.Request) error {
	id, err := householdMemberID(r)
	if err != nil {
		return err
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		return err
	}
	space, _ := AuthorizedSpaceFromContext(r.Context())
	if err := h.service.RemoveMember(r.Context(), space, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h householdHandlers) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var invalid spaces.InvalidHouseholdField
	var tooLarge *http.MaxBytesError
	var throttled spaces.InvitationThrottled
	var planLimit *spaces.PlanLimit
	switch {
	case errors.As(err, &planLimit):
		httpx.WriteError(w, http.StatusConflict, "PLAN_LIMIT_REACHED", "El espacio alcanzó el límite del plan.", planLimit)
	case errors.Is(err, spaces.ErrSpaceNotFound):
		writeNotFound(w)
	case errors.Is(err, spaces.ErrEmailNotVerified):
		httpx.WriteError(w, http.StatusForbidden, "EMAIL_NOT_VERIFIED", "Verifica tu correo electrónico primero.", nil)
	case errors.Is(err, spaces.ErrHouseholdForbidden):
		httpx.WriteError(w, http.StatusForbidden, "FORBIDDEN", "Operación no permitida.", nil)
	case errors.Is(err, spaces.ErrHouseholdLimit):
		httpx.WriteError(w, http.StatusConflict, "HOUSEHOLD_LIMIT_REACHED", "Ya perteneces a un hogar activo.", nil)
	case errors.Is(err, spaces.ErrHouseholdFull):
		httpx.WriteError(w, http.StatusConflict, "HOUSEHOLD_FULL", "El hogar está completo.", nil)
	case errors.Is(err, spaces.ErrHouseholdMemberExists):
		httpx.WriteError(w, http.StatusConflict, "HOUSEHOLD_MEMBER_EXISTS", "La persona ya es integrante activa del hogar.", nil)
	case errors.Is(err, spaces.ErrInvitationAlreadyPending):
		httpx.WriteError(w, http.StatusConflict, "INVITATION_ALREADY_PENDING", "Ya existe una invitación pendiente para ese correo.", nil)
	case errors.Is(err, spaces.ErrInvitationUnavailable):
		httpx.WriteError(w, 409, "INVITATION_UNAVAILABLE", "El hogar no puede admitir integrantes ahora.", nil)
	case errors.Is(err, spaces.ErrInvitationState):
		httpx.WriteError(w, http.StatusConflict, "INVITATION_STATE_CONFLICT", "La invitación ya no está pendiente.", nil)
	case errors.As(err, &throttled):
		httpx.WriteRateLimit(w, throttled.RetryAfter)
	case errors.Is(err, spaces.ErrLastAdmin):
		httpx.WriteError(w, http.StatusConflict, "LAST_ADMIN", "Nombra a otro administrador antes de salir o retirar al último administrador.", nil)
	case errors.Is(err, spaces.ErrSelfRemoval):
		httpx.WriteError(w, http.StatusConflict, "HOUSEHOLD_SELF_REMOVAL", "No puedes retirarte del hogar desde esta operación.", nil)
	case errors.Is(err, idempotency.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "La clave ya se usó con otra solicitud.", nil)
	case errors.Is(err, spaces.ErrHouseholdTransient), errors.Is(err, idempotency.ErrPurged):
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, http.StatusServiceUnavailable, "TRANSIENT_CONFLICT", "Intenta de nuevo en un momento.", nil)
	case errors.As(err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "El cuerpo supera el límite permitido.", nil)
	case errors.As(err, &invalid):
		invalidHouseholdField(w, string(invalid))
	case errors.Is(err, httpx.ErrJSONContentType):
		invalidHouseholdField(w, "contentType")
	case errors.Is(err, httpx.ErrJSONBody):
		invalidHouseholdField(w, "body")
	default:
		writeInternalError(r.Context(), h.logger, w, "household operation failed")
	}
}

func invalidHouseholdField(w http.ResponseWriter, field string) {
	httpx.WriteError(w, http.StatusBadRequest, "VALIDATION_FAILED", "Solicitud inválida.", map[string][]string{"fields": {field}})
}
