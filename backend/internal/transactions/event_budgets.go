package transactions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

var (
	ErrEventArchived   = errors.New("event budget archived")
	ErrEventIneligible = errors.New("not a current expense")
	ErrEventShared     = errors.New("shared projection cannot be assigned to a personal event")
)

// SetEventBudget runs after LockPersonalOwner in the caller's transaction.
// Lock the destination before the movement. Read the reversal and previous
// assignment in a fresh READ COMMITTED snapshot after any lock wait.
func SetEventBudget(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, budget, id pgtype.UUID, assign bool) error {
	if !space.IsPersonalOwner() || !id.Valid || !budget.Valid {
		return spaces.ErrSpaceNotFound
	}
	q := repository.New(tx)
	event, err := q.LockEventBudget(ctx, repository.LockEventBudgetParams{SpaceID: space.SpaceID(), ID: budget})
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	err = repository.LockMovement(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		shared, err := repository.IsPersonalSharedExpenseEntry(ctx, tx, space, id)
		if err != nil {
			return err
		}
		if shared {
			return ErrEventShared
		}
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	var changed int64
	action := audit.ActionEventBudgetUnassigned
	if assign {
		row, err := getMovement(ctx, tx, space, id)
		if err != nil {
			return err
		}
		eligible := row.Kind == "EXPENSE" ||
			(row.Kind == "LOAN_PAYMENT" && (row.LoanInterestMinor.Int64 > 0 || row.LoanFeesMinor.Int64 > 0))
		if row.ReversedByPublicID.Valid || row.ReversalOfPublicID.Valid || !eligible {
			return ErrEventIneligible
		}
		if row.EventBudgetID == budget {
			return nil
		}
		if event.Status != "ACTIVE" {
			return ErrEventArchived
		}
		changed, err = q.AssignEventMovement(ctx, repository.AssignEventMovementParams{SpaceID: space.SpaceID(), BudgetID: budget, MovementID: id})
		if err != nil {
			return err
		}
		action = audit.ActionEventBudgetAssigned
	} else {
		changed, err = q.RemoveEventMovement(ctx, repository.RemoveEventMovementParams{SpaceID: space.SpaceID(), BudgetID: budget, PublicID: id})
		if err != nil {
			return err
		}
	}
	if changed == 0 {
		return nil
	}
	return audit.Record(ctx, tx, audit.Event{ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: budget, ResourceType: audit.ResourceEventBudget, Action: action})
}
