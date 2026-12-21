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

type LockedPayment struct {
	ID               int64
	Kind             MovementKind
	CounterAccountID pgtype.UUID
}

// LockObligationPayment serializes linkage and reversal of an existing movement.
// The caller holds the owner authorization lock and acquires the occurrence lock next.
func LockObligationPayment(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (LockedPayment, error) {
	row, err := repository.LockMovementForObligation(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return LockedPayment{}, spaces.ErrSpaceNotFound
	}
	if err != nil {
		return LockedPayment{}, err
	}
	reversed, err := repository.IsMovementReversed(ctx, tx, space, row.ID)
	if err == nil && reversed {
		err = ErrAlreadyReversed
	}
	return LockedPayment{ID: row.ID, Kind: MovementKind(row.Kind), CounterAccountID: row.OtherAccountID}, err
}

// RecordObligationExpense posts and audits an ordinary expense within the
// caller's transaction. The caller owns idempotency and revalidates ownership.
func RecordObligationExpense(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, exponent int, today string, input CreateMovement) (int64, pgtype.UUID, error) {
	input.Type = MovementExpense
	validated, err := validateCreate(input, exponent)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	publicID, err := runCreate(ctx, tx, space, validated, input.EffectiveDate, today)
	if err != nil {
		return 0, pgtype.UUID{}, mapPostingError(err)
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: publicID,
		ResourceType: audit.ResourceFinancialTransaction, Action: audit.ActionFinancialTransactionRecorded,
	}); err != nil {
		return 0, pgtype.UUID{}, err
	}
	locked, err := repository.LockMovementForObligation(ctx, tx, space, publicID)
	return locked.ID, publicID, err
}

func reopenPaidOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	payment, err := LockObligationPayment(ctx, tx, space, id)
	if err != nil {
		return err
	}
	occurrence, err := repository.ReopenOccurrenceForReversal(ctx, tx, space, payment.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: occurrence,
		ResourceType: audit.ResourceObligationOccurrence, Action: audit.ActionOccurrenceUnlinkedByReversal, RelatedTransactionID: id,
	})
}
