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
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type EventInput struct {
	Name      string `json:"name"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	Target    string `json:"target"`
}

type EventUpdate struct {
	EventInput
	Status string `json:"status"`
}

type EventBudget struct {
	EventUpdate
	ID        string `json:"id"`
	Version   string `json:"version"`
	Currency  string `json:"currency"`
	Spent     string `json:"spent"`
	Available string `json:"available"`
}

func eventValues(ctx context.Context, q *repository.Queries, space pgtype.UUID, currency string, input EventInput) (repository.CreateEventBudgetParams, error) {
	v := repository.CreateEventBudgetParams{SpaceID: space, CurrencyCode: currency}
	var err error
	if v.Name, err = validateGoalName(input.Name); err != nil {
		return v, err
	}
	if v.StartDate, err = parseDate(input.StartDate, "startDate"); err != nil {
		return v, err
	}
	if v.EndDate, err = parseDate(input.EndDate, "endDate"); err != nil || v.EndDate.Time.Before(v.StartDate.Time) {
		return v, ValidationError("endDate")
	}
	units, err := q.GetCurrencyExponent(ctx, currency)
	if err != nil {
		return v, err
	}
	v.TargetMinor, err = positiveAmount(input.Target, units, "target")
	return v, err
}

func eventBudget(r repository.ReadEventBudgetsRow) (EventBudget, error) {
	available, ok := budgetAvailable(r.TargetMinor, r.Spent)
	if !ok {
		return EventBudget{}, errSummaryOverflow
	}
	format := func(n int64) string { return money.Format(n, int(r.MinorUnits)) }
	return EventBudget{
		EventUpdate: EventUpdate{
			EventInput: EventInput{
				Name: r.Name, StartDate: r.StartDate.Time.Format(time.DateOnly),
				EndDate: r.EndDate.Time.Format(time.DateOnly), Target: format(r.TargetMinor),
			},
			Status: r.Status,
		},
		ID: r.ID.String(), Version: r.Version.String(), Currency: r.CurrencyCode,
		Spent: format(r.Spent), Available: format(available),
	}, nil
}

func readEvent(ctx context.Context, q repository.Events, space, id pgtype.UUID) (EventBudget, error) {
	if !id.Valid {
		return EventBudget{}, spaces.ErrSpaceNotFound
	}
	rows, err := q.ReadEventBudgets(ctx, repository.ReadEventBudgetsParams{SpaceID: space, BudgetID: id})
	if err != nil {
		return EventBudget{}, err
	}
	if len(rows) != 1 {
		return EventBudget{}, spaces.ErrSpaceNotFound
	}
	return eventBudget(rows[0])
}

func (s *Budgets) ListEvents(ctx context.Context, space spaces.AuthorizedSpace, status string) ([]EventBudget, error) {
	result := []EventBudget{}
	err := withBudgetSpace(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		if status != "ACTIVE" && status != "ARCHIVED" {
			return ValidationError("status")
		}
		rows, err := repository.NewEvents(tx, isHouseholdMember(space)).ReadEventBudgets(ctx, repository.ReadEventBudgetsParams{SpaceID: space.SpaceID(), Status: pgtype.Text{Valid: true, String: status}})
		if err != nil {
			return err
		}
		for _, row := range rows {
			item, err := eventBudget(row)
			if err != nil {
				return err
			}
			result = append(result, item)
		}
		return nil
	})
	return result, err
}

func (s *Budgets) GetEvent(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID) (EventBudget, error) {
	var item EventBudget
	err := withBudgetSpace(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		var err error
		item, err = readEvent(ctx, repository.NewEvents(tx, isHouseholdMember(space)), space.SpaceID(), id)
		return err
	})
	return item, err
}

func auditEventBudget(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id pgtype.UUID, action audit.Action) error {
	return audit.Record(ctx, tx, audit.Event{
		ActorUserID: space.ActorUserID(), SpaceID: space.SpaceID(), ResourceID: id,
		ResourceType: audit.ResourceEventBudget, Action: action,
	})
}

func (s *Budgets) CreateEvent(ctx context.Context, space spaces.AuthorizedSpace, key string, input EventInput) (EventBudget, error) {
	if !idempotency.ValidKey(key) {
		return EventBudget{}, ValidationError("Idempotency-Key")
	}
	var result EventBudget
	for {
		err := withBudgetSpace(ctx, s.db, space, true, func(tx pgx.Tx, currency string) error {
			q := repository.NewEvents(tx, isHouseholdMember(space))
			values, err := eventValues(ctx, q.Queries, space.SpaceID(), currency, input)
			if err != nil {
				return err
			}
			data, err := json.Marshal(values)
			if err != nil {
				return err
			}
			hash := sha256.Sum256(data)
			resource := string(audit.ResourceEventBudget)
			reservation, id, err := idempotency.Reserve(ctx, tx, space.ActorUserID(), "event_budget.create", resource, key, hash[:], 201)
			if err != nil {
				return err
			}
			if !id.Valid {
				if err = space.CheckIncrease(ctx, tx, spaces.EventBudgets); err != nil {
					return err
				}
				if id, err = q.CreateEventBudget(ctx, values); err != nil {
					return err
				}
				if err = auditEventBudget(ctx, tx, space, id, audit.ActionEventBudgetCreated); err != nil {
					return err
				}
				if err = idempotency.Complete(ctx, tx, space.ActorUserID(), resource, reservation, id, 201); err != nil {
					return err
				}
			}
			result, err = readEvent(ctx, q, space.SpaceID(), id)
			return err
		})
		if !errors.Is(err, idempotency.ErrPurged) {
			return result, err
		}
		if ctx.Err() != nil {
			return EventBudget{}, ctx.Err()
		}
	}
}

// A nil replacement means DELETE. The version covers the plan, not spending.
func (s *Budgets) ChangeEvent(ctx context.Context, space spaces.AuthorizedSpace, id, version pgtype.UUID, replacement *EventUpdate) error {
	return withBudgetSpace(ctx, s.db, space, true, func(tx pgx.Tx, currency string) error {
		q := repository.NewEvents(tx, isHouseholdMember(space))
		row, err := q.LockEventBudget(ctx, repository.LockEventBudgetParams{SpaceID: space.SpaceID(), ID: id})
		if err != nil {
			return notFound(err)
		}
		if !version.Valid || row.Version != version {
			return ErrBudgetVersion
		}
		if replacement == nil {
			if err = q.DeleteEventBudget(ctx, repository.DeleteEventBudgetParams{SpaceID: space.SpaceID(), ID: id}); err != nil {
				return err
			}
			return auditEventBudget(ctx, tx, space, id, audit.ActionEventBudgetDeleted)
		}
		v, err := eventValues(ctx, q.Queries, space.SpaceID(), currency, replacement.EventInput)
		if err != nil {
			return err
		}
		status := replacement.Status
		if status != "ACTIVE" && status != "ARCHIVED" {
			return ValidationError("status")
		}
		if status == "ACTIVE" && row.Status != "ACTIVE" {
			if err = space.CheckIncrease(ctx, tx, spaces.EventBudgets); err != nil {
				return err
			}
		}
		n, err := q.UpdateEventBudget(ctx, repository.UpdateEventBudgetParams{SpaceID: v.SpaceID, ID: id, Name: v.Name, StartDate: v.StartDate, EndDate: v.EndDate, TargetMinor: v.TargetMinor, Status: status})
		if err != nil || n == 0 {
			return err
		}
		return auditEventBudget(ctx, tx, space, id, audit.ActionEventBudgetUpdated)
	})
}

type EventPayer struct {
	MemberKey   string `json:"memberKey,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Former      bool   `json:"former"`
}

