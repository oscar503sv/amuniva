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
	GoalName                 *string  `json:"goalName,omitempty"`
	GoalHeldMinor            *string  `json:"goalHeldMinor,omitempty"`
	CanEdit                  bool     `json:"canEdit"`
	RespondOnReplacement     bool     `json:"respondOnReplacement,omitempty"`
	Replaces                 *string  `json:"replaces,omitempty"`
	ReplacedBy               *string  `json:"replacedBy,omitempty"`
	AllowedSettlementActions []string `json:"allowedSettlementActions"`
	AdjustmentOf             *string  `json:"adjustmentOf,omitempty"`
	DeltaMinor               *string  `json:"deltaMinor,omitempty"`
	ID                       string   `json:"id"`
	Description              string   `json:"description"`
	ExpenseDate              string   `json:"expenseDate"`
	TotalMinor               string   `json:"totalMinor"`
	PayerID                  string   `json:"payerId"`
	PayerName                *string  `json:"payerName"`
	PayerDeleted             bool     `json:"payerDeleted,omitempty"`
	// RegisteredByID is the household member who registered the expense. It
	// can differ from the payer while the expense awaits the payer.
	RegisteredByID      string       `json:"registeredById"`
	RegisteredByName    *string      `json:"registeredByName"`
	RegisteredByDeleted bool         `json:"registeredByDeleted,omitempty"`
	SplitMethod         string       `json:"splitMethod"`
	Status              string       `json:"status"`
	Allocations         []Allocation `json:"allocations"`
}

type Allocation struct {
	BasisPoints              *int64   `json:"basisPoints,omitempty"`
	AllocationDeltaMinor     *string  `json:"allocationDeltaMinor,omitempty"`
	AllowedSettlementActions []string `json:"allowedSettlementActions"`
	SettlementPolicy         string   `json:"settlementPolicy"`
	UserID                   string   `json:"userId"`
	DisplayName              *string  `json:"displayName"`
	AccountDeleted           bool     `json:"accountDeleted,omitempty"`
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

type Funding struct {
	AccountID  *string `json:"accountId"`
	CategoryID *string `json:"categoryId"`
}

func (s *Service) Funding(ctx context.Context, scope spaces.AuthorizedSpace, expense pgtype.UUID) (Funding, error) {
	if !scope.IsPersonalOwner() || !expense.Valid {
		return Funding{}, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadSharedExpenseFunding(ctx, repository.ReadSharedExpenseFundingParams{
		SpaceID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: expense,
	})
	if err != nil {
		return Funding{}, mapDatabaseError(err)
	}
	if len(raw) == 0 {
		return Funding{}, ErrUnavailable
	}
	var funding Funding
	if err := json.Unmarshal(raw, &funding); err != nil {
		return Funding{}, err
	}
	return funding, nil
}
