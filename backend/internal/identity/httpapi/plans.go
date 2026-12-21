package httpapi

import (
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func registerPlans(bind func(string, platform.Permission, consoleAction), admin *platform.Service) {
	for path, action := range map[string]platform.PlanAction{
		"users/{userId}/grant-plus":            platform.GrantUser,
		"users/{userId}/revoke-plus":           platform.RevokeUser,
		"households/{householdId}/grant-plus":  platform.GrantHome,
		"households/{householdId}/revoke-plus": platform.RevokeHome,
	} {
		bind("POST /console/api/v1/"+path, platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
			target := r.PathValue("userId")
			if target == "" {
				target = r.PathValue("householdId")
			}
			if err := admin.CheckPlanWrite(r.Context(), a, target, action); err != nil {
				return nil, err
			}
			var input platform.PlanChange
			decoder := readJSONBody(w, r)
			if decoder == nil {
				return nil, errResponseWritten
			}
			fields := map[string]*string{"reason": &input.Reason}
			grant := action == platform.GrantUser || action == platform.GrantHome
			if grant {
				fields["expiresAt"] = &input.ExpiresAt
			} else {
				fields["grantId"] = &input.GrantID
			}
			if !decodeStringFields(decoder, fields) || fields["reason"] != nil || fields["grantId"] != nil || (grant && fields["expiresAt"] == nil && input.ExpiresAt == "") {
				writeValidation(w, []string{"body"})
				return nil, errResponseWritten
			}
			return nil, admin.ChangePlan(r.Context(), a, target, action, input)
		})
	}
}
