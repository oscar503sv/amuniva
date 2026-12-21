package repository

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type AccountRow = dbgen.GetUserFinancialAccountRow

func GetAccount(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (AccountRow, error) {
	return dbgen.New(db).GetUserFinancialAccount(ctx, dbgen.GetUserFinancialAccountParams{
		SpaceID: space.SpaceID(), ActorID: space.ActorUserID(), ID: id,
	})
}

func FindActiveCardPaymentObligation(ctx context.Context, db DB, space spaces.AuthorizedSpace, cardID pgtype.UUID) (pgtype.UUID, error) {
	return dbgen.New(db).GetActiveCardPaymentObligation(ctx, dbgen.GetActiveCardPaymentObligationParams{
		SpaceID: space.SpaceID(), CardAccountID: cardID,
	})
}

func ListAccounts(ctx context.Context, db DB, space spaces.AuthorizedSpace, status string) ([]AccountRow, error) {
	rows, err := dbgen.New(db).ListUserFinancialAccounts(ctx, dbgen.ListUserFinancialAccountsParams{
		SpaceID: space.SpaceID(), ActorID: space.ActorUserID(), StatusFilter: status,
	})
	result := make([]AccountRow, len(rows))
	for i, row := range rows {
		result[i] = AccountRow(row)
	}
	return result, err
}

func CurrencyExponent(ctx context.Context, tx pgx.Tx, currency string) (int, error) {
	exponent, err := dbgen.New(tx).GetCurrencyExponent(ctx, currency)
	return int(exponent), err
}

type LoanDetailsInsert struct {
	Creditor         string
	OriginalMinor    int64
	AnnualRateE4     *int32
	TermMonths       *int16
	InstallmentMinor *int64
	PaymentDay       *int16
	StartDate        *pgtype.Date
}

type ReceivableDetailsInsert struct {
	Debtor        string
	OriginalMinor int64
	ExpectedDate  *pgtype.Date
	Note          *pgtype.Text
}

type AccountInsert struct {
	Currency, Name, Kind, Class string
	Color                       string
	Overview                    bool
	Opening                     int64
	Limit                       *int64
	Statement                   *int16
	Due                         *int16
	Loan                        *LoanDetailsInsert
	Receivable                  *ReceivableDetailsInsert
	SourceAccountID             *pgtype.UUID
	DisbursementAccountID       *pgtype.UUID
}

func CreateLoanDetails(ctx context.Context, q *dbgen.Queries, space spaces.AuthorizedSpace, id pgtype.UUID, kind string, input LoanDetailsInsert) error {
	params := dbgen.CreateLoanDetailsParams{
		FinancialAccountID: id, SpaceID: space.SpaceID(), AccountKind: kind,
		Creditor: input.Creditor, OriginalMinor: input.OriginalMinor,
	}
	if input.AnnualRateE4 != nil {
		params.AnnualRateE4 = pgtype.Int4{Int32: *input.AnnualRateE4, Valid: true}
	}
	if input.TermMonths != nil {
		params.TermMonths = pgtype.Int2{Int16: *input.TermMonths, Valid: true}
	}
	if input.InstallmentMinor != nil {
		params.InstallmentMinor = pgtype.Int8{Int64: *input.InstallmentMinor, Valid: true}
	}
	if input.PaymentDay != nil {
		params.PaymentDay = pgtype.Int2{Int16: *input.PaymentDay, Valid: true}
	}
	if input.StartDate != nil {
		params.StartDate = *input.StartDate
	}
	return q.CreateLoanDetails(ctx, params)
}

func CreateReceivableDetails(ctx context.Context, q *dbgen.Queries, space spaces.AuthorizedSpace, id pgtype.UUID, input ReceivableDetailsInsert) error {
	params := dbgen.CreateReceivableDetailsParams{
		FinancialAccountID: id, SpaceID: space.SpaceID(), AccountKind: "RECEIVABLE",
		Debtor: input.Debtor, OriginalMinor: input.OriginalMinor,
	}
	if input.ExpectedDate != nil {
		params.ExpectedDate = *input.ExpectedDate
	}
	if input.Note != nil {
		params.Note = *input.Note
	}
	return q.CreateReceivableDetails(ctx, params)
}

func InsertAccount(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, input AccountInsert) (pgtype.UUID, error) {
	q := dbgen.New(tx)
	ledgerID, err := q.CreateUserLedgerAccount(ctx, dbgen.CreateUserLedgerAccountParams{
		SpaceID: space.SpaceID(), CurrencyCode: input.Currency, Name: input.Name, Class: input.Class,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	id, err := q.CreateFinancialAccount(ctx, dbgen.CreateFinancialAccountParams{
		SpaceID: space.SpaceID(), CurrencyCode: input.Currency, LedgerAccountID: ledgerID,
		LedgerClass: input.Class, Name: input.Name, Kind: input.Kind, IncludeInOverview: input.Overview,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	if input.Kind == "CREDIT_CARD" {
		card := dbgen.CreateCreditCardDetailsParams{FinancialAccountID: id, CardColor: input.Color}
		if input.Limit != nil {
			card.CreditLimitMinor = pgtype.Int8{Int64: *input.Limit, Valid: true}
		}
		if input.Statement != nil {
			card.StatementDay = pgtype.Int2{Int16: *input.Statement, Valid: true}
		}
		if input.Due != nil {
			card.DueDay = pgtype.Int2{Int16: *input.Due, Valid: true}
		}
		if err := q.CreateCreditCardDetails(ctx, card); err != nil {
			return pgtype.UUID{}, err
		}
	}
	if input.Loan != nil {
		if err := CreateLoanDetails(ctx, q, space, id, input.Kind, *input.Loan); err != nil {
			return pgtype.UUID{}, err
		}
	}
	if input.Receivable != nil {
		if err := CreateReceivableDetails(ctx, q, space, id, *input.Receivable); err != nil {
			return pgtype.UUID{}, err
		}
	}
	if input.Opening != 0 {
		err = q.PostFinancialAccountOpening(ctx, dbgen.PostFinancialAccountOpeningParams{
			SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), AccountID: id, Amount: input.Opening,
		})
	}
	return id, err
}

const (
	accountCreateOperation = "financial_account.create"
	accountResource        = "FINANCIAL_ACCOUNT"
)

func ReserveAccountCreation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, key string, hash []byte) (int64, pgtype.UUID, error) {
	return idempotency.Reserve(ctx, tx, space.ActorUserID(), accountCreateOperation, accountResource, key, hash, 201)
}

func CompleteAccountCreation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, reservation int64, id pgtype.UUID) error {
	return idempotency.Complete(ctx, tx, space.ActorUserID(), accountResource, reservation, id, 201)
}

func CorrectOpeningBalance(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, amount int64, requestID string) error {
	return dbgen.New(tx).CorrectFinancialAccountOpening(ctx, dbgen.CorrectFinancialAccountOpeningParams{
		SpaceID: space.SpaceID(), ActorUserID: space.ActorUserID(), AccountID: id, Amount: amount, RequestID: requestID,
	})
}
