package planning

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

var ErrBudgetVersion = errors.New("household budget version conflict")

func insertHouseholdBudget(ctx context.Context, q *repository.Queries, home pgtype.UUID, period pgtype.Date, limit pgtype.Int8, copyPrevious bool) (pgtype.UUID, error) {
	var source pgtype.UUID
	if copyPrevious {
		previous, err := q.LockPreviousHouseholdBudget(ctx, repository.LockPreviousHouseholdBudgetParams{SpaceID: home, Period: period})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, err
		}
		source = previous.ID
		if !limit.Valid {
			limit = previous.TotalLimit
		}
	}
	id, err := q.CreateHouseholdBudget(ctx, repository.CreateHouseholdBudgetParams{SpaceID: home, Period: period, TotalLimit: limit})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrPeriodExists
	}
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err = q.SeedHouseholdCategories(ctx, home); err != nil {
		return pgtype.UUID{}, err
	}
	if source.Valid {
		err = q.CopyHouseholdAllocations(ctx, repository.CopyHouseholdAllocationsParams{SpaceID: home, SourceID: source, TargetID: id})
	}
	return id, err
}

type HouseholdEdit struct {
	ID, Version pgtype.UUID
}

func (s *Budgets) changeHousehold(ctx context.Context, space spaces.AuthorizedSpace, edit HouseholdEdit, action audit.Action, run func(*repository.Queries, string) (int64, error)) error {
	return withHousehold(ctx, s.db, space, true, func(tx pgx.Tx, currency string) error {
		q := repository.New(tx)
		version, err := q.HouseholdBudgetVersion(ctx, repository.HouseholdBudgetVersionParams{SpaceID: space.SpaceID(), ID: edit.ID})
		if err != nil {
			return notFound(err)
		}
		if !edit.Version.Valid || version != edit.Version {
			return ErrBudgetVersion
		}
		changed, err := run(q, currency)
		if err != nil || changed == 0 {
			return notFound(err)
		}
		if action != audit.ActionBudgetDeleted {
			if err = q.TouchHouseholdBudget(ctx, repository.TouchHouseholdBudgetParams{SpaceID: space.SpaceID(), ID: edit.ID}); err != nil {
				return err
			}
		}
		return record(ctx, tx, space, edit.ID, action)
	})
}

func (s *Budgets) UpdateHouseholdLimit(ctx context.Context, space spaces.AuthorizedSpace, edit HouseholdEdit, raw *string) error {
	return s.changeHousehold(ctx, space, edit, audit.ActionBudgetLimitUpdated, func(q *repository.Queries, currency string) (int64, error) {
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return 0, err
		}
		limit, err := parseLimit(raw, exponent)
		if err != nil {
			return 0, err
		}
		return q.UpdateHouseholdLimit(ctx, repository.UpdateHouseholdLimitParams{SpaceID: space.SpaceID(), ID: edit.ID, TotalLimit: limit})
	})
}

func (s *Budgets) DeleteHouseholdBudget(ctx context.Context, space spaces.AuthorizedSpace, edit HouseholdEdit) error {
	return s.changeHousehold(ctx, space, edit, audit.ActionBudgetDeleted, func(q *repository.Queries, _ string) (int64, error) {
		return 1, q.DeleteHouseholdBudget(ctx, repository.DeleteHouseholdBudgetParams{SpaceID: space.SpaceID(), ID: edit.ID})
	})
}

func (s *Budgets) PutHouseholdAllocation(ctx context.Context, space spaces.AuthorizedSpace, edit HouseholdEdit, category pgtype.UUID, raw string) error {
	return s.changeHousehold(ctx, space, edit, audit.ActionBudgetAllocationUpserted, func(q *repository.Queries, currency string) (int64, error) {
		if _, err := q.GetHouseholdCategory(ctx, repository.GetHouseholdCategoryParams{SpaceID: space.SpaceID(), ID: category}); err != nil {
			return 0, err
		}
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return 0, err
		}
		amount, err := positiveAmount(raw, exponent, "amount")
		if err != nil {
			return 0, err
		}
		return q.PutHouseholdAllocation(ctx, repository.PutHouseholdAllocationParams{SpaceID: space.SpaceID(), BudgetID: edit.ID, CategoryID: category, Amount: amount})
	})
}

func (s *Budgets) DeleteHouseholdAllocation(ctx context.Context, space spaces.AuthorizedSpace, edit HouseholdEdit, category pgtype.UUID) error {
	return s.changeHousehold(ctx, space, edit, audit.ActionBudgetAllocationDeleted, func(q *repository.Queries, _ string) (int64, error) {
		count, err := q.DeleteHouseholdAllocation(ctx, repository.DeleteHouseholdAllocationParams{SpaceID: space.SpaceID(), BudgetID: edit.ID, CategoryID: category})
		if err == nil && count == 0 {
			return 0, spaces.ErrSpaceNotFound
		}
		return count, err
	})
}

func (s *Budgets) ClassifyExpense(ctx context.Context, space spaces.AuthorizedSpace, edit HouseholdEdit, expense pgtype.UUID, raw *string) error {
	return s.changeHousehold(ctx, space, edit, audit.ActionBudgetExpenseClassified, func(q *repository.Queries, _ string) (int64, error) {
		id, err := q.GetHouseholdBudgetExpense(ctx, repository.GetHouseholdBudgetExpenseParams{SpaceID: space.SpaceID(), ID: edit.ID, PublicID: expense})
		if err != nil {
			return 0, err
		}
		if raw == nil {
			return q.DeleteHouseholdExpenseCategory(ctx, repository.DeleteHouseholdExpenseCategoryParams{SpaceID: space.SpaceID(), ExpenseID: id})
		}
		category, err := q.GetHouseholdCategory(ctx, repository.GetHouseholdCategoryParams{SpaceID: space.SpaceID(), ID: ParseID(*raw)})
		if err != nil {
			return 0, err
		}
		return q.PutHouseholdExpenseCategory(ctx, repository.PutHouseholdExpenseCategoryParams{SpaceID: space.SpaceID(), ExpenseID: id, CategoryID: category})
	})
}
