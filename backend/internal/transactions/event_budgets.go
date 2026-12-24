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
	active, err := lockEvent(ctx, tx, space, budget)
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
		if !active {
			return ErrEventArchived
		}
	}
	return writeEventLink(ctx, tx, space, budget, id, assign)
}

// Only called inside a new expense command, after idempotency resolution.
// Never reach for an event lock while holding account or balance locks.
func postWithEvent(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, budget pgtype.UUID, post func() (pgtype.UUID, error)) (pgtype.UUID, error) {
	if !budget.Valid {
		return post()
	}
	active, err := lockEvent(ctx, tx, space, budget)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if !active {
		return pgtype.UUID{}, ErrEventArchived
	}
	id, err := post()
	if err != nil {
		return pgtype.UUID{}, err
	}
	// The new expense belongs to this transaction and cannot be reversed yet.
	return id, writeEventLink(ctx, tx, space, budget, id, true)
}

func lockEvent(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, budget pgtype.UUID) (bool, error) {
	event, err := repository.New(tx).LockEventBudget(ctx, repository.LockEventBudgetParams{SpaceID: space.SpaceID(), ID: budget})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, spaces.ErrSpaceNotFound
	}
	return event.Status == "ACTIVE", err
}

func writeEventLink(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, budget, id pgtype.UUID, assign bool) error {
	q := repository.New(tx)
	var changed int64
	var err error
	action := audit.ActionEventBudgetUnassigned
	if assign {
		changed, err = q.AssignEventMovement(ctx, repository.AssignEventMovementParams{SpaceID: space.SpaceID(), BudgetID: budget, MovementID: id})
		action = audit.ActionEventBudgetAssigned
	} else {
		changed, err = q.RemoveEventMovement(ctx, repository.RemoveEventMovementParams{SpaceID: space.SpaceID(), BudgetID: budget, PublicID: id})
	}
	if err != nil || changed == 0 {
		return err
	}
	return audit.Record(ctx, tx, audit.Event{ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: budget, ResourceType: audit.ResourceEventBudget, Action: action})
}