type EventMovement struct {
	Payer         *EventPayer `json:"payer,omitempty"`
	SharedStatus  string      `json:"sharedStatus,omitempty"`
	EventBudgetID string      `json:"eventBudgetId,omitempty"`
	ID            string      `json:"id"`
	Type          string      `json:"type"`
	EffectiveDate string      `json:"effectiveDate"`
	Description   *string     `json:"description"`
	Contribution  string      `json:"contribution"`
	Reversed      bool        `json:"reversed"`
}

type EventPage struct {
	Movements  []EventMovement `json:"movements"`
	NextCursor *string         `json:"nextCursor"`
}

func (s *Budgets) EventMovements(ctx context.Context, space spaces.AuthorizedSpace, id, cursor pgtype.UUID, limit int32, candidates bool) (EventPage, error) {
	page := EventPage{Movements: []EventMovement{}}
	err := withBudgetSpace(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		if limit < 1 || limit > 100 {
			return ValidationError("limit")
		}
		q := repository.New(tx)
		if isHouseholdMember(space) {
			return page.householdExpenses(ctx, q, space.SpaceID(), id, cursor, limit, candidates)
		}
		if _, err := q.CheckEventBudget(ctx, repository.CheckEventBudgetParams{SpaceID: space.SpaceID(), ID: id}); err != nil {
			return notFound(err)
		}
		rows, err := q.ListEventMovements(ctx, repository.ListEventMovementsParams{SpaceID: space.SpaceID(), BudgetID: id, CursorID: cursor, PageSize: limit + 1})
		if err != nil {
			return err
		}
		for i, r := range rows {
			if i == int(limit) {
				page.NextCursor = &page.Movements[i-1].ID
				break
			}
			item := EventMovement{ID: r.PublicID.String(), Type: r.Kind, EffectiveDate: r.EffectiveDate.Time.Format(time.DateOnly), Reversed: r.Reversed}
			if r.Description.Valid {
				item.Description = &r.Description.String
			}
			if r.Reversed {
				r.Contribution = 0
			}
			item.Contribution = money.Format(r.Contribution, int(r.MinorUnits))
			page.Movements = append(page.Movements, item)
		}
		return nil
	})
	return page, err
}

