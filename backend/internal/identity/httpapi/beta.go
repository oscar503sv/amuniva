package httpapi

import (
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func registerBeta(bind func(string, platform.Permission, consoleAction), admin *platform.Service) {
	const path = "/console/api/v1/beta-invitations"
	bind("GET "+path, platform.ManageBeta, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		q := r.URL.Query()
		return admin.ListBeta(r.Context(), a, q.Get("cursor"), q.Get("status"))
	})
	for suffix, action := range map[string]platform.BetaAction{"": platform.Invite, "/{invitationId}/resend": platform.ResendBeta, "/{invitationId}/cancel": platform.CancelBeta} {
		bind("POST "+path+suffix, platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
			id := r.PathValue("invitationId")
			if err := admin.CheckBetaWrite(r.Context(), a, id, action); err != nil {
				return nil, err
			}
			var address, locale string
			if action == platform.Invite && !consoleFields(w, r, map[string]*string{"email": &address, "locale": &locale}) {
				return nil, errResponseWritten
			}
			return nil, admin.ChangeBeta(r.Context(), a, action, id, address, locale)
		})
	}
}
