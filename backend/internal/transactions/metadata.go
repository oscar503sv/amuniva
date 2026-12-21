package transactions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

var ErrNotEditable = errors.New("transaction cannot be edited")

type MovementPatch struct {
	SetCategory bool
	CategoryID  *string
	Description *string
}

func (s *Movements) Update(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, patch MovementPatch) (_ Movement, err error) {
	defer func() { err = posting.MapTransientConflict(err) }()
	if !space.IsPersonalOwner() || !id.Valid {
		return Movement{}, spaces.ErrSpaceNotFound
	}
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Movement{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := space.LockPersonalOwner(ctx, tx); err != nil {
		return Movement{}, err
	}
	today, err := s.todayFor(ctx, tx, space)
	if err != nil {
		return Movement{}, err
	}
	row, err := getMovement(ctx, tx, space, id)
	if err != nil {
		return Movement{}, err
	}
	// The account references are immutable. Take their locks before the
	// movement lock, in the same order as reversal.
	accounts, err := repository.LockAccountPair(ctx, tx, space, row.PrimaryAccountID, row.OtherAccountID)
	if err != nil {
		return Movement{}, err
	}
	for _, account := range accounts {
		if account.Status != "ACTIVE" {
			return Movement{}, ErrNotEditable
		}
	}
	if err := repository.LockMovement(ctx, tx, space, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Movement{}, spaces.ErrSpaceNotFound
		}
		return Movement{}, err
	}
	// Read again under the lock so a reversal committed while waiting is visible.
	row, err = getMovement(ctx, tx, space, id)
	if err != nil {
		return Movement{}, err
	}
	if !MovementKind(row.Kind).Valid() || row.ReversedByPublicID.Valid {
		return Movement{}, ErrNotEditable
	}
	category, description, err := validateMetadata(ctx, tx, space, row.Kind, patch)
	if err != nil {
		return Movement{}, err
	}
	categoryChanged := patch.SetCategory && category != row.CategoryID
	descriptionChanged := description.Valid && description != row.Description
	if !categoryChanged && !descriptionChanged {
		return movement(row, today), nil
	}
	if err := repository.UpdateMetadata(ctx, tx, space, id, categoryChanged, category, description); err != nil {
		return Movement{}, err
	}
	action := audit.ActionFinancialTransactionDescriptionUpdated
	switch {
	case categoryChanged && descriptionChanged:
		action = audit.ActionFinancialTransactionCategoryAndDescriptionUpdated
	case categoryChanged:
		action = audit.ActionFinancialTransactionCategoryUpdated
	}
	if err := audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
		Action: action, ResourceType: audit.ResourceFinancialTransaction,
	}); err != nil {
		return Movement{}, err
	}
	row, err = getMovement(ctx, tx, space, id)
	if err != nil {
		return Movement{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Movement{}, err
	}
	return movement(row, today), nil
}

func validateMetadata(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, kind string, patch MovementPatch) (pgtype.Int8, pgtype.Text, error) {
	var category pgtype.Int8
	var description pgtype.Text
	if !patch.SetCategory && patch.Description == nil {
		return category, description, ValidationError("body")
	}
	if patch.SetCategory {
		if kind != string(MovementIncome) && kind != string(MovementExpense) {
			return category, description, ValidationError("categoryId")
		}
		if patch.CategoryID != nil {
			id := ParseID(*patch.CategoryID)
			if !id.Valid {
				return category, description, ValidationError("categoryId")
			}
			var err error
			category, err = repository.LockActiveCategory(ctx, tx, space, id, kind)
			if errors.Is(err, pgx.ErrNoRows) {
				return category, description, ValidationError("categoryId")
			}
			if err != nil {
				return category, description, err
			}
		}
	}
	if patch.Description != nil {
		var err error
		description, err = validateDescription(*patch.Description)
		return category, description, err
	}
	return category, description, nil
}
