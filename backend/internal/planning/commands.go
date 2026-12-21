package planning

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type CreateBudget struct {
	Period           string  `json:"period"`
	TotalLimit       *string `json:"totalLimit"`
	CopyFromPrevious bool    `json:"copyFromPrevious"`
}

func positiveAmount(raw string, exponent int16, field string) (int64, error) {
	amount, err := money.Parse(raw, int(exponent))
	if err != nil || amount <= 0 {
		return 0, ValidationError(field)
	}
	return amount, nil
}

func parseLimit(raw *string, exponent int16) (pgtype.Int8, error) {
	if raw == nil {
		return pgtype.Int8{}, nil
	}
	amount, err := positiveAmount(*raw, exponent, "totalLimit")
	return pgtype.Int8{Int64: amount, Valid: err == nil}, err
}

func (s *Budgets) Create(ctx context.Context, space spaces.AuthorizedSpace, key string, input CreateBudget) (Budget, error) {
	if !space.IsPersonalOwner() && !isHouseholdMember(space) {
		return Budget{}, spaces.ErrSpaceNotFound
	}
	if !idempotency.ValidKey(key) {
		return Budget{}, ValidationError("Idempotency-Key")
	}
	period, err := parseMonth(input.Period, "period")
	if err != nil {
		return Budget{}, err
	}
	for {
		result, err := s.createOnce(ctx, space, key, input, period)
		if !errors.Is(err, idempotency.ErrPurged) {
			return result, err
		}
		if err := ctx.Err(); err != nil {
			return Budget{}, err
		}
	}
}

func (s *Budgets) createOnce(ctx context.Context, space spaces.AuthorizedSpace, key string, input CreateBudget, period pgtype.Date) (Budget, error) {
	var result Budget
	err := withBudgetSpace(ctx, s.db, space, true, func(tx pgx.Tx, currency string) error {
		q := repository.New(tx)
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return err
		}
		limit, err := parseLimit(input.TotalLimit, exponent)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(struct {
			Space  string
			Period string
			Limit  pgtype.Int8
			Copy   bool
		}{space.SpaceID().String(), input.Period, limit, input.CopyFromPrevious})
		if err != nil {
			return err
		}
		hash := sha256.Sum256(payload)
		reservation, id, err := idempotency.Reserve(ctx, tx, space.ActorUserID(), "budget.create", string(audit.ResourceBudget), key, hash[:], 201)
		if err != nil {
			return err
		}
		if !id.Valid {
			id, err = s.insert(ctx, tx, space, currency, period, limit, input.CopyFromPrevious)
			if err != nil {
				return err
			}
			if err := record(ctx, tx, space, id, audit.ActionBudgetCreated); err != nil {
				return err
			}
			if err := idempotency.Complete(ctx, tx, space.ActorUserID(), string(audit.ResourceBudget), reservation, id, 201); err != nil {
				return err
			}
		}
		if space.Kind() == spaces.KindHousehold {
			row, err := q.GetHouseholdBudget(ctx, repository.GetHouseholdBudgetParams{SpaceID: space.SpaceID(), ID: id})
			if err != nil {
				return notFound(err)
			}
			result = budget(repository.Budget(row))
			return nil
		}
		row, err := q.GetBudget(ctx, repository.GetBudget{SpaceID: space.SpaceID(), ID: id})
		if err != nil {
			return notFound(err)
		}
		result = budget(row)
		return nil
	})
	return result, err
}

func (s *Budgets) insert(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, currency string, period pgtype.Date, limit pgtype.Int8, copyPrevious bool) (pgtype.UUID, error) {
	zone, err := identity.TimeZone(ctx, tx, space.ActorUserID())
	if err != nil {
		return pgtype.UUID{}, err
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return pgtype.UUID{}, err
	}
	local := s.now().In(location)
	currentMonth := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC)
	if period.Time.Before(currentMonth.AddDate(-5, 0, 0)) || period.Time.After(currentMonth.AddDate(1, 0, 0)) {
		return pgtype.UUID{}, ValidationError("period")
	}
	q := repository.New(tx)
	if space.Kind() == spaces.KindHousehold {
		return insertHouseholdBudget(ctx, q, space.SpaceID(), period, limit, copyPrevious)
	}
	var source pgtype.UUID
	if copyPrevious {
		previous, err := q.LockPreviousBudget(ctx, repository.LockPreviousBudget{SpaceID: space.SpaceID(), Period: period})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, err
		}
		source = previous.ID
		if !limit.Valid {
			limit = previous.TotalLimit
		}
	}
	id, err := q.CreateBudget(ctx, repository.CreateBudget{SpaceID: space.SpaceID(), CurrencyCode: currency, Period: period, TotalLimit: limit})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrPeriodExists
	}
	if err != nil {
		return pgtype.UUID{}, err
	}
	if source.Valid {
		err = q.CopyBudgetAllocations(ctx, repository.CopyBudgetAllocations{TargetID: id, SpaceID: space.SpaceID(), SourceID: source})
	}
	return id, err
}

