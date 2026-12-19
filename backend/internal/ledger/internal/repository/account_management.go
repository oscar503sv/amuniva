package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/dbgen"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type LockedAccount = dbgen.LockUserFinancialAccountRow

func LockAccount(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID) (LockedAccount, error) {
	return dbgen.New(tx).LockUserFinancialAccount(ctx, dbgen.LockUserFinancialAccountParams{SpaceID: space.SpaceID(), ID: id})
}

type AccountUpdate struct {
	Name, Status pgtype.Text
	Overview     pgtype.Bool
	Card         dbgen.UpdateUserCreditCardParams
}

func UpdateAccount(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, account LockedAccount, update AccountUpdate) error {
	q := dbgen.New(tx)
	if err := q.UpdateUserFinancialAccount(ctx, dbgen.UpdateUserFinancialAccountParams{
		SpaceID: space.SpaceID(), ID: id, Name: update.Name, Status: update.Status, IncludeInOverview: update.Overview,
	}); err != nil {
		return err
	}
	if update.Name.Valid || update.Status.Valid {
		count, err := q.UpdateUserLedgerAccount(ctx, dbgen.UpdateUserLedgerAccountParams{
			SpaceID: space.SpaceID(), ID: account.LedgerAccountID, Name: update.Name, Status: update.Status,
		})
		if err != nil {
			return err
		}
		if count != 1 {
			return errors.New("missing user ledger account")
		}
	}
	if update.Card.SetLimit || update.Card.SetStatement || update.Card.SetDue || update.Card.CardColor.Valid {
		update.Card.FinancialAccountID = id
		count, err := q.UpdateUserCreditCard(ctx, update.Card)
		if err != nil {
			return err
		}
		if count != 1 {
			return errors.New("missing credit card details")
		}
	}
	return nil
}
