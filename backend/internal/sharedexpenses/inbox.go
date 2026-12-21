package sharedexpenses

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
)

type InboxItem struct {
	ReplacedBy              *string `json:"replacedBy,omitempty"`
	Replaces                *string `json:"replaces,omitempty"`
	PreviousDescription     *string `json:"previousDescription,omitempty"`
	PreviousDate            *string `json:"previousDate,omitempty"`
	PreviousTotalMinor      *string `json:"previousTotalMinor,omitempty"`
	PreviousAllocationMinor *string `json:"previousAllocationMinor,omitempty"`
	AdjustmentOf            *string `json:"adjustmentOf,omitempty"`
	DeltaMinor              *string `json:"deltaMinor,omitempty"`
	AllocationDeltaMinor    *string `json:"allocationDeltaMinor,omitempty"`
	OccurredOn              *string `json:"occurredOn,omitempty"`
	DisplayName             *string `json:"displayName"`
	ExpenseID               string  `json:"expenseId"`
	HouseholdID             string  `json:"householdId"`
	Description             string  `json:"description"`
	ExpenseDate             string  `json:"expenseDate"`
	TotalMinor              *string `json:"totalMinor,omitempty"`
	PayerID                 string  `json:"payerId"`
	PayerName               *string `json:"payerName"`
	AllocationMinor         *string `json:"allocationMinor"`
	Action                  string  `json:"action"`
	Message                 string  `json:"message,omitempty"`
}

type InboxPage struct {
	Items      []InboxItem `json:"items"`
	NextCursor *string     `json:"nextCursor"`
}

func (s *Service) Inbox(ctx context.Context, principal identity.Principal, before string) (InboxPage, error) {
	var actor pgtype.UUID
	if err := actor.Scan(principal.UserID()); err != nil || !actor.Valid || actor.Bytes == [16]byte{} {
		return InboxPage{}, ErrUnavailable
	}
	cursor, err := parseInboxCursor(before)
	if err != nil {
		return InboxPage{}, err
	}
	cursor.ActorID = actor
	raw, err := repository.New(s.db).ReadSharedExpenseInbox(ctx, cursor)
	if err != nil {
		return InboxPage{}, mapDatabaseError(err)
	}

	var page InboxPage
	if err := json.Unmarshal(raw, &page.Items); err != nil {
		return InboxPage{}, err
	}
	for i := range page.Items {
		item := &page.Items[i]
		if item.Action == "GIFT_CONFIRMATION" {
			payer := "Quien pagó el gasto"
			if item.PayerName != nil {
				payer = *item.PayerName
			}
			item.Message = payer + " te perdonó tu parte. Confirma para quitarla de tu presupuesto."
		}
	}
	if len(page.Items) > expensePageSize {
		boundary := page.Items[expensePageSize-1]
		encoded := base64.RawURLEncoding.EncodeToString([]byte(boundary.ExpenseDate + boundary.ExpenseID))
		page.NextCursor = &encoded
		page.Items = page.Items[:expensePageSize]
	}
	return page, nil
}

func parseInboxCursor(before string) (repository.ReadSharedExpenseInboxParams, error) {
	var cursor repository.ReadSharedExpenseInboxParams
	if before == "" {
		return cursor, nil
	}
	const dateLength = len(time.DateOnly)
	const uuidLength = 36
	if len(before) != base64.RawURLEncoding.EncodedLen(dateLength+uuidLength) {
		return cursor, ErrCursor
	}
	value, err := base64.RawURLEncoding.Strict().DecodeString(before)
	if err != nil || len(value) != dateLength+uuidLength {
		return cursor, ErrCursor
	}
	date, err := time.Parse(time.DateOnly, string(value[:dateLength]))
	if err != nil || date.Year() < 1900 {
		return cursor, ErrCursor
	}
	id := string(value[dateLength:])
	if cursor.BeforeID.Scan(id) != nil || cursor.BeforeID.String() != id || cursor.BeforeID.Bytes == [16]byte{} {
		return cursor, ErrCursor
	}
	cursor.BeforeDate = pgtype.Date{Time: date, Valid: true}
	return cursor, nil
}
