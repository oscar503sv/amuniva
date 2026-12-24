package planning

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/posting"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type Contribution struct {
	MemberKey   string `json:"memberKey,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Former      bool   `json:"former"`
	Paid        string `json:"paid"`
}

type HouseholdCategory struct {
	ID            string         `json:"id"`
	Code          string         `json:"code"`
	Spent         string         `json:"spent"`
	Contributions []Contribution `json:"contributions"`
}

type BudgetExpense struct {
	ID         string `json:"id"`
	Date       string `json:"date"`
	CategoryID string `json:"categoryId,omitempty"`
	Amount     string `json:"amount"`
}

type HouseholdDetail struct {
	Detail
	Version       string              `json:"version"`
	Categories    []HouseholdCategory `json:"categories"`
	Contributions []Contribution      `json:"contributions"`
	Uncategorized []Contribution      `json:"uncategorized"`
	Expenses      []BudgetExpense     `json:"expenses"`
}

func isHouseholdMember(s spaces.AuthorizedSpace) bool {
	return s.Kind() == spaces.KindHousehold && s.SpaceID().Valid && s.ActorUserID().Valid && (s.Role() == spaces.RoleMember || s.Role() == spaces.RoleAdmin)
}

// Both monthly and event budgets support personal and household spaces.
func withBudgetSpace(ctx context.Context, db DB, space spaces.AuthorizedSpace, write bool, run func(pgx.Tx, string) error) error {
	if space.IsPersonalOwner() {
		isolation := pgx.RepeatableRead
		if write {
			isolation = pgx.ReadCommitted
		}
		return withOwner(ctx, db, space, isolation, run)
	}
	return withHousehold(ctx, db, space, write, run)
}

func withHousehold(ctx context.Context, db DB, space spaces.AuthorizedSpace, write bool, run func(pgx.Tx, string) error) error {
	if !isHouseholdMember(space) {
		return spaces.ErrSpaceNotFound
	}
	isolation := pgx.RepeatableRead
	if write {
		isolation = pgx.ReadCommitted
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: isolation})
	if err != nil {
		return posting.MapTransientConflict(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repository.New(tx)
	// All writers serialize with EP-08, removal and each other. Read-only detail
	// needs just a stable membership and a single snapshot.
	if write {
		locked, err := q.LockHousehold(ctx, space.SpaceID())
		if err != nil {
			return posting.MapTransientConflict(err)
		}
		if !locked.Valid {
			return spaces.ErrSpaceNotFound
		}
	}
	currency, err := q.LockHouseholdBudgetMember(ctx, repository.LockHouseholdBudgetMemberParams{SpaceID: space.SpaceID(), UserID: space.ActorUserID()})
	if err != nil {
		return posting.MapTransientConflict(notFound(err))
	}
	if err = run(tx, currency); err != nil {
		return posting.MapTransientConflict(err)
	}
	return posting.MapTransientConflict(tx.Commit(ctx))
}

func (s *Budgets) GetHousehold(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (HouseholdDetail, error) {
	var result HouseholdDetail
	err := withHousehold(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		q := repository.New(tx)
		home := space.SpaceID()
		row, err := q.GetHouseholdBudget(ctx, repository.GetHouseholdBudgetParams{SpaceID: home, ID: id})
		if err != nil {
			return notFound(err)
		}
		version, err := q.HouseholdBudgetVersion(ctx, repository.HouseholdBudgetVersionParams{SpaceID: home, ID: id})
		if err != nil {
			return notFound(err)
		}
		categories, err := q.HouseholdBudgetCategories(ctx, repository.HouseholdBudgetCategoriesParams{SpaceID: home, BudgetID: id})
		if err != nil {
			return err
		}
		expenses, err := q.HouseholdBudgetExpenses(ctx, repository.HouseholdBudgetExpensesParams{SpaceID: home, PeriodStart: row.Period, PeriodEnd: pgtype.Date{Time: row.Period.Time.AddDate(0, 1, 0), Valid: true}})
		if err != nil {
			return err
		}
		result, err = householdSummary(repository.Budget(row), categories, expenses)
		result.Version = version.String()
		return err
	})
	return result, err
}

type payerTotals struct {
	keys    []string
	amounts map[string]int64
}

func (p *payerTotals) add(key string, amount int64) error {
	if p.amounts == nil {
		p.amounts = make(map[string]int64)
	}
	if _, ok := p.amounts[key]; !ok {
		p.keys = append(p.keys, key)
	}
	sum, ok := addBudgetAmount(p.amounts[key], amount)
	if !ok {
		return errSummaryOverflow
	}
	p.amounts[key] = sum
	return nil
}

func (p *payerTotals) contributions(names map[string]string, format func(int64) string) []Contribution {
	result := make([]Contribution, 0, len(p.keys))
	for _, key := range p.keys {
		result = append(result, Contribution{MemberKey: key, DisplayName: names[key], Former: key == "", Paid: format(p.amounts[key])})
	}
	return result
}

func householdSummary(row repository.Budget, categories []repository.HouseholdBudgetCategoriesRow, expenses []repository.HouseholdBudgetExpensesRow) (HouseholdDetail, error) {
	format := func(value int64) string { return money.Format(value, int(row.MinorUnits)) }
	result := HouseholdDetail{Categories: make([]HouseholdCategory, 0, len(categories)), Expenses: make([]BudgetExpense, 0, len(expenses))}
	// Index zero is the uncategorized bucket. Both projections use the same signed payments.
	rows := make([]repository.Breakdown, len(categories)+1)
	byCategory := make([]payerTotals, len(rows))
	indexes := map[pgtype.UUID]int{{}: 0}
	for i, c := range categories {
		indexes[c.ID] = i + 1
		rows[i+1] = repository.Breakdown{CategoryID: c.ID, Allocated: c.Allocated}
	}
	names := make(map[string]string)
	var total payerTotals
	for _, e := range expenses {
		index, found := indexes[e.CategoryID]
		if !found {
			return HouseholdDetail{}, errors.New("missing household category")
		}
		value, ok := addBudgetAmount(rows[index].Spent, e.Amount)
		if !ok {
			return HouseholdDetail{}, errSummaryOverflow
		}
		rows[index].Spent = value
		if e.MemberKey != "" {
			names[e.MemberKey] = e.DisplayName
		}
		if err := byCategory[index].add(e.MemberKey, e.Amount); err != nil {
			return HouseholdDetail{}, err
		}
		if err := total.add(e.MemberKey, e.Amount); err != nil {
			return HouseholdDetail{}, err
		}
		result.Expenses = append(result.Expenses, BudgetExpense{ID: e.PublicID.String(), Date: e.ExpenseDate.Time.Format(time.DateOnly), CategoryID: e.CategoryID.String(), Amount: format(e.Amount)})
	}
	for i, c := range categories {
		result.Categories = append(result.Categories, HouseholdCategory{ID: c.ID.String(), Code: c.Code, Spent: format(rows[i+1].Spent), Contributions: byCategory[i+1].contributions(names, format)})
	}
	result.Contributions = total.contributions(names, format)
	result.Uncategorized = byCategory[0].contributions(names, format)
	detail, err := summarize(row, rows)
	result.Detail = detail
	return result, err
}
