package httpapi

import (
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func registerPayments(bind func(string, platform.Permission, consoleAction), admin *platform.Service) {
	bind("POST /console/api/v1/payments/search", platform.Payments, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		var in platform.PaymentSearch
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return nil, errResponseWritten
		}
		fields := map[string]*string{"status": &in.Status, "mode": &in.Mode, "from": &in.From, "to": &in.To, "transaction": &in.Transaction, "userId": &in.UserID, "cursor": &in.Cursor}
		if !decodeStringFields(decoder, fields) || fields["transaction"] == nil && in.Transaction == "" || fields["userId"] == nil && in.UserID == "" {
			writeValidation(w, []string{"filter"})
			return nil, errResponseWritten
		}
		return admin.ListPayments(r.Context(), a, in)
	})
	bind("GET /console/api/v1/payments/{paymentId}", platform.Payments, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return admin.Payment(r.Context(), a, r.PathValue("paymentId"))
	})
	bind("POST /console/api/v1/payments/{paymentId}/refund", platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		target := r.PathValue("paymentId")
		if err := admin.CheckRefund(r.Context(), a, target); err != nil {
			return nil, err
		}
		var in platform.RefundInput
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return nil, errResponseWritten
		}
		fields := map[string]*string{"reason": &in.Reason, "note": &in.Note, "confirmation": &in.Confirmation, "version": &in.Version}
		if !decodeStringFields(decoder, fields) || fields["reason"] != nil || fields["confirmation"] != nil || fields["version"] != nil {
			writeValidation(w, []string{"body"})
			return nil, errResponseWritten
		}
		return nil, admin.Refund(r.Context(), a, target, in)
	})
}
