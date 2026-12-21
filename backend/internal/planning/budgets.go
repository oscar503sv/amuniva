// Package planning manages personal and household monthly budgets.
package planning

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const monthFormat = "2006-01"

type ValidationError string

func (e ValidationError) Error() string { return "invalid budget field: " + string(e) }

var (
	ErrPeriodExists    = errors.New("budget period already exists")
	errSummaryOverflow = errors.New("budget summary exceeds monetary range")
)

type Budget struct {
	ID         string    `json:"id"`
	Period     string    `json:"period"`
	Currency   string    `json:"currency"`
	TotalLimit *string   `json:"totalLimit"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type Allocation struct {
	CategoryID string `json:"categoryId"`
	Allocated  string `json:"allocated"`
	Spent      string `json:"spent"`
	Available  string `json:"available"`
	Overspent  bool   `json:"overspent"`
}

type Spending struct {
	Spent string `json:"spent"`
}

type Totals struct {
	Allocated              string  `json:"allocated"`
	Spent                  string  `json:"spent"`
	Available              *string `json:"available"`
	AllocationsExceedTotal bool    `json:"allocationsExceedTotal"`
}

type Detail struct {
	Budget
	Allocations []Allocation `json:"allocations"`
	Unbudgeted  Spending     `json:"unbudgeted"`
	Totals      Totals       `json:"totals"`
}

type DB interface {
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type Budgets struct {
	db  DB
	now func() time.Time
}

func New(db DB, now func() time.Time) *Budgets {
	return &Budgets{db: db, now: now}
}

func ParseID(raw string) pgtype.UUID {
	var id pgtype.UUID
	if len(raw) != 36 || id.Scan(raw) != nil || id.String() != raw {
		return pgtype.UUID{}
	}
	return id
}

func parseMonth(raw, field string) (pgtype.Date, error) {
	value, err := time.Parse(monthFormat, raw)
	if err != nil || value.Year() < 1900 || value.Format(monthFormat) != raw {
		return pgtype.Date{}, ValidationError(field)
	}
	return pgtype.Date{Time: value, Valid: true}, nil
}

func budget(row repository.Budget) Budget {
	result := Budget{ID: row.ID.String(), Period: row.Period.Time.Format(monthFormat), Currency: row.CurrencyCode,
		CreatedAt: row.CreatedAt.Time.UTC(), UpdatedAt: row.UpdatedAt.Time.UTC()}
	if row.TotalLimit.Valid {
		amount := money.Format(row.TotalLimit.Int64, int(row.MinorUnits))
		result.TotalLimit = &amount
	}
	return result
}

// withOwner revalidates the membership in the transaction for every operation.
func withOwner(ctx context.Context, db DB, space spaces.AuthorizedSpace, isolation pgx.TxIsoLevel, run func(pgx.Tx, string) error) error {
	if !space.IsPersonalOwner() {
		return spaces.ErrSpaceNotFound
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: isolation})
	if err != nil {
		return posting.MapTransientConflict(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	currency, err := space.LockPersonalOwner(ctx, tx)
	if err != nil {
		return posting.MapTransientConflict(err)
	}
	if err := run(tx, currency); err != nil {
		return posting.MapTransientConflict(err)
	}
	return posting.MapTransientConflict(tx.Commit(ctx))
}

func (s *Budgets) List(ctx context.Context, space spaces.AuthorizedSpace, rawFrom, rawTo string) ([]Budget, error) {
	from, err := parseMonth(rawFrom, "from")
	if err != nil {
		return nil, err
	}
	to, err := parseMonth(rawTo, "to")
	if err != nil {
		return nil, err
	}
	if to.Time.Before(from.Time) || !to.Time.Before(from.Time.AddDate(2, 0, 0)) {
		return nil, ValidationError("to")
	}
	var result []Budget
	err = withBudgetSpace(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		if space.Kind() == spaces.KindHousehold {
			rows, err := repository.New(tx).ListHouseholdBudgets(ctx, repository.ListHouseholdBudgetsParams{SpaceID: space.SpaceID(), FromPeriod: from, ToPeriod: to})
			if err != nil {
				return err
			}
			result = make([]Budget, len(rows))
			for i, row := range rows {
				result[i] = budget(repository.Budget(row))
			}
			return nil
		}
		rows, err := repository.New(tx).ListBudgets(ctx, repository.ListBudgets{SpaceID: space.SpaceID(), FromPeriod: from, ToPeriod: to})
		if err != nil {
			return err
		}
		result = make([]Budget, len(rows))
		for i, row := range rows {
			result[i] = budget(repository.Budget(row))
		}
		return nil
	})
	return result, err
}

func (s *Budgets) Get(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (Detail, error) {
	if !id.Valid {
		return Detail{}, spaces.ErrSpaceNotFound
	}
	var detail Detail
	err := withOwner(ctx, s.db, space, pgx.RepeatableRead, func(tx pgx.Tx, _ string) error {
		q := repository.New(tx)
		row, err := q.GetBudget(ctx, repository.GetBudget{SpaceID: space.SpaceID(), ID: id})
		if err != nil {
			return notFound(err)
		}
		rows, err := q.GetBudgetBreakdown(ctx, repository.GetBudgetBreakdown{
			SpaceID: space.SpaceID(), ActorID: space.ActorUserID(), BudgetID: id, PeriodStart: row.Period,
			PeriodEnd: pgtype.Date{Time: row.Period.Time.AddDate(0, 1, 0), Valid: true},
		})
		if err != nil {
			return err
		}
		detail, err = summarize(row, rows)
		return err
	})
	return detail, err
}

func addBudgetAmount(total, value int64) (int64, bool) {
	if (value > 0 && total > math.MaxInt64-value) || (value < 0 && total < math.MinInt64-value) {
		return 0, false
	}
	return total + value, true
}

func budgetAvailable(limit, spent int64) (int64, bool) {
	// Negating MinInt64 to reuse addition would itself overflow.
	if (spent < 0 && limit > math.MaxInt64+spent) || (spent > 0 && limit < math.MinInt64+spent) {
		return 0, false
	}
	return limit - spent, true
}

func summarize(row repository.Budget, rows []repository.Breakdown) (Detail, error) {
	detail := Detail{Budget: budget(row), Allocations: make([]Allocation, 0, len(rows))}
	var allocated, spent, unbudgeted int64
	format := func(value int64) string { return money.Format(value, int(row.MinorUnits)) }
	for _, item := range rows {
		var ok bool
		if allocated, ok = addBudgetAmount(allocated, item.Allocated); !ok {
			return Detail{}, errSummaryOverflow
		}
		if spent, ok = addBudgetAmount(spent, item.Spent); !ok {
			return Detail{}, errSummaryOverflow
		}
		if item.Allocated == 0 {
			if unbudgeted, ok = addBudgetAmount(unbudgeted, item.Spent); !ok {
				return Detail{}, errSummaryOverflow
			}
			continue
		}
		available, ok := budgetAvailable(item.Allocated, item.Spent)
		if !ok {
			return Detail{}, errSummaryOverflow
		}
		detail.Allocations = append(detail.Allocations, Allocation{
			CategoryID: item.CategoryID.String(), Allocated: format(item.Allocated), Spent: format(item.Spent),
			Available: format(available), Overspent: item.Spent > item.Allocated,
		})
	}
	detail.Unbudgeted.Spent = format(unbudgeted)
	detail.Totals = Totals{Allocated: format(allocated), Spent: format(spent)}
	if row.TotalLimit.Valid {
		remaining, ok := budgetAvailable(row.TotalLimit.Int64, spent)
		if !ok {
			return Detail{}, errSummaryOverflow
		}
		available := format(remaining)
		detail.Totals.Available = &available
		detail.Totals.AllocationsExceedTotal = allocated > row.TotalLimit.Int64
	}
	return detail, nil
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return spaces.ErrSpaceNotFound
	}
	return err
}
