package httpapi

import (
	"net/http"

	"github.com/oscar503sv/amuniva/backend/internal/platform"
)

func registerTickets(bind func(string, platform.Permission, consoleAction), admin *platform.Service) {
	bind("GET /console/api/v1/operations", platform.Panel, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return admin.Operations(r.Context(), a)
	})
	bind("GET /console/api/v1/ticket-staff", platform.ManageTickets, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return admin.TicketStaff(r.Context(), a)
	})
	bind("GET /console/api/v1/tickets", platform.Tickets, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		q := r.URL.Query()
		return admin.ListTickets(r.Context(), a, q.Get("status"), q.Get("assignee"), q.Get("cursor"))
	})
	bind("GET /console/api/v1/tickets/{ticketId}", platform.Tickets, func(_ http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		return admin.Ticket(r.Context(), a, r.PathValue("ticketId"), r.URL.Query().Get("cursor"))
	})
	bind("POST /console/api/v1/tickets", platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
		if err := admin.CheckTicketWrite(r.Context(), a, "", platform.Create); err != nil {
			return nil, err
		}
		var input platform.NewTicket
		decoder := readJSONBody(w, r)
		if decoder == nil {
			return nil, errResponseWritten
		}
		fields := map[string]*string{"subject": &input.Subject, "priority": &input.Priority, "userId": &input.UserID, "householdId": &input.HouseholdID}
		if !decodeStringFields(decoder, fields) || fields["subject"] != nil {
			writeValidation(w, []string{"body"})
			return nil, errResponseWritten
		}
		id, err := admin.CreateTicket(r.Context(), a, input)
		return map[string]string{"id": id}, err
	})
	for field, op := range map[string]platform.TicketAction{"note": platform.Note, "assignee": platform.AssignTicket, "status": platform.SetStatus} {
		bind("POST /console/api/v1/tickets/{ticketId}/"+field, platform.Self, func(w http.ResponseWriter, r *http.Request, a platform.Actor) (any, error) {
			id := r.PathValue("ticketId")
			if err := admin.CheckTicketWrite(r.Context(), a, id, op); err != nil {
				return nil, err
			}
			var value string
			if !consoleFields(w, r, map[string]*string{field: &value}) {
				return nil, errResponseWritten
			}
			return nil, admin.UpdateTicket(r.Context(), a, id, op, value)
		})
	}
}
