package transactions

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

func validateTransferFields(input CreateMovement, result *repository.NewMovement) error {
	if input.Type != MovementTransfer {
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

func recordTransfer(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, input repository.NewMovement) (pgtype.UUID, error) {
	if err := lockTransferAccounts(ctx, db, space, input.Account, input.CounterAccount); err != nil {
		return pgtype.UUID{}, err
	}
	return repository.RecordMovement(ctx, db, space, input)
}

func reverseTransfer(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, original repository.MovementRow, date pgtype.Date) (pgtype.UUID, error) {
	if err := lockTransferAccounts(ctx, db, space, original.PrimaryAccountID, original.OtherAccountID); err != nil {
		return pgtype.UUID{}, err
	}
	return repository.ReverseMovement(ctx, db, space, original.PublicID, date)
}

func lockTransferAccounts(ctx context.Context, db repository.DB, space spaces.AuthorizedSpace, source, destination pgtype.UUID) error {
	rows, err := repository.LockTransferAccounts(ctx, db, space, source, destination)
	if err != nil {
		return err
	}
	var from, to repository.TransferAccount
	for _, row := range rows {
		if row.ID == source {
			from = row
		}
		if row.ID == destination {
			to = row
		}
	}
	return validateTransferAccounts(from, to)
}

func validateTransferAccounts(from, to repository.TransferAccount) error {
	if !from.ID.Valid || !to.ID.Valid {
		return spaces.ErrSpaceNotFound
	}
	if from.Status != "ACTIVE" || from.LedgerClass != "ASSET" {
		return ValidationError("accountId")
	}
	// The composite foreign keys and SQLSTATE AM105 also enforce currency consistency.
	if to.Status != "ACTIVE" || to.LedgerClass != "ASSET" || to.CurrencyCode != from.CurrencyCode {
		return ValidationError("counterAccountId")
	}
	return nil
}
