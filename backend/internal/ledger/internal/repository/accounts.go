package repository

import (
	"bytes"
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type AccountRow = dbgen.GetUserFinancialAccountRow

func GetAccount(ctx context.Context, db DB, space spaces.AuthorizedSpace, id pgtype.UUID) (AccountRow, error) {
	return dbgen.New(db).GetUserFinancialAccount(ctx, dbgen.GetUserFinancialAccountParams{SpaceID: space.SpaceID(), ID: id})
}

func ListAccounts(ctx context.Context, db DB, space spaces.AuthorizedSpace) ([]AccountRow, error) {
	rows, err := dbgen.New(db).ListUserFinancialAccounts(ctx, space.SpaceID())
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

type AccountInsert struct {
	Currency, Name, Kind, Class string
	Overview                    bool
	Opening                     int64
	Limit                       *int64
	Statement                   *int16
	Due                         *int16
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
		card := dbgen.CreateCreditCardDetailsParams{FinancialAccountID: id}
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

var (
	ErrConflict = errors.New("idempotency key reused")
	ErrPurged   = errors.New("idempotency record purged during replay")
)

func ReserveAccountCreation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, key string, hash []byte) (int64, pgtype.UUID, error) {
	q := dbgen.New(tx)
	id, err := q.ReserveIdempotencyRecord(ctx, dbgen.ReserveIdempotencyRecordParams{
		ActorUserID: space.ActorUserID(), Operation: accountCreateOperation, IdempotencyKey: key, RequestHash: hash,
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, pgtype.UUID{}, err
	}
	record, err := q.GetIdempotencyRecord(ctx, dbgen.GetIdempotencyRecordParams{
		ActorUserID: space.ActorUserID(), Operation: accountCreateOperation, IdempotencyKey: key,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, pgtype.UUID{}, ErrPurged
	case err != nil:
		return 0, pgtype.UUID{}, err
	case !bytes.Equal(record.RequestHash, hash):
		return 0, pgtype.UUID{}, ErrConflict
	case !record.ResourcePublicID.Valid || record.ResourceType.String != accountResource || record.ResponseCode.Int16 != 201:
		return 0, pgtype.UUID{}, errors.New("invalid account creation replay reference")
	default:
		return 0, record.ResourcePublicID, nil
	}
}

func CompleteAccountCreation(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, reservation int64, id pgtype.UUID) error {
	count, err := dbgen.New(tx).CompleteIdempotencyRecord(ctx, dbgen.CompleteIdempotencyRecordParams{
		ResourceType: pgtype.Text{String: accountResource, Valid: true}, ResourcePublicID: id,
		ResponseCode: pgtype.Int2{Int16: 201, Valid: true}, ID: reservation, ActorUserID: space.ActorUserID(),
	})
	if err == nil && count != 1 {
		return errors.New("account creation reservation missing")
	}
	return err
}
