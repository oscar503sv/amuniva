package ledger

import (
	"context"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/infra/requestid"
	"github.com/oscar503sv/amuniva/backend/internal/ledger/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

var ErrOpeningBalanceNotEditable = errors.New("opening balance is not editable")

func (s *Accounts) CorrectOpeningBalance(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key, input string) (Account, error) {
	if !CanAccessAccounts(space) || !id.Valid {
		return Account{}, ErrAccountNotFound
	}
	if !ValidIdempotencyKey(key) {
		return Account{}, ValidationError("Idempotency-Key")
	}
	for {
		account, err := s.correctOpeningBalance(ctx, space, id, key, input)
		if !errors.Is(err, idempotency.ErrPurged) {
			return account, posting.MapTransientConflict(err)
		}
		if err := ctx.Err(); err != nil {
			return Account{}, err
		}
	}
}

func (s *Accounts) correctOpeningBalance(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key, input string) (Account, error) {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return Account{}, err
	}
	if _, err := repository.LockAccount(ctx, tx, space, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Account{}, ErrAccountNotFound
		}
		return Account{}, err
	}
	exponent, err := repository.CurrencyExponent(ctx, tx, currency)
	if err != nil {
		return Account{}, err
	}
	amount, err := money.Parse(input, exponent)
	if err != nil {
		return Account{}, ValidationError("openingBalance")
	}
	hash := sha256.Sum256([]byte(space.SpaceID().String() + "/" + id.String() + "/" + money.Format(amount, exponent)))
	const operation, resource, status = "financial_account.correct_opening_balance", "FINANCIAL_ACCOUNT", 200
	reservation, replayID, err := idempotency.Reserve(ctx, tx, space.ActorUserID(), operation, resource, key, hash[:], status)
	if err != nil {
		return Account{}, err
	}
	if !replayID.Valid {
		err := repository.CorrectOpeningBalance(ctx, tx, space, id, amount, requestid.FromContext(ctx))
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				switch pgErr.Code {
				case "AM107":
					return Account{}, ErrAccountNotFound
				case "AM118":
					return Account{}, ErrOpeningBalanceNotEditable
				case "AM102", "AM109":
					return Account{}, ValidationError("openingBalance")
				}
			}
			return Account{}, posting.MapError(err)
		}
		if err := idempotency.Complete(ctx, tx, space.ActorUserID(), resource, reservation, id, status); err != nil {
			return Account{}, err
		}
	} else if replayID != id {
		return Account{}, errors.New("invalid opening balance correction replay account")
	}

	account, err := s.getAccount(ctx, tx, space, id)
	if err != nil {
		return Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return account, nil
}
