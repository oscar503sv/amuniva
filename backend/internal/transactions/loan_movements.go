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

type LoanPaymentInput struct {
	AccountID     string  `json:"accountId"`
	Principal     string  `json:"principal"`
	Interest      string  `json:"interest"`
	Fees          string  `json:"fees"`
	CategoryID    *string `json:"categoryId"`
	EffectiveDate *string `json:"effectiveDate"`
	Description   *string `json:"description"`
}

type LoanDisbursementInput struct {
	AccountID     string  `json:"accountId"`
	Amount        string  `json:"amount"`
	EffectiveDate *string `json:"effectiveDate"`
	Description   *string `json:"description"`
}

type loanPaymentValues struct {
	Asset         pgtype.UUID
	Principal     int64
	Interest      int64
	Fees          int64
	Category      pgtype.UUID
	Description   pgtype.Text
	EffectiveDate *string
}

type loanDisbursementValues struct {
	Asset         pgtype.UUID
	Amount        int64
	Description   pgtype.Text
	EffectiveDate *string
}

type loanPaymentCanonical struct {
	LoanAccount string
	Payment     LoanPaymentInput
}

type loanDisbursementCanonical struct {
	LoanAccount  string
	Disbursement LoanDisbursementInput
}

func normalizeLoanPaymentInput(input *LoanPaymentInput, exponent int) error {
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
	fees, err := money.Parse(input.Fees, exponent)
	if err != nil {
		return ValidationError("fees")
	}
	total := principal + interest + fees
	if total < 1 || total > money.MaxPostingMinor {
		return ValidationError("principal")
	}
	input.Principal = money.Format(principal, exponent)
	input.Interest = money.Format(interest, exponent)
	input.Fees = money.Format(fees, exponent)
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

func normalizeLoanEffectiveDate(raw string) error {
	if raw < "1970-01-01" {
		return ValidationError("effectiveDate")
	}
	if _, valid := ParseFilterDate(raw); !valid {
		return ValidationError("effectiveDate")
	}
	return nil
}

func prepareLoanPayment(input LoanPaymentInput, exponent int) (loanPaymentValues, LoanPaymentInput, error) {
	normalized := input
	if err := normalizeLoanPaymentInput(&normalized, exponent); err != nil {
		return loanPaymentValues{}, LoanPaymentInput{}, err
	}
	principal, _ := money.Parse(normalized.Principal, exponent)
	interest, _ := money.Parse(normalized.Interest, exponent)
	fees, _ := money.Parse(normalized.Fees, exponent)
	values := loanPaymentValues{
		Asset: ParseID(normalized.AccountID), Principal: principal, Interest: interest, Fees: fees,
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

func normalizeLoanDisbursementInput(input *LoanDisbursementInput, exponent int) error {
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

func prepareLoanDisbursement(input LoanDisbursementInput, exponent int) (loanDisbursementValues, LoanDisbursementInput, error) {
	normalized := input
	if err := normalizeLoanDisbursementInput(&normalized, exponent); err != nil {
		return loanDisbursementValues{}, LoanDisbursementInput{}, err
	}
	amount, _ := money.Parse(normalized.Amount, exponent)
	values := loanDisbursementValues{
		Asset: ParseID(normalized.AccountID), Amount: amount, EffectiveDate: normalized.EffectiveDate,
	}
	if normalized.Description != nil {
		values.Description = pgtype.Text{String: *normalized.Description, Valid: true}
	}
	return values, normalized, nil
}

func effectiveLoanDate(value *string, today string) (pgtype.Date, error) {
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

func mapLoanMovementError(err error) error {
	if err == nil {
		return nil
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102", "AM109":
			return ValidationError("amount")
		case "AM104", "AM105", "AM106", "AM113":
			return ValidationError("accountId")
		case "AM107":
			return spaces.ErrSpaceNotFound
		case "AM108":
			return ErrAlreadyReversed
		case "AM111":
			return ValidationError("effectiveDate")
		case "AM114":
			return ValidationError("categoryId")
		case "AM115":
			return ValidationError("description")
		case "40P01", "40001", "55P03":
			return posting.ErrTransientConflict
		}
	}
	return posting.MapError(err)
}

func validateLoanMovementAccounts(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, loanAccountID, assetAccountID pgtype.UUID) error {
	if !loanAccountID.Valid || !assetAccountID.Valid {
		return spaces.ErrSpaceNotFound
	}
	loanAccount, err := repository.FindSpaceFinancialAccount(ctx, tx, space, loanAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	if loanAccount.Kind != "LOAN" && loanAccount.Kind != "INFORMAL_DEBT" {
		return ValidationError("loanAccountId")
	}
	if loanAccount.Status != "ACTIVE" {
		return ValidationError("loanAccountId")
	}
	if assetAccountID == loanAccountID {
		return ValidationError("accountId")
	}
	assetAccount, err := repository.FindSpaceFinancialAccount(ctx, tx, space, assetAccountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	if assetAccount.Status != "ACTIVE" || assetAccount.LedgerClass != "ASSET" || assetAccount.Kind == "RECEIVABLE" {
		return ValidationError("accountId")
	}
	return nil
}

func validateLoanCategory(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, categoryID pgtype.UUID) error {
	if !categoryID.Valid {
		return nil
	}
	category, err := repository.FindSpaceCategoryForLoanPayment(ctx, tx, space, categoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	if err != nil {
		return err
	}
	if category.Kind != "EXPENSE" || !category.Active {
		return ValidationError("categoryId")
	}
	return nil
}

func executeLoanPayment(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, loanAccountID pgtype.UUID, values loanPaymentValues, date pgtype.Date) (pgtype.UUID, error) {
	if err := validateLoanMovementAccounts(ctx, tx, space, loanAccountID, values.Asset); err != nil {
		return pgtype.UUID{}, err
	}
	if err := validateLoanCategory(ctx, tx, space, values.Category); err != nil {
		return pgtype.UUID{}, err
	}
	row, err := repository.RecordLoanMovement(ctx, tx, space, repository.RecordLoanMovementParams{
		Kind: "LOAN_PAYMENT", AssetAccountID: values.Asset, LoanAccountID: loanAccountID,
		Principal: values.Principal, Interest: values.Interest, Fees: values.Fees,
		CategoryPublicID: values.Category, Description: values.Description, EffectiveDate: date,
	})
	if err != nil {
		return pgtype.UUID{}, mapLoanMovementError(err)
	}
	return row.TransactionPublicID, nil
}

func executeLoanDisbursement(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, loanAccountID pgtype.UUID, values loanDisbursementValues, date pgtype.Date) (pgtype.UUID, error) {
	if err := validateLoanMovementAccounts(ctx, tx, space, loanAccountID, values.Asset); err != nil {
		return pgtype.UUID{}, err
	}
	row, err := repository.RecordLoanMovement(ctx, tx, space, repository.RecordLoanMovementParams{
		Kind: "LOAN_DISBURSEMENT", AssetAccountID: values.Asset, LoanAccountID: loanAccountID,
		Principal: values.Amount, Interest: 0, Fees: 0, Description: values.Description, EffectiveDate: date,
	})
	if err != nil {
		return pgtype.UUID{}, mapLoanMovementError(err)
	}
	return row.TransactionPublicID, nil
}

func (s *Movements) RecordLoanPayment(ctx context.Context, space spaces.AuthorizedSpace, loanAccountID pgtype.UUID, key string, input LoanPaymentInput) (Movement, error) {
	if !loanAccountID.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	return s.write(ctx, space, key, "financial_transaction.loan_payment", audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			values, normalized, err := prepareLoanPayment(input, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{
				canonical: loanPaymentCanonical{LoanAccount: loanAccountID.String(), Payment: normalized},
				run: func() (pgtype.UUID, error) {
					date, err := effectiveLoanDate(normalized.EffectiveDate, today)
					if err != nil {
						return pgtype.UUID{}, err
					}
					return executeLoanPayment(ctx, tx, space, loanAccountID, values, date)
				},
			}, nil
		})
}

func (s *Movements) RecordLoanDisbursement(ctx context.Context, space spaces.AuthorizedSpace, loanAccountID pgtype.UUID, key string, input LoanDisbursementInput) (Movement, error) {
	if !loanAccountID.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	return s.write(ctx, space, key, "financial_transaction.loan_disbursement", audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			values, normalized, err := prepareLoanDisbursement(input, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{
				canonical: loanDisbursementCanonical{LoanAccount: loanAccountID.String(), Disbursement: normalized},
				run: func() (pgtype.UUID, error) {
					date, err := effectiveLoanDate(normalized.EffectiveDate, today)
					if err != nil {
						return pgtype.UUID{}, err
					}
					return executeLoanDisbursement(ctx, tx, space, loanAccountID, values, date)
				},
			}, nil
		})
}

// NormalizeLoanPaymentInput canonicalizes the request for idempotency hashing
// and reuses the same validation as the loan payment endpoint.
func NormalizeLoanPaymentInput(input *LoanPaymentInput, exponent int) error {
	return normalizeLoanPaymentInput(input, exponent)
}

// RecordLoanPaymentForOccurrence posts a LOAN_PAYMENT and audits it inside
// the caller's transaction. The caller owns ownership checks and idempotency.
func RecordLoanPaymentForOccurrence(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, exponent int, today string, loanAccountID pgtype.UUID, input LoanPaymentInput) (int64, pgtype.UUID, error) {
	values, normalized, err := prepareLoanPayment(input, exponent)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	date, err := effectiveLoanDate(normalized.EffectiveDate, today)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	publicID, err := executeLoanPayment(ctx, tx, space, loanAccountID, values, date)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	internalID, kind, err := repository.LockMovementForObligation(ctx, tx, space, publicID)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	if kind != string(MovementLoanPayment) {
		return 0, pgtype.UUID{}, errors.New("unexpected loan payment movement kind")
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: publicID,
		ResourceType: audit.ResourceFinancialTransaction, Action: audit.ActionFinancialTransactionRecorded,
	}); err != nil {
		return 0, pgtype.UUID{}, err
	}
	return internalID, publicID, nil
}