func (s *Budgets) SetEventMovement(ctx context.Context, space spaces.AuthorizedSpace, id, movement pgtype.UUID, assign bool) error {
	return withBudgetSpace(ctx, s.db, space, true, func(tx pgx.Tx, _ string) error {
		if isHouseholdMember(space) {
			return setHouseholdEventExpense(ctx, tx, space, id, movement, assign)
		}
		return transactions.SetEventBudget(ctx, tx, space, id, movement, assign)
	})
}

func (page *EventPage) householdExpenses(ctx context.Context, q *repository.Queries, home, id, cursor pgtype.UUID, limit int32, candidates bool) error {
	if _, err := q.CheckHouseholdEventBudget(ctx, repository.CheckHouseholdEventBudgetParams{SpaceID: home, ID: id}); err != nil {
		return notFound(err)
	}
	rows, err := q.ListHouseholdEventExpenses(ctx, repository.ListHouseholdEventExpensesParams{SpaceID: home, BudgetID: id, CursorID: cursor, PageSize: limit + 1, Candidates: candidates})
	if err != nil {
		return err
	}
	for i, r := range rows {
		if i == int(limit) {
			page.NextCursor = &page.Movements[i-1].ID
			break
		}
		item := EventMovement{
			ID: r.PublicID.String(), Type: "EXPENSE", EffectiveDate: r.ExpenseDate.Time.Format(time.DateOnly),
			Description: &r.Description, Contribution: money.Format(r.Contribution, int(r.MinorUnits)),
			SharedStatus: r.Status, Reversed: r.Status == "VOIDING" || r.Status == "VOIDED",
			Payer: &EventPayer{MemberKey: r.MemberKey, DisplayName: r.DisplayName, Former: r.MemberKey == ""},
		}
		if r.BudgetID.Valid {
			item.EventBudgetID = r.BudgetID.String()
		}
		page.Movements = append(page.Movements, item)
	}
	return nil
}

// lock_household serializes all changes to the expense, its link and both
// budgets. No personal account, movement or balance lock is needed here.
func setHouseholdEventExpense(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id, expense pgtype.UUID, assign bool) error {
	q := repository.New(tx)
	home := space.SpaceID()
	budget, err := q.LockHouseholdEventBudget(ctx, repository.LockHouseholdEventBudgetParams{SpaceID: home, ID: id})
	if err != nil {
		return notFound(err)
	}
	row, err := q.HouseholdEventExpense(ctx, repository.HouseholdEventExpenseParams{SpaceID: home, PublicID: expense})
	if err != nil {
		return notFound(err)
	}
	var n int64
	action := audit.ActionEventBudgetUnassigned
	if assign {
		if row.BudgetID == id {
			return nil
		}
		if row.Status != "CONFIRMED" && row.Status != "DISPUTED" && row.Status != "PENDING_PAYER" {
			return transactions.ErrEventIneligible
		}
		if budget.Status != "ACTIVE" {
			return transactions.ErrEventArchived
		}
		action = audit.ActionEventBudgetAssigned
		n, err = q.AssignHouseholdEventExpense(ctx, repository.AssignHouseholdEventExpenseParams{SpaceID: home, BudgetID: id, ExpenseID: expense})
	} else {
		n, err = q.RemoveHouseholdEventExpense(ctx, repository.RemoveHouseholdEventExpenseParams{SpaceID: home, BudgetID: id, PublicID: expense})
	}
	if err != nil || n == 0 {
		return err
	}
	return auditEventBudget(ctx, tx, space, id, action)
}
