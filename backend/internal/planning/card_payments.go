package planning

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

func (s *Obligations) lockOccurrenceForCardPayment(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (repository.LockOccurrenceForCardPaymentRow, error) {
	row, err := repository.New(tx).LockOccurrenceForCardPayment(ctx, repository.LockOccurrenceForCardPaymentParams{
		SpaceID: space.SpaceID(), PublicID: id,
	})
	if err != nil {
		return row, notFound(err)
	}
	if row.Status != "PENDING" {
		return row, ErrObligationState
	}
	return row, nil
}

// PayCard posts a CARD_PAYMENT toward the card configured on the obligation
// and marks the occurrence PAID in the same transaction and idempotency key.
func (s *Obligations) PayCard(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key string, input transactions.CardPaymentInput) error {
	return s.idempotent(ctx, space, key, "obligation_occurrence.card_payment", audit.ResourceObligationOccurrence, 204,
		func(tx pgx.Tx, currency string) (obligationCommand, error) {
			exponent, err := repository.New(tx).GetCurrencyExponent(ctx, currency)
			if err != nil {
				return obligationCommand{}, err
			}
			normalized := input
			if err := transactions.NormalizeCardPaymentInput(&normalized, int(exponent)); err != nil {
				return obligationCommand{}, err
			}
			return obligationCommand{
				request: struct {
					OccurrenceID string
					Input        transactions.CardPaymentInput
				}{id.String(), normalized},
				run: func() (pgtype.UUID, error) {
					row, err := s.lockOccurrenceForCardPayment(ctx, tx, space, id)
					if err != nil {
						return id, err
					}
					if !row.CardAccountID.Valid {
						return id, ValidationError("cardAccountId")
					}
					today, err := s.today(ctx, tx, space)
					if err != nil {
						return id, err
					}
					runInput := normalized
					if runInput.Description == nil {
						if name, err := transactions.NormalizeDescription(row.ObligationName); err == nil {
							runInput.Description = &name
						}
					}
					movement, movementID, err := transactions.RecordCardPaymentForOccurrence(
						ctx, tx, space, int(exponent), today.Format(time.DateOnly), row.CardAccountID, runInput,
					)
					if err != nil {
						return id, err
					}
					if err := payOccurrence(ctx, tx, space, id, row.ID, movement, movementID, audit.ActionOccurrencePaid); err != nil {
						return id, err
					}
					return id, nil
				},
			}, nil
		})
}
