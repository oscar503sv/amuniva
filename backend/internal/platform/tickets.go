package platform

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/platform/internal/repository"
)

var ErrTicketConflict = errors.New("ticket state conflict")

var transitions = map[string][]string{
	"OPEN":     {"PENDING", "RESOLVED"},
	"PENDING":  {"OPEN", "RESOLVED"},
	"RESOLVED": {"OPEN", "CLOSED"},
	"CLOSED":   {},
}

type StaffMember struct {
	Assignment
	Filter string `json:"filter"`
}

func (s *Service) TicketStaff(ctx context.Context, a Actor) ([]StaffMember, error) {
	members := []StaffMember{}
	err := s.consoleTx(ctx, a, ManageTickets, pgtype.UUID{}, func(tx repository.Tx) error {
		rows, err := tx.TicketStaff(ctx, repository.StaffFilter{FullTeam: true})
		if err != nil {
			return err
		}
		for _, r := range rows {
			// A bookmark survives reloads within this session without identifying a staff account.
			mac := hmac.New(sha256.New, a.digest[:])
			mac.Write([]byte("ticket-filter:"))
			mac.Write(r.UserID.Bytes[:])
			members = append(members, StaffMember{Assignment{r.UserID.String(), r.Role, r.Email}, hex.EncodeToString(mac.Sum(nil)[:16])})
		}
		return nil
	})
	return members, err
}

// Readers see only eligible participants on the requested page, never the roster.
func participantEmails(ctx context.Context, tx repository.Tx, ids []pgtype.UUID) (map[pgtype.UUID]string, error) {
	emails := make(map[pgtype.UUID]string)
	if len(ids) == 0 {
		return emails, nil
	}
	rows, err := tx.TicketStaff(ctx, repository.StaffFilter{Participants: ids})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		emails[r.UserID] = r.Email
	}
	return emails, nil
}

