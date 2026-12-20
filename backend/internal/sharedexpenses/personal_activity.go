package sharedexpenses

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type PersonalActivity struct {
	MovementID    string  `json:"movementId"`
	ExpenseID     string  `json:"expenseId"`
	HouseholdID   string  `json:"householdId"`
	Description   string  `json:"description"`
	EffectiveDate string  `json:"effectiveDate"`
	Kind          string  `json:"kind"`
	CategoryID    *string `json:"categoryId"`
	CategoryName  *string `json:"categoryName"`
	ExpenseMinor  string  `json:"expenseMinor"`
	FundedMinor   string  `json:"fundedMinor"`
}

type PersonalActivityPage struct {
	Items      []PersonalActivity `json:"items"`
	NextCursor *string            `json:"nextCursor"`
}

func (s *Service) PersonalActivity(ctx context.Context, scope spaces.AuthorizedSpace, beforeID pgtype.UUID) (PersonalActivityPage, error) {
	if !scope.IsPersonalOwner() {
		return PersonalActivityPage{}, ErrUnavailable
	}
	rows, err := repository.New(s.db).ListPersonalSharedExpenseActivity(ctx, repository.ListPersonalSharedExpenseActivityParams{
		SpaceID: scope.SpaceID(), ActorID: scope.ActorUserID(), BeforeID: beforeID,
	})
	if err != nil {
		return PersonalActivityPage{}, mapDatabaseError(err)
	}
	page := PersonalActivityPage{}
	if len(rows) > expensePageSize {
		cursor := rows[expensePageSize-1].MovementID.String()
		page.NextCursor = &cursor
		rows = rows[:expensePageSize]
	}
	page.Items = make([]PersonalActivity, 0, len(rows))
	for _, row := range rows {
		item := PersonalActivity{
			MovementID: row.MovementID.String(), ExpenseID: row.ExpenseID.String(), HouseholdID: row.HouseholdID.String(),
			Description: row.Description, EffectiveDate: row.EffectiveDate.Time.Format(time.DateOnly), Kind: row.Kind,
			ExpenseMinor: strconv.FormatInt(row.ExpenseMinor, 10), FundedMinor: strconv.FormatInt(row.FundedMinor, 10),
		}
		if row.CategoryID.Valid {
			id := row.CategoryID.String()
			item.CategoryID = &id
			item.CategoryName = &row.CategoryName
		}
		page.Items = append(page.Items, item)
	}
	return page, nil
}
