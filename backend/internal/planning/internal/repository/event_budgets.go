package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
)

type (
	CheckEventBudgetParams   = dbgen.CheckEventBudgetParams
	CreateEventBudgetParams  = dbgen.CreateEventBudgetParams
	ReadEventBudgetsParams   = dbgen.ReadEventBudgetsParams
	ReadEventBudgetsRow      = dbgen.ReadEventBudgetsRow
	LockEventBudgetParams    = dbgen.LockEventBudgetParams
	UpdateEventBudgetParams  = dbgen.UpdateEventBudgetParams
	DeleteEventBudgetParams  = dbgen.DeleteEventBudgetParams
	ListEventMovementsParams = dbgen.ListEventMovementsParams
)

type (
	CheckHouseholdEventBudgetParams   = dbgen.CheckHouseholdEventBudgetParams
	ListHouseholdEventExpensesParams  = dbgen.ListHouseholdEventExpensesParams
	LockHouseholdEventBudgetParams    = dbgen.LockHouseholdEventBudgetParams
	HouseholdEventExpenseParams       = dbgen.HouseholdEventExpenseParams
	AssignHouseholdEventExpenseParams = dbgen.AssignHouseholdEventExpenseParams
	RemoveHouseholdEventExpenseParams = dbgen.RemoveHouseholdEventExpenseParams
)

// Keep the two schemas separate. The common plan commands share typed
// parameters and results, while expense eligibility is specific to each space.
type Events struct {
	*Queries
	household bool
}

func NewEvents(db dbgen.DBTX, household bool) Events { return Events{New(db), household} }

func (q Events) CreateEventBudget(ctx context.Context, p CreateEventBudgetParams) (pgtype.UUID, error) {
	if q.household {
		return q.CreateHouseholdEventBudget(ctx, dbgen.CreateHouseholdEventBudgetParams(p))
	}
	return q.Queries.CreateEventBudget(ctx, p)
}

func (q Events) LockEventBudget(ctx context.Context, p LockEventBudgetParams) (dbgen.LockEventBudgetRow, error) {
	if q.household {
		row, err := q.LockHouseholdEventBudget(ctx, dbgen.LockHouseholdEventBudgetParams(p))
		return dbgen.LockEventBudgetRow(row), err
	}
	return q.Queries.LockEventBudget(ctx, p)
}

func (q Events) UpdateEventBudget(ctx context.Context, p UpdateEventBudgetParams) (int64, error) {
	if q.household {
		return q.UpdateHouseholdEventBudget(ctx, dbgen.UpdateHouseholdEventBudgetParams(p))
	}
	return q.Queries.UpdateEventBudget(ctx, p)
}

func (q Events) DeleteEventBudget(ctx context.Context, p DeleteEventBudgetParams) error {
	if q.household {
		return q.DeleteHouseholdEventBudget(ctx, dbgen.DeleteHouseholdEventBudgetParams(p))
	}
	return q.Queries.DeleteEventBudget(ctx, p)
}

func (q Events) ReadEventBudgets(ctx context.Context, p ReadEventBudgetsParams) ([]ReadEventBudgetsRow, error) {
	if !q.household {
		return q.Queries.ReadEventBudgets(ctx, p)
	}
	rows, err := q.ReadHouseholdEventBudgets(ctx, dbgen.ReadHouseholdEventBudgetsParams(p))
	if err != nil {
		return nil, err
	}
	result := make([]ReadEventBudgetsRow, len(rows))
	for i, row := range rows {
		result[i] = ReadEventBudgetsRow(row)
	}
	return result, nil
}