func (s *Budgets) UpdateLimit(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, raw *string) error {
	return s.mutate(ctx, space, id, audit.ActionBudgetLimitUpdated, func(tx pgx.Tx, currency string) (bool, error) {
		q := repository.New(tx)
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return false, err
		}
		limit, err := parseLimit(raw, exponent)
		if err != nil {
			return false, err
		}
		count, err := q.UpdateBudgetLimit(ctx, repository.UpdateBudgetLimit{SpaceID: space.SpaceID(), ID: id, TotalLimit: limit})
		return count != 0, err
	})
}

func (s *Budgets) Delete(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) error {
	return s.mutate(ctx, space, id, audit.ActionBudgetDeleted, func(tx pgx.Tx, _ string) (bool, error) {
		return true, repository.New(tx).DeleteBudget(ctx, repository.DeleteBudget{SpaceID: space.SpaceID(), ID: id})
	})
}

func (s *Budgets) PutAllocation(ctx context.Context, space spaces.AuthorizedSpace, id, categoryID pgtype.UUID, raw string) error {
	return s.mutate(ctx, space, id, audit.ActionBudgetAllocationUpserted, func(tx pgx.Tx, currency string) (bool, error) {
		q := repository.New(tx)
		category, err := q.LockBudgetCategory(ctx, repository.LockBudgetCategory{SpaceID: space.SpaceID(), PublicID: categoryID})
		if err != nil {
			return false, notFound(err)
		}
		if category.Kind != "EXPENSE" {
			return false, ValidationError("categoryId")
		}
		old, err := q.GetBudgetAllocation(ctx, repository.GetBudgetAllocation{SpaceID: space.SpaceID(), BudgetID: id, CategoryID: category.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			if !category.Active {
				return false, ValidationError("categoryId")
			}
		} else if err != nil {
			return false, err
		}
		exponent, err := q.GetCurrencyExponent(ctx, currency)
		if err != nil {
			return false, err
		}
		amount, err := positiveAmount(raw, exponent, "amount")
		if err != nil || old == amount {
			return false, err
		}
		if err := q.UpsertBudgetAllocation(ctx, repository.UpsertBudgetAllocation{SpaceID: space.SpaceID(), BudgetID: id, CategoryID: category.ID, Amount: amount}); err != nil {
			return false, err
		}
		return true, q.TouchBudget(ctx, repository.TouchBudget{SpaceID: space.SpaceID(), ID: id})
	})
}

func (s *Budgets) DeleteAllocation(ctx context.Context, space spaces.AuthorizedSpace, id, categoryID pgtype.UUID) error {
	return s.mutate(ctx, space, id, audit.ActionBudgetAllocationDeleted, func(tx pgx.Tx, _ string) (bool, error) {
		q := repository.New(tx)
		category, err := q.LockBudgetCategory(ctx, repository.LockBudgetCategory{SpaceID: space.SpaceID(), PublicID: categoryID})
		if err != nil {
			return false, notFound(err)
		}
		count, err := q.DeleteBudgetAllocation(ctx, repository.DeleteBudgetAllocation{SpaceID: space.SpaceID(), BudgetID: id, CategoryID: category.ID})
		if err != nil {
			return false, err
		}
		if count == 0 {
			return false, spaces.ErrSpaceNotFound
		}
		return true, q.TouchBudget(ctx, repository.TouchBudget{SpaceID: space.SpaceID(), ID: id})
	})
}

func (s *Budgets) mutate(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, action audit.Action, run func(pgx.Tx, string) (bool, error)) error {
	if !id.Valid {
		return spaces.ErrSpaceNotFound
	}
	return withOwner(ctx, s.db, space, pgx.ReadCommitted, func(tx pgx.Tx, currency string) error {
		// Serialize all writes to the same budget, including cascading deletes and copies.
		if _, err := repository.New(tx).LockBudget(ctx, repository.LockBudget{SpaceID: space.SpaceID(), ID: id}); err != nil {
			return notFound(err)
		}
		changed, err := run(tx, currency)
		if err != nil || !changed {
			return err
		}
		return record(ctx, tx, space, id, action)
	})
}

func record(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, action audit.Action) error {
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
		ResourceType: audit.ResourceBudget, Action: action,
	})
}
