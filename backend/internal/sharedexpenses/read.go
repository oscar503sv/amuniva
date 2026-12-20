package sharedexpenses

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const expensePageSize = 50

type Expense struct {
	AllowedSettlementActions []string `json:"allowedSettlementActions"`
	AdjustmentOf             *string  `json:"adjustmentOf,omitempty"`
	DeltaMinor               *string  `json:"deltaMinor,omitempty"`
	ID                       string   `json:"id"`
	Description              string   `json:"description"`
	ExpenseDate              string   `json:"expenseDate"`
	TotalMinor               string   `json:"totalMinor"`
	PayerID                  string   `json:"payerId"`
	PayerName                *string  `json:"payerName"`
	// RegisteredByID is the household member who registered the expense. It
	// can differ from the payer while the expense awaits the payer.
	RegisteredByID   string       `json:"registeredById"`
	RegisteredByName *string      `json:"registeredByName"`
	SplitMethod      string       `json:"splitMethod"`
	Status           string       `json:"status"`
	Allocations      []Allocation `json:"allocations"`
}

type Allocation struct {
	AllocationDeltaMinor     *string  `json:"allocationDeltaMinor,omitempty"`
	AllowedSettlementActions []string `json:"allowedSettlementActions"`
	SettlementPolicy         string   `json:"settlementPolicy"`
	UserID                   string   `json:"userId"`
	DisplayName              *string  `json:"displayName"`
	AmountMinor              string   `json:"amountMinor"`
	Status                   string   `json:"status"`
}

type ExpensePage struct {
	Items      []Expense `json:"items"`
	NextCursor *string   `json:"nextCursor"`
}

func (s *Service) List(ctx context.Context, scope spaces.AuthorizedSpace, beforeID pgtype.UUID) (ExpensePage, error) {
	items, err := s.readExpenses(ctx, scope, pgtype.UUID{}, beforeID)
	if err != nil {
		return ExpensePage{}, err
	}
	page := ExpensePage{Items: items}
	if len(items) > expensePageSize {
		cursor := items[expensePageSize-1].ID
		page.NextCursor = &cursor
		page.Items = items[:expensePageSize]
	}
	return page, nil
}

func (s *Service) Detail(ctx context.Context, scope spaces.AuthorizedSpace, id pgtype.UUID) (Expense, error) {
	if !id.Valid {
		return Expense{}, ErrUnavailable
	}
	items, err := s.readExpenses(ctx, scope, id, pgtype.UUID{})
	if err != nil {
		return Expense{}, err
	}
	if len(items) == 0 {
		return Expense{}, ErrUnavailable
	}
	return items[0], nil
}

func (s *Service) readExpenses(ctx context.Context, scope spaces.AuthorizedSpace, id, before pgtype.UUID) ([]Expense, error) {
	if scope.Kind() != spaces.KindHousehold {
		return nil, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadHouseholdSharedExpenses(ctx, repository.ReadHouseholdSharedExpensesParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: id, BeforeID: before,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnavailable
	}
	if err != nil {
		return nil, mapDatabaseError(err)
	}
	var items []Expense
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	return items, nil
}
