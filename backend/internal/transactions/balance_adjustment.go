package transactions

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

var (
	ErrTransientAdjustmentConflict  = posting.ErrTransientConflict
	ErrAdjustmentAccountArchived    = errors.New("adjustment account is archived")
	ErrBalanceUnchanged             = errors.New("balance is unchanged")
	ErrBalanceAdjustmentUnavailable = errors.New("account has no visible movements")
)

type BalanceAdjustment struct {
	ActualBalance string  `json:"actualBalance"`
	EffectiveDate *string `json:"effectiveDate"`
	Note          *string `json:"note"`
}

type balanceAdjustmentCommand struct {
	Account       pgtype.UUID
	ActualBalance int64
	EffectiveDate string // An omitted date stays omitted in the idempotency hash.
	Note          pgtype.Text
}

func parseActualBalance(raw string, exponent int) (int64, error) {
	unsigned, negative := strings.CutPrefix(raw, "-")
	whole, fraction, decimal := strings.Cut(unsigned, ".")
	if exponent < 0 || exponent > 4 || whole == "" || len(fraction) > exponent || (decimal && fraction == "") {
		return 0, ValidationError("actualBalance")
	}
	digits := whole + fraction
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, ValidationError("actualBalance")
		}
	}
	digits += strings.Repeat("0", exponent-len(fraction))
	if negative {
		digits = "-" + digits
	}
	amount, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, ValidationError("actualBalance")
	}
	return amount, nil
}

func validateAdjustment(account pgtype.UUID, input BalanceAdjustment, exponent int) (balanceAdjustmentCommand, error) {
	command := balanceAdjustmentCommand{Account: account}
	amount, err := parseActualBalance(input.ActualBalance, exponent)
	if err != nil {
		return command, err
	}
	command.ActualBalance = amount
	if input.EffectiveDate != nil {
		day := *input.EffectiveDate
		if _, valid := ParseFilterDate(day); !valid || day < "1970-01-01" {
			return command, ValidationError("effectiveDate")
		}
		command.EffectiveDate = day
	}
	if input.Note != nil {
		command.Note, err = validateDescription(*input.Note)
		if err != nil {
			return command, ValidationError("note")
		}
	}
	return command, nil
}

func (s *Movements) AdjustBalance(ctx context.Context, space spaces.AuthorizedSpace, account pgtype.UUID, key string, input BalanceAdjustment) (Movement, error) {
	if !account.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	result, err := s.write(ctx, space, key, "financial_transaction.adjust_balance", audit.ActionFinancialTransactionBalanceAdjusted,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exists, err := repository.AdjustmentAccountExists(ctx, tx, space, account)
			if err != nil {
				return writeCommand{}, err
			}
			if !exists {
				return writeCommand{}, spaces.ErrSpaceNotFound
			}
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			command, err := validateAdjustment(account, input, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			return writeCommand{canonical: command, run: func() (pgtype.UUID, error) {
				date := command.EffectiveDate
				if date == "" {
					date = today
				}
				if err := validateNotFuture(date, today); err != nil {
					return pgtype.UUID{}, err
				}
				day, _ := ParseFilterDate(date)
				id, err := repository.AdjustBalance(ctx, tx, space, account, command.ActualBalance, day, command.Note)
				return id, mapAdjustmentError(err)
			}}, nil
		})
	return result, mapAdjustmentRetryError(err)
}

func mapAdjustmentError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "AM102", "AM109":
			return ValidationError("actualBalance")
		case "AM106":
			return ErrAdjustmentAccountArchived
		case "AM119":
			return ErrBalanceAdjustmentUnavailable
		case "AM120":
			return ErrBalanceUnchanged
		}
	}
	return err
}

func mapAdjustmentRetryError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "40P01", "40001", "55P03":
			return posting.ErrTransientConflict
		}
	}
	return err
}