type Ticket struct {
	AssigneeEmail string    `json:"assigneeEmail,omitempty"`
	ID            string    `json:"id"`
	Subject       string    `json:"subject"`
	Status        string    `json:"status"`
	Priority      string    `json:"priority"`
	Assignee      string    `json:"assignee,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

type TicketPage struct {
	Items []Ticket `json:"items"`
	Next  string   `json:"next,omitempty"`
}

type Entry struct {
	ActorEmail    string    `json:"actorEmail,omitempty"`
	AssigneeEmail string    `json:"assigneeEmail,omitempty"`
	ID            string    `json:"id"`
	Actor         string    `json:"actor"`
	At            time.Time `json:"at"`
	Action        string    `json:"action"`
	Status        string    `json:"status,omitempty"`
	Assignee      string    `json:"assignee,omitempty"`
	Note          string    `json:"note,omitempty"`
}

type Detail struct {
	Ticket
	UserID      string  `json:"userId,omitempty"`
	HouseholdID string  `json:"householdId,omitempty"`
	History     []Entry `json:"history"`
	Next        string  `json:"next,omitempty"`
}

func invalid(field string) error { return &identity.ValidationError{Fields: []string{field}} }

// Serialize with role changes and account purges before touching a ticket.
// The second lock always belongs to a user, never a ticket or household.
func (s *Service) consoleTx(ctx context.Context, a Actor, p Permission, target pgtype.UUID, fn func(repository.Tx) error) error {
	if !a.allows(p) {
		return identity.ErrConsoleDenied
	}
	err := s.store.WithActor(ctx, a.user, target, a.session, func(tx repository.Tx, role string) error {
		if role != a.role {
			return identity.ErrConsoleDenied
		}
		return fn(tx)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.ErrUnauthenticated
	}
	return err
}

func (s *Service) ListTickets(ctx context.Context, a Actor, status, assignee, cursor string) (TicketPage, error) {
	var result TicketPage
	err := s.consoleTx(ctx, a, Tickets, pgtype.UUID{}, func(tx repository.Tx) error {
		f := repository.TicketFilter{State: status, Staff: parseID(assignee), Unassigned: assignee == "unassigned", CursorID: parseID(cursor)}
		if status != "" && transitions[status] == nil || assignee != "" && !f.Unassigned && !f.Staff.Valid || cursor != "" && !f.CursorID.Valid {
			return invalid("filter")
		}
		rows, err := tx.ListTickets(ctx, f)
		if err != nil {
			return err
		}
		ids := make([]pgtype.UUID, 0, len(rows))
		for _, r := range rows {
			if r.AssigneeID.Valid {
				ids = append(ids, r.AssigneeID)
			}
		}
		emails, err := participantEmails(ctx, tx, ids)
		if err != nil {
			return err
		}
		result.Items = make([]Ticket, 0, len(rows))
		for i, r := range rows {
			if i == 50 {
				result.Next = rows[i-1].ID.String()
				break
			}
			result.Items = append(result.Items, Ticket{emails[r.AssigneeID], r.ID.String(), r.Subject, r.Status, r.Priority, r.AssigneeID.String(), r.CreatedAt.Time.UTC()})
		}
		return nil
	})
	if err != nil {
		return TicketPage{}, err
	}
	return result, nil
}

func (s *Service) Ticket(ctx context.Context, a Actor, id, cursor string) (Detail, error) {
	var result Detail
	err := s.consoleTx(ctx, a, Tickets, pgtype.UUID{}, func(tx repository.Tx) error {
		f := repository.HistoryFilter{TicketID: parseID(id), CursorID: parseID(cursor)}
		if cursor != "" && !f.CursorID.Valid {
			return invalid("cursor")
		}
		r, err := tx.GetTicket(ctx, f.TicketID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		history, err := tx.TicketHistory(ctx, f)
		if err != nil {
			return err
		}
		ids := []pgtype.UUID{r.AssigneeID}
		for _, h := range history {
			ids = append(ids, h.ActorID, h.AssigneeID)
		}
		emails, err := participantEmails(ctx, tx, ids)
		if err != nil {
			return err
		}
		result = Detail{Ticket: Ticket{emails[r.AssigneeID], r.ID.String(), r.Subject, r.Status, r.Priority, r.AssigneeID.String(), r.CreatedAt.Time.UTC()},
			UserID: r.UserID.String(), HouseholdID: r.HouseholdID.String(), History: make([]Entry, 0, len(history))}
		for i, h := range history {
			if i == 50 {
				result.Next = history[i-1].ID.String()
				break
			}
			result.History = append(result.History, Entry{emails[h.ActorID], emails[h.AssigneeID], h.ID.String(), h.ActorID.String(), h.OccurredAt.Time.UTC(), h.Action, h.Status, h.AssigneeID.String(), h.Note})
		}
		return nil
	})
	if err != nil {
		return Detail{}, err
	}
	return result, nil
}

func ticketText(text string, max int) bool {
	return text != "" && utf8.RuneCountInString(text) <= max && !strings.Contains(text, "@") && strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func recordTicket(ctx context.Context, tx repository.Tx, e repository.TicketEntry) error {
	if err := tx.RecordTicket(ctx, e); err != nil {
		return err
	}
	return tx.Record(ctx, e.ActorID, e.TicketID, e.Action, "", true)
}

type NewTicket struct{ Subject, Priority, UserID, HouseholdID string }

func (s *Service) CreateTicket(ctx context.Context, a Actor, input NewTicket) (string, error) {
	p := repository.NewTicket{Subject: strings.TrimSpace(input.Subject), Priority: input.Priority, UserID: parseID(input.UserID), HouseholdID: parseID(input.HouseholdID)}
	var id string
	err := s.consoleTx(ctx, a, ManageTickets, p.UserID, func(tx repository.Tx) error {
		if p.Priority == "" {
			p.Priority = "NORMAL"
		}
		if !ticketText(p.Subject, 120) || p.Priority != "NORMAL" && p.Priority != "HIGH" ||
			input.UserID != "" && !p.UserID.Valid || input.HouseholdID != "" && !p.HouseholdID.Valid {
			return invalid("ticket")
		}
		key, err := tx.CreateTicket(ctx, p)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		id = key.String()
		return recordTicket(ctx, tx, repository.TicketEntry{ActorID: a.user, TicketID: key, Action: string(Create)})
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

type TicketAction string

const (
	Create       TicketAction = "TICKET_CREATE"
	Note         TicketAction = "TICKET_NOTE"
	AssignTicket TicketAction = "TICKET_ASSIGN"
	SetStatus    TicketAction = "TICKET_STATUS"
)

func (op TicketAction) Permission() Permission {
	switch op {
	case Note:
		return Tickets
	case Create, AssignTicket, SetStatus:
		return ManageTickets
	default:
		return ""
	}
}

// CheckTicketWrite runs before decoding the request. Create has no ticket
// target yet, and no linked user or household belongs in a denial event.
func (s *Service) CheckTicketWrite(ctx context.Context, a Actor, id string, op TicketAction) error {
	return s.checkWrite(ctx, a, id, string(op), op.Permission())
}

func (s *Service) UpdateTicket(ctx context.Context, a Actor, id string, op TicketAction, value string) error {
	e := repository.TicketEntry{ActorID: a.user, TicketID: parseID(id), Action: string(op)}
	if op == AssignTicket {
		e.Staff = parseID(value)
	}
	return s.consoleTx(ctx, a, op.Permission(), e.Staff, func(tx repository.Tx) error {
		status, err := tx.LockTicket(ctx, e.TicketID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMissing
		}
		if err != nil {
			return err
		}
		if status == "CLOSED" {
			return ErrTicketConflict
		}
		switch op {
		case Note:
			e.Note = strings.TrimSpace(value)
			if !ticketText(e.Note, 1000) {
				return invalid("note")
			}
		case AssignTicket:
			if value != "" && !e.Staff.Valid {
				return invalid("assignee")
			}
			assignment, err := tx.AssignTicket(ctx, repository.Assign{TicketID: e.TicketID, Staff: e.Staff})
			if err != nil {
				return err
			}
			if !assignment.Eligible {
				return ErrMissing
			}
			if !assignment.Updated {
				return nil
			}
		case SetStatus:
			if transitions[value] == nil {
				return invalid("status")
			}
			if !slices.Contains(transitions[status], value) {
				return ErrTicketConflict
			}
			e.State = value
			if err := tx.ChangeTicketStatus(ctx, repository.ChangeStatus{ID: e.TicketID, State: value}); err != nil {
				return err
			}
		default:
			return identity.ErrConsoleDenied
		}
		return recordTicket(ctx, tx, e)
	})
}
