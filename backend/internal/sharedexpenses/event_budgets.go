package sharedexpenses

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

var ErrEventArchived = errors.New("household event archived")

// After lock_household and idempotency, before any posting. An edit transfers
// the link. Adjustments inherit it independently, even on archived events.
func (c Command) eventForExpense(ctx context.Context, q *repository.Queries, home pgtype.UUID) (pgtype.UUID, error) {
	var id pgtype.UUID
	switch {
	case c.EventBudgetID != nil:
		id = *c.EventBudgetID
	case c.Action == Edit || c.Action == Adjust:
		original, err := q.HouseholdEventExpense(ctx, repository.HouseholdEventExpenseParams{SpaceID: home, PublicID: c.ExpenseID})
		if errors.Is(err, pgx.ErrNoRows) {
			return id, ErrUnavailable
		}
		if err != nil {
			return id, err
		}
		id = original.BudgetID
	}
	if !id.Valid {
		return id, nil
	}
	event, err := q.LockHouseholdEventBudget(ctx, repository.LockHouseholdEventBudgetParams{SpaceID: home, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return id, ErrUnavailable
	}
	if err == nil && c.Action == Register && event.Status != "ACTIVE" {
		return id, ErrEventArchived
	}
	return id, err
}

func (c Command) linkEvent(ctx context.Context, tx pgx.Tx, scope spaces.AuthorizedSpace, budget, expense pgtype.UUID) error {
	if !budget.Valid {
		return nil
	}
	q := repository.New(tx)
	home := scope.SpaceID()
	if c.Action == Edit {
		if _, err := q.RemoveHouseholdEventExpense(ctx, repository.RemoveHouseholdEventExpenseParams{SpaceID: home, BudgetID: budget, PublicID: c.ExpenseID}); err != nil {
			return err
		}
	}
	n, err := q.AssignHouseholdEventExpense(ctx, repository.AssignHouseholdEventExpenseParams{SpaceID: home, BudgetID: budget, ExpenseID: expense})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrUnavailable
	}
	return audit.Record(ctx, tx, audit.Event{ActorUserID: scope.ActorUserID(), SpaceID: home, ResourceID: budget, ResourceType: audit.ResourceEventBudget, Action: audit.ActionEventBudgetAssigned})
}
