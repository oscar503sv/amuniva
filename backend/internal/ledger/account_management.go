package ledger

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/ledger/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/skins"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

// NullableChange distinguishes an omitted field from a field explicitly cleared.
type NullableChange[T any] struct {
	Set   bool
	Value *T
}

type AccountPatch struct {
	Name              *string
	IncludeInOverview *bool
	CreditLimit       NullableChange[string]
	StatementDay      NullableChange[int16]
	DueDay            NullableChange[int16]
	CardColor         *string
}

var ErrAccountHasEarmarks = errors.New("account has active earmarks")

func (s *Accounts) Update(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, patch AccountPatch) (Account, error) {
	return s.mutate(ctx, space, id, patch, "")
}

func (s *Accounts) SetArchived(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, archived bool) (Account, error) {
	status := "ACTIVE"
	if archived {
		status = "ARCHIVED"
	}
	return s.mutate(ctx, space, id, AccountPatch{}, status)
}

func (s *Accounts) mutate(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, patch AccountPatch, status string) (_ Account, err error) {
	defer func() { err = posting.MapTransientConflict(err) }()
	if !CanAccessAccounts(space) || !id.Valid {
		return Account{}, ErrAccountNotFound
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return Account{}, err
	}
	account, err := repository.LockAccount(ctx, tx, space, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if status == account.Status {
		return s.getAccount(ctx, tx, space, id)
	}

	var update repository.AccountUpdate
	action := audit.ActionFinancialAccountUpdated
	switch status {
	case "ARCHIVED":
		current, err := repository.GetAccount(ctx, tx, space, id)
		if err != nil {
			return Account{}, err
		}
		if current.EarmarkedMinor > 0 {
			return Account{}, ErrAccountHasEarmarks
		}
		action = audit.ActionFinancialAccountArchived
	case "ACTIVE":
		if err := checkAccountIncrease(ctx, tx, space, account.Kind); err != nil {
			return Account{}, err
		}
		action = audit.ActionFinancialAccountReactivated
	default:
		update, err = validatePatch(ctx, tx, account.Kind, currency, patch)
		if err != nil {
			return Account{}, err
		}
		current, err := repository.GetAccount(ctx, tx, space, id)
		if err != nil {
			return Account{}, err
		}
		if !changesAccountMetadata(current, update) {
			return s.getAccount(ctx, tx, space, id)
		}
	}
	update.Status = pgtype.Text{String: status, Valid: status != ""}
	if err := repository.UpdateAccount(ctx, tx, space, id, account, update); err != nil {
		return Account{}, err
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
		Action: action, ResourceType: audit.ResourceFinancialAccount,
	}); err != nil {
		return Account{}, err
	}
	result, err := s.getAccount(ctx, tx, space, id)
	if err != nil {
		return Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return result, nil
}

func changesAccountMetadata(current repository.AccountRow, update repository.AccountUpdate) bool {
	card := update.Card
	return (update.Name.Valid && update.Name.String != current.Name) ||
		(update.Overview.Valid && update.Overview.Bool != current.IncludeInOverview) ||
		(card.CardColor.Valid && card.CardColor != current.CardColor) ||
		(card.SetLimit && card.CreditLimitMinor != current.CreditLimitMinor) ||
		(card.SetStatement && card.StatementDay != current.StatementDay) ||
		(card.SetDue && card.DueDay != current.DueDay)
}

func validatePatch(ctx context.Context, tx pgx.Tx, kind, currency string, patch AccountPatch) (repository.AccountUpdate, error) {
	var update repository.AccountUpdate
	hasCard := patch.CreditLimit.Set || patch.StatementDay.Set || patch.DueDay.Set || patch.CardColor != nil
	if patch.Name == nil && patch.IncludeInOverview == nil && !hasCard {
		return update, ValidationError("body")
	}
	if patch.Name != nil {
		name, ok := normalizeAccountName(*patch.Name)
		if !ok {
			return update, ValidationError("name")
		}
		update.Name = pgtype.Text{String: name, Valid: true}
	}
	if patch.IncludeInOverview != nil {
		update.Overview = pgtype.Bool{Bool: *patch.IncludeInOverview, Valid: true}
	}
	if !hasCard {
		return update, nil
	}
	if kind != "CREDIT_CARD" {
		return update, ValidationError("creditCard")
	}

	if patch.CardColor != nil {
		if !skins.Valid(*patch.CardColor) {
			return update, ValidationError("cardColor")
		}
		update.Card.CardColor = pgtype.Text{String: *patch.CardColor, Valid: true}
	}

	update.Card.SetLimit = patch.CreditLimit.Set
	if patch.CreditLimit.Set && patch.CreditLimit.Value != nil {
		exponent, err := repository.CurrencyExponent(ctx, tx, currency)
		if err != nil {
			return update, err
		}
		limit, err := money.Parse(*patch.CreditLimit.Value, exponent)
		if err != nil {
			return update, ValidationError("creditLimit")
		}
		update.Card.CreditLimitMinor = pgtype.Int8{Int64: limit, Valid: true}
	}

	update.Card.SetStatement = patch.StatementDay.Set
	if patch.StatementDay.Set && patch.StatementDay.Value != nil {
		if !validCardDay(patch.StatementDay.Value) {
			return update, ValidationError("statementDay")
		}
		update.Card.StatementDay = pgtype.Int2{Int16: *patch.StatementDay.Value, Valid: true}
	}
	update.Card.SetDue = patch.DueDay.Set
	if patch.DueDay.Set && patch.DueDay.Value != nil {
		if !validCardDay(patch.DueDay.Value) {
			return update, ValidationError("dueDay")
		}
		update.Card.DueDay = pgtype.Int2{Int16: *patch.DueDay.Value, Valid: true}
	}
	return update, nil
}
