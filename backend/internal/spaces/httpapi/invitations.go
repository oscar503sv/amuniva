package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	identityhttp "github.com/oscar503sv/amuniva/backend/internal/identity/httpapi"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/httpx"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type invitationCreateBody struct {
	Email string `json:"email"`
}

type invitationTokenBody struct {
	Token string `json:"token"`
}

func RegisterInvitations(mux httpx.Router, service *spaces.Households, authorizer Authorizer,
	sessions identityhttp.SessionValidator, logger *slog.Logger, origin string, limits *identityhttp.UserRateLimiters,
) {
	h := householdHandlers{service: service, logger: logger}
	general := limits.Guard(identityhttp.UserRateLimitGroupGeneral, identityhttp.UserMutationLimit, logger)
	strict := limits.Guard(identityhttp.UserRateLimitGroupReminders, identityhttp.UserReminderLimit, logger)
	wrap := func(fn householdHandler, guard func(http.Handler) http.Handler, sameOrigin, scoped, admin bool) http.Handler {
		var handler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if scoped {
				space, _ := AuthorizedSpaceFromContext(r.Context())
				if space.Kind() != spaces.KindHousehold {
					writeNotFound(w)
					return
				}
				if admin && space.Role() != spaces.RoleAdmin {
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
		if guard != nil {
			handler = guard(handler)
		}
		if sameOrigin {
			handler = httpx.RequireSameOrigin(origin, handler)
		}
		if scoped {
			handler = RequireSpace(authorizer, logger)(handler)
		}
		return identityhttp.RequireSession(sessions, logger, handler)
	}

	const root = "/api/v1/spaces/{spaceId}/invitations"
	mux.Handle("POST "+root, wrap(h.invite, general, true, true, true))
	mux.Handle("GET "+root, wrap(h.listInvitations, nil, false, true, true))
	mux.Handle("POST "+root+"/{invitationId}/resend", wrap(h.resendInvitation, general, true, true, true))
	mux.Handle("DELETE "+root+"/{invitationId}", wrap(h.revokeInvitation, general, true, true, true))

	mux.Handle("GET /api/v1/household-invitations", wrap(h.listMyInvitations, nil, false, false, false))
	mux.Handle("POST /api/v1/household-invitations/preview", wrap(h.previewInvitation, strict, true, false, false))
	mux.Handle("POST /api/v1/household-invitations/accept", wrap(h.acceptInvitationToken, strict, true, false, false))
	mux.Handle("POST /api/v1/household-invitations/decline", wrap(h.declineInvitationToken, strict, true, false, false))
	mux.Handle("POST /api/v1/household-invitations/{invitationId}/accept", wrap(h.acceptInvitationID, general, true, false, false))
	mux.Handle("POST /api/v1/household-invitations/{invitationId}/decline", wrap(h.declineInvitationID, general, true, false, false))
}

func (h householdHandlers) invite(w http.ResponseWriter, r *http.Request) error {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !idempotency.ValidKey(keys[0]) {
		return spaces.InvalidHouseholdField("Idempotency-Key")
	}
	var input invitationCreateBody
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	space, _ := AuthorizedSpaceFromContext(r.Context())
	invitation, err := h.service.Invite(r.Context(), space, keys[0], input.Email)
	if err != nil {
		return err
	}
	writeJSONStatus(w, http.StatusCreated, invitation)
	return nil
}

func (h householdHandlers) listInvitations(w http.ResponseWriter, r *http.Request) error {
	space, _ := AuthorizedSpaceFromContext(r.Context())
	invitations, err := h.service.ListInvitations(r.Context(), space)
	if err != nil {
		return err
	}
	writeJSON(w, invitations)
	return nil
}

func invitationID(r *http.Request) (pgtype.UUID, error) {
	raw := r.PathValue("invitationId")
	var id pgtype.UUID
	if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
		return pgtype.UUID{}, spaces.ErrSpaceNotFound
	}
	return id, nil
}

func (h householdHandlers) resendInvitation(w http.ResponseWriter, r *http.Request) error {
	id, err := invitationID(r)
	if err != nil {
		return err
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		return err
	}
	space, _ := AuthorizedSpaceFromContext(r.Context())
	invitation, err := h.service.ResendInvitation(r.Context(), space, id)
	if err != nil {
		return err
	}
	writeJSONStatus(w, http.StatusCreated, invitation)
	return nil
}

func (h householdHandlers) revokeInvitation(w http.ResponseWriter, r *http.Request) error {
	id, err := invitationID(r)
	if err != nil {
		return err
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		return err
	}
	space, _ := AuthorizedSpaceFromContext(r.Context())
	if err := h.service.RevokeInvitation(r.Context(), space, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h householdHandlers) listMyInvitations(w http.ResponseWriter, r *http.Request) error {
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	invitations, err := h.service.ListMyInvitations(r.Context(), principal)
	if err != nil {
		return err
	}
	writeJSON(w, invitations)
	return nil
}

func (h householdHandlers) previewInvitation(w http.ResponseWriter, r *http.Request) error {
	var input invitationTokenBody
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	preview, err := h.service.PreviewInvitation(r.Context(), principal, input.Token)
	if err != nil {
		return err
	}
	writeJSON(w, preview)
	return nil
}

func (h householdHandlers) acceptInvitationToken(w http.ResponseWriter, r *http.Request) error {
	var input invitationTokenBody
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	if err := h.service.AcceptInvitationByToken(r.Context(), principal, input.Token); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h householdHandlers) declineInvitationToken(w http.ResponseWriter, r *http.Request) error {
	var input invitationTokenBody
	if err := httpx.DecodeStrictJSON(w, r, &input, false); err != nil {
		return err
	}
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	if err := h.service.DeclineInvitationByToken(r.Context(), principal, input.Token); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h householdHandlers) acceptInvitationID(w http.ResponseWriter, r *http.Request) error {
	id, err := invitationID(r)
	if err != nil {
		return err
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		return err
	}
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	if err := h.service.AcceptInvitationByID(r.Context(), principal, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h householdHandlers) declineInvitationID(w http.ResponseWriter, r *http.Request) error {
	id, err := invitationID(r)
	if err != nil {
		return err
	}
	if err := httpx.DecodeStrictJSON(w, r, &struct{}{}, true); err != nil {
		return err
	}
	principal, _ := identityhttp.PrincipalFromContext(r.Context())
	if err := h.service.DeclineInvitationByID(r.Context(), principal, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
