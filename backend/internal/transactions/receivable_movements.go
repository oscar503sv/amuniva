package transactions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

var ErrReceivableOverpayment = posting.ErrReceivableOverpayment

type ReceivableCollectionInput struct {
	AccountID     string  `json:"accountId"`
	Principal     string  `json:"principal"`
	Interest      string  `json:"interest"`
	CategoryID    *string `json:"categoryId"`
	EffectiveDate *string `json:"effectiveDate"`
	Description   *string `json:"description"`
}

type ReceivableLendingInput struct {
	AccountID     string  `json:"accountId"`
	Amount        string  `json:"amount"`
	EffectiveDate *string `json:"effectiveDate"`
	Description   *string `json:"description"`
}

type receivableCollectionValues struct {
	Asset         pgtype.UUID
	Principal     int64
	Interest      int64
	Category      pgtype.UUID
	Description   pgtype.Text
	EffectiveDate *string
}

type receivableLendingValues struct {
	Source        pgtype.UUID
	Amount        int64
	Description   pgtype.Text
	EffectiveDate *string
}

type receivableCollectionCanonical struct {
	ReceivableAccount string
	Collection        ReceivableCollectionInput
}

type receivableLendingCanonical struct {
	ReceivableAccount string
	Lending           ReceivableLendingInput
}

func normalizeReceivableCollectionInput(input *ReceivableCollectionInput, exponent int) error {
	account := ParseID(input.AccountID)
	if !account.Valid {
		return ValidationError("accountId")
	}
	input.AccountID = account.String()
	principal, err := money.Parse(input.Principal, exponent)
	if err != nil {
		return ValidationError("principal")
	}
	interest, err := money.Parse(input.Interest, exponent)
	if err != nil {
		return ValidationError("interest")
	}
	total := principal + interest
	if total < 1 || total > money.MaxPostingMinor {
		return ValidationError("principal")
	}
	input.Principal = money.Format(principal, exponent)
	input.Interest = money.Format(interest, exponent)
	if input.CategoryID != nil {
		category := ParseID(*input.CategoryID)
		if !category.Valid {
			return ValidationError("categoryId")
		}
		value := category.String()
		input.CategoryID = &value
	}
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

func prepareReceivableCollection(input ReceivableCollectionInput, exponent int) (receivableCollectionValues, ReceivableCollectionInput, error) {
	normalized := input
	if err := normalizeReceivableCollectionInput(&normalized, exponent); err != nil {
		return receivableCollectionValues{}, ReceivableCollectionInput{}, err
	}
	principal, _ := money.Parse(normalized.Principal, exponent)
	interest, _ := money.Parse(normalized.Interest, exponent)
	values := receivableCollectionValues{
		Asset: ParseID(normalized.AccountID), Principal: principal, Interest: interest,
		EffectiveDate: normalized.EffectiveDate,
	}
	if normalized.CategoryID != nil {
		values.Category = ParseID(*normalized.CategoryID)
	}
	if normalized.Description != nil {
		values.Description = pgtype.Text{String: *normalized.Description, Valid: true}
	}
	return values, normalized, nil
}

func normalizeReceivableLendingInput(input *ReceivableLendingInput, exponent int) error {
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

func prepareReceivableLending(input ReceivableLendingInput, exponent int) (receivableLendingValues, ReceivableLendingInput, error) {
	normalized := input
	if err := normalizeReceivableLendingInput(&normalized, exponent); err != nil {
		return receivableLendingValues{}, ReceivableLendingInput{}, err
	}
	amount, _ := money.Parse(normalized.Amount, exponent)
	values := receivableLendingValues{
		Source: ParseID(normalized.AccountID), Amount: amount, EffectiveDate: normalized.EffectiveDate,
	}
	if normalized.Description != nil {
		values.Description = pgtype.Text{String: *normalized.Description, Valid: true}
	}
	return values, normalized, nil
}

func mapReceivableCollectionError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102", "AM109":
			return ValidationError("principal")
		case "AM104", "AM105", "AM106", "AM113":
			return ValidationError("accountId")
		case "AM107":
			return spaces.ErrSpaceNotFound
		case "AM111":
			return ValidationError("effectiveDate")
		case "AM114":
			return ValidationError("categoryId")
		case "AM115":
			return ValidationError("description")
		case "AM117":
			return posting.ErrInsufficientCash
		case "AM122":
			return ErrReceivableOverpayment
		case "40P01", "40001", "55P03":
			return posting.ErrTransientConflict
		}
	}
	return posting.MapError(err)
}

