package repository

import "github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"

type NewTicket = dbgen.CreateTicketParams
type TicketFilter = dbgen.ListTicketsParams
type HistoryFilter = dbgen.TicketHistoryParams
type TicketEntry = dbgen.RecordTicketParams
type ChangeStatus = dbgen.ChangeTicketStatusParams
type Assign = dbgen.AssignTicketParams
type StaffFilter = dbgen.TicketStaffParams
