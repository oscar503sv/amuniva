package sharedexpenses

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
)

type InboxItem struct {
	AdjustmentOf         *string `json:"adjustmentOf,omitempty"`
	DeltaMinor           *string `json:"deltaMinor,omitempty"`
	AllocationDeltaMinor *string `json:"allocationDeltaMinor,omitempty"`
	OccurredOn           *string `json:"occurredOn,omitempty"`
	DisplayName          *string `json:"displayName"`
	ExpenseID            string  `json:"expenseId"`
	HouseholdID          string  `json:"householdId"`
	Description          string  `json:"description"`
	ExpenseDate          string  `json:"expenseDate"`
	TotalMinor           *string `json:"totalMinor,omitempty"`
	PayerID              string  `json:"payerId"`
	PayerName            *string `json:"payerName"`
	AllocationMinor      *string `json:"allocationMinor"`
	Action               string  `json:"action"`
	Message              string  `json:"message,omitempty"`
}

type InboxPage struct {
	Items      []InboxItem `json:"items"`
	NextCursor *string     `json:"nextCursor"`
}

func (s *Service) Inbox(ctx context.Context, principal identity.Principal, beforeID pgtype.UUID) (InboxPage, error) {
	var actor pgtype.UUID
	if err := actor.Scan(principal.UserID()); err != nil || !actor.Valid || actor.Bytes == [16]byte{} {
		return InboxPage{}, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadSharedExpenseInbox(ctx, repository.ReadSharedExpenseInboxParams{
		ActorID: actor, BeforeID: beforeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return InboxPage{}, ErrCursor
	}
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
		cursor := page.Items[expensePageSize-1].ExpenseID
		page.NextCursor = &cursor
		page.Items = page.Items[:expensePageSize]
	}
	return page, nil
}