func validateReceivableAccount(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, receivableAccountID pgtype.UUID) error {
	if !receivableAccountID.Valid {
		return spaces.ErrSpaceNotFound
	}
	account, err := repository.FindSpaceFinancialAccount(ctx, tx, space, receivableAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	if account.Kind != "RECEIVABLE" || account.Status != "ACTIVE" {
		return ValidationError("accountId")
	}
	return nil
}

func validateReceivableAssetAccount(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, assetAccountID, receivableAccountID pgtype.UUID) error {
	if !assetAccountID.Valid || assetAccountID == receivableAccountID {
		return ValidationError("accountId")
	}
	account, err := repository.FindSpaceFinancialAccount(ctx, tx, space, assetAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	if account.Status != "ACTIVE" || account.LedgerClass != "ASSET" || account.Kind == "RECEIVABLE" {
		return ValidationError("accountId")
	}
	return nil
}

func validateReceivableCategory(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, categoryID pgtype.UUID) error {
	if !categoryID.Valid {
		return nil
	}
	category, err := repository.FindSpaceCategory(ctx, tx, space, categoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	if category.Kind != "INCOME" || !category.Active {
		return ValidationError("categoryId")
	}
	return nil
}

func executeReceivableCollection(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, receivableAccountID pgtype.UUID, values receivableCollectionValues, date pgtype.Date) (pgtype.UUID, error) {
	if err := validateReceivableAccount(ctx, tx, space, receivableAccountID); err != nil {
		return pgtype.UUID{}, err
	}
	if err := validateReceivableAssetAccount(ctx, tx, space, values.Asset, receivableAccountID); err != nil {
		return pgtype.UUID{}, err
	}
	if err := validateReceivableCategory(ctx, tx, space, values.Category); err != nil {
		return pgtype.UUID{}, err
	}
	row, err := repository.RecordReceivableCollection(ctx, tx, space, repository.RecordReceivableCollectionParams{
		ReceivableAccountID: receivableAccountID, AssetAccountID: values.Asset,
		Principal: values.Principal, Interest: values.Interest,
		CategoryPublicID: values.Category, Description: values.Description, EffectiveDate: date,
	})
	if err != nil {
		return pgtype.UUID{}, mapReceivableCollectionError(err)
	}
	return row.TransactionPublicID, nil
}

func executeReceivableLending(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, receivableAccountID pgtype.UUID, values receivableLendingValues, date pgtype.Date) (pgtype.UUID, error) {
	if err := validateReceivableAccount(ctx, tx, space, receivableAccountID); err != nil {
		return pgtype.UUID{}, err
	}
	if err := validateReceivableAssetAccount(ctx, tx, space, values.Source, receivableAccountID); err != nil {
		return pgtype.UUID{}, err
	}
	row, err := repository.RecordMovement(ctx, tx, space, repository.NewMovement{
		Kind: "TRANSFER", Account: values.Source, CounterAccount: receivableAccountID,
		Amount: values.Amount, Description: values.Description, Date: date,
	})
	if err != nil {
		return pgtype.UUID{}, mapPostingError(err)
	}
	return row, nil
}

func (s *Movements) RecordReceivableCollection(ctx context.Context, space spaces.AuthorizedSpace, receivableAccountID pgtype.UUID, key string, input ReceivableCollectionInput) (Movement, error) {
	if !receivableAccountID.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	return s.write(ctx, space, key, "financial_transaction.receivable_collection", audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			values, normalized, err := prepareReceivableCollection(input, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{
				canonical: receivableCollectionCanonical{ReceivableAccount: receivableAccountID.String(), Collection: normalized},
				run: func() (pgtype.UUID, error) {
					date, err := effectiveLoanDate(normalized.EffectiveDate, today)
					if err != nil {
						return pgtype.UUID{}, err
					}
					return executeReceivableCollection(ctx, tx, space, receivableAccountID, values, date)
				},
			}, nil
		})
}

func (s *Movements) RecordReceivableLending(ctx context.Context, space spaces.AuthorizedSpace, receivableAccountID pgtype.UUID, key string, input ReceivableLendingInput) (Movement, error) {
	if !receivableAccountID.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	return s.write(ctx, space, key, "financial_transaction.receivable_lending", audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			values, normalized, err := prepareReceivableLending(input, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{
				canonical: receivableLendingCanonical{ReceivableAccount: receivableAccountID.String(), Lending: normalized},
				run: func() (pgtype.UUID, error) {
					date, err := effectiveLoanDate(normalized.EffectiveDate, today)
					if err != nil {
						return pgtype.UUID{}, err
					}
					return executeReceivableLending(ctx, tx, space, receivableAccountID, values, date)
				},
			}, nil
		})
}
