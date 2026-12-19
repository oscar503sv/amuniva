package transactions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

type CardPaymentInput struct {
	AccountID     string  `json:"accountId"`
	Amount        string  `json:"amount"`
	EffectiveDate *string `json:"effectiveDate"`
	Description   *string `json:"description"`
}

func normalizeCardPaymentInput(input *CardPaymentInput, exponent int) error {
	account := ParseID(input.AccountID)
	if !account.Valid {
		return ValidationError("accountId")
	}
	input.AccountID = account.String()
	amount, err := money.Parse(input.Amount, exponent)
	if err != nil || amount <= 0 {
		return ValidationError("amount")
	}
	input.Amount = money.Format(amount, exponent)
	if input.EffectiveDate != nil {
		if err := normalizeLoanEffectiveDate(*input.EffectiveDate); err != nil {
			return err
		}
	}
	if input.Description != nil {
		description, err := NormalizeDescription(*input.Description)
		if err != nil {
			return ValidationError("description")
		}
		input.Description = &description
	}
	return nil
}

// NormalizeCardPaymentInput canonicalizes the request for idempotency hashing
// and reuses the same validation as the card payment endpoint.
func NormalizeCardPaymentInput(input *CardPaymentInput, exponent int) error {
	return normalizeCardPaymentInput(input, exponent)
}

func effectiveCardDate(value *string, today string) (pgtype.Date, error) {
	date := today
	if value != nil {
		date = *value
	}
	if err := normalizeLoanEffectiveDate(date); err != nil {
		return pgtype.Date{}, err
	}
	if err := validateNotFuture(date, today); err != nil {
		return pgtype.Date{}, err
	}
	parsed, _ := ParseFilterDate(date)
	return parsed, nil
}

// RecordCardPaymentForOccurrence posts and audits a CARD_PAYMENT toward the
// card configured on the obligation and locks the new movement for the
// caller to mark the occurrence paid. The caller owns ownership checks,
// occurrence locking and idempotency.
func RecordCardPaymentForOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, exponent int, today string, cardAccountID pgtype.UUID, input CardPaymentInput) (int64, pgtype.UUID, error) {
	normalized := input
	if err := normalizeCardPaymentInput(&normalized, exponent); err != nil {
		return 0, pgtype.UUID{}, err
	}
	if !cardAccountID.Valid {
		return 0, pgtype.UUID{}, ValidationError("cardAccountId")
	}
	date, err := effectiveCardDate(normalized.EffectiveDate, today)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	account := ParseID(normalized.AccountID)
	amount, _ := money.Parse(normalized.Amount, exponent)
	if err := lockAccountPair(ctx, tx, space, MovementCardPayment, account, cardAccountID); err != nil {
		return 0, pgtype.UUID{}, err
	}
	var description pgtype.Text
	if normalized.Description != nil {
		description = pgtype.Text{String: *normalized.Description, Valid: true}
	}
	publicID, err := repository.RecordMovement(ctx, tx, space, repository.NewMovement{
		Kind: string(MovementCardPayment), Account: account, CounterAccount: cardAccountID,
		Amount: amount, Description: description, Date: date,
	})
	if err != nil {
		return 0, pgtype.UUID{}, mapPostingError(err)
	}
	internalID, kind, err := repository.LockMovementForObligation(ctx, tx, space, publicID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, pgtype.UUID{}, spaces.ErrSpaceNotFound
		}
		return 0, pgtype.UUID{}, err
	}
	if kind != string(MovementCardPayment) {
		return 0, pgtype.UUID{}, errors.New("unexpected card payment movement kind")
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: publicID,
		ResourceType: audit.ResourceFinancialTransaction, Action: audit.ActionFinancialTransactionRecorded,
	}); err != nil {
		return 0, pgtype.UUID{}, err
	}
	return internalID, publicID, nil
}
