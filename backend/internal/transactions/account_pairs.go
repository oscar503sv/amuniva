package transactions

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

func validateAccountPairFields(input CreateMovement, result *repository.NewMovement) error {
	if !input.Type.hasCounterAccount() {
		if input.CounterAccountID != nil {
			return ValidationError("counterAccountId")
		}
		return nil
	}
	if input.CategoryID != nil {
		return ValidationError("categoryId")
	}
	if input.CounterAccountID == nil {
		return ValidationError("counterAccountId")
	}
	result.CounterAccount = ParseID(*input.CounterAccountID)
	if !result.CounterAccount.Valid || result.Account == result.CounterAccount {
		return ValidationError("counterAccountId")
	}
	return nil
}

func recordPairedMovement(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, input repository.NewMovement) (pgtype.UUID, error) {
	if err := lockAccountPair(ctx, db, space, MovementKind(input.Kind), input.Account, input.CounterAccount); err != nil {
		return pgtype.UUID{}, err
	}
	return repository.RecordMovement(ctx, db, space, input)
}

func reversePairedMovement(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, original repository.MovementRow, date pgtype.Date) (pgtype.UUID, error) {
	if err := lockAccountPair(ctx, db, space, MovementKind(original.Kind), original.PrimaryAccountID, original.OtherAccountID); err != nil {
		return pgtype.UUID{}, err
	}
	return repository.ReverseMovement(ctx, db, space, original.PublicID, date)
}

func lockAccountPair(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, kind MovementKind, source, destination pgtype.UUID) error {
	rows, err := repository.LockAccountPair(ctx, db, space, source, destination)
	if err != nil {
		return err
	}
	var from, to repository.PairedAccount
	for _, row := range rows {
		if row.ID == source {
			from = row
		}
		if row.ID == destination {
			to = row
		}
	}
	return validateAccountPair(kind, from, to)
}

func validateAccountPair(kind MovementKind, from, to repository.PairedAccount) error {
	if !from.ID.Valid || !to.ID.Valid {
		return spaces.ErrSpaceNotFound
	}
	if from.Status != "ACTIVE" || from.LedgerClass != "ASSET" {
		return ValidationError("accountId")
	}
	destinationAllowed := to.LedgerClass == "ASSET"
	if kind == MovementCardPayment {
		destinationAllowed = to.Kind == "CREDIT_CARD"
	}
	// The composite foreign keys and SQLSTATE AM105 also enforce currency consistency.
	if to.Status != "ACTIVE" || !destinationAllowed || to.CurrencyCode != from.CurrencyCode {
		return ValidationError("counterAccountId")
	}
	return nil
}
