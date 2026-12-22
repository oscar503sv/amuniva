package planning

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type HouseholdGoal struct {
	ID            string                `json:"id"`
	Name          string                `json:"name"`
	Target        string                `json:"target"`
	TargetDate    *string               `json:"targetDate"`
	Status        string                `json:"status"`
	CanEdit       bool                  `json:"canEdit"`
	Progress      string                `json:"progress"`
	Reserved      string                `json:"reserved"`
	Spendable     string                `json:"spendable"`
	Committed     string                `json:"committed"`
	Used          string                `json:"used"`
	Contributions []HouseholdGoalMember `json:"contributions"`
}

type HouseholdGoalMember struct {
	Deposits int64 `json:"deposits"`
	HouseholdGoalAmounts
}

type HouseholdDeposit struct {
	Date   string `json:"date"`
	Amount string `json:"amount"`
	HouseholdGoalAmounts
}

type HouseholdGoalAmounts struct {
	AccountDeleted bool   `json:"accountDeleted"`
	UserID         string `json:"userId"`
	DisplayName    string `json:"displayName"`
	Reserved       string `json:"reserved"`
	Used           string `json:"used"`
	Committed      string `json:"committed"`
}

type PrivateEarmark struct {
	GoalID    string `json:"goalId"`
	GoalName  string `json:"goalName"`
	AccountID string `json:"accountId"`
	Reserved  string `json:"reserved"`
	Committed string `json:"committed"`
	Reversed  bool   `json:"reversed"`
}

func (s *Goals) PrivateEarmarks(ctx context.Context, space spaces.AuthorizedSpace) ([]PrivateEarmark, error) {
	result := []PrivateEarmark{}
	err := withOwner(ctx, s.db, space, pgx.RepeatableRead, func(tx pgx.Tx, _ string) error {
		rows, err := repository.New(tx).MyHouseholdEarmarks(ctx, repository.MyHouseholdEarmarksParams{PersonalID: space.SpaceID(), UserID: space.ActorUserID()})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Reserved > 0 || r.Reversed {
				result = append(result, PrivateEarmark{r.PublicID.String(), r.Name, r.AccountID.String(), money.Format(r.Reserved, 2), money.Format(r.Held, 2), r.Reversed})
			}
		}
		return nil
	})
	return result, err
}

func activeGoalMember(ctx context.Context, q *repository.Queries, space spaces.AuthorizedSpace) (bool, error) {
	actor, err := q.GetActiveHouseholdMember(ctx, repository.GetActiveHouseholdMemberParams{SpaceID: space.SpaceID(), UserID: space.ActorUserID()})
	return spaces.Role(actor.Role) == spaces.RoleAdmin, notFound(err)
}

func (s *Goals) HouseholdGoals(ctx context.Context, space spaces.AuthorizedSpace) ([]HouseholdGoal, error) {
	result := []HouseholdGoal{}
	err := withHousehold(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		q := repository.New(tx)
		admin, err := activeGoalMember(ctx, q, space)
		if err != nil {
			return err
		}
		goals, err := q.HouseholdGoalList(ctx, space.SpaceID())
		if err != nil {
			return err
		}
		members, err := q.HouseholdGoalTotals(ctx, space.SpaceID())
		if err != nil {
			return err
		}
		type totals struct {
			reserved, held, used, spendable int64
			entries                         []HouseholdGoalMember
		}
		byID := make(map[int64]*totals, len(goals))
		for _, g := range goals {
			byID[g.ID] = &totals{entries: []HouseholdGoalMember{}}
		}
		for _, r := range members {
			t := byID[r.GoalID]
			if err := validateGoalDelta(t.reserved+t.used, r.Reserved+r.UsedMinor); err != nil {
				return err
			}
			t.reserved += r.Reserved
			t.held += r.Committed
			t.spendable += r.Spendable
			t.used += r.UsedMinor
			t.entries = append(t.entries, HouseholdGoalMember{
				Deposits: r.Deposits,
				HouseholdGoalAmounts: HouseholdGoalAmounts{
					UserID: r.UserID.String(), DisplayName: r.DisplayName, AccountDeleted: r.AccountDeleted,
					Reserved: money.Format(r.Reserved, 2), Used: money.Format(r.UsedMinor, 2), Committed: money.Format(r.Committed, 2),
				},
			})
		}
		for _, g := range goals {
			t := byID[g.ID]
			result = append(result, HouseholdGoal{
				ID: g.PublicID.String(), Name: g.Name, Target: money.Format(g.TargetMinor, 2),
				TargetDate: datePointer(g.TargetDate), Status: g.Status, CanEdit: admin || g.CreatorID == space.ActorUserID(),
				Progress: money.Format(t.reserved+t.used, 2), Reserved: money.Format(t.reserved, 2),
				Spendable: money.Format(t.spendable, 2), Committed: money.Format(t.held, 2),
				Used: money.Format(t.used, 2), Contributions: t.entries,
			})
		}
		return nil
	})
	return result, err
}

type HouseholdGoalPage struct {
	Contributions []HouseholdDeposit `json:"contributions"`
	NextCursor    *string            `json:"nextCursor"`
}

func (s *Goals) HouseholdHistory(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, cursor string) (HouseholdGoalPage, error) {
	const pageSize = 50
	result := HouseholdGoalPage{Contributions: []HouseholdDeposit{}}
	err := withHousehold(ctx, s.db, space, false, func(tx pgx.Tx, _ string) error {
		q := repository.New(tx)
		scope := repository.HouseholdGoalHistoryScopeParams{SpaceID: space.SpaceID(), PublicID: id}
		cursorErr := goalCursorFilter(cursor, id, &scope.AfterDate, &scope.AfterID)
		goal, err := q.HouseholdGoalHistoryScope(ctx, scope)
		if err != nil {
			return notFound(err)
		}
		if cursorErr != nil || !goal.ValidCursor {
			return ValidationError("cursor")
		}
		rows, err := q.HouseholdGoalHistory(ctx, repository.HouseholdGoalHistoryParams{
			GoalID: goal.ID, SpaceID: scope.SpaceID, AfterID: scope.AfterID, AfterDate: scope.AfterDate, PageLimit: pageSize + 1,
		})
		if err != nil {
			return err
		}
		if len(rows) > pageSize {
			rows = rows[:pageSize]
			last := rows[pageSize-1]
			next := goalCursor(id, last.ContributionDate, last.PublicID)
			result.NextCursor = &next
		}
		for _, r := range rows {
			result.Contributions = append(result.Contributions, HouseholdDeposit{
				Date: r.ContributionDate.Time.Format(time.DateOnly), Amount: money.Format(r.AmountMinor, 2),
				HouseholdGoalAmounts: HouseholdGoalAmounts{
					UserID: r.UserID.String(), DisplayName: r.DisplayName, AccountDeleted: r.AccountDeleted,
					Reserved: money.Format(r.Reserved, 2), Used: money.Format(r.UsedMinor, 2), Committed: money.Format(r.Committed, 2),
				},
			})
		}
		return nil
	})
	return result, err
}

type HouseholdGoalInput struct {
	Name       string  `json:"name"`
	Target     string  `json:"target"`
	TargetDate *string `json:"targetDate"`
	Status     string  `json:"status"`
}

func (s *Goals) SaveHouseholdGoal(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key string, in HouseholdGoalInput) (pgtype.UUID, error) {
	v := repository.CreateHouseholdGoalParams{SpaceID: space.SpaceID(), CreatorID: space.ActorUserID()}
	var err error
	if v.Name, err = validateGoalName(in.Name); err != nil {
		return id, err
	}
	if v.TargetMinor, err = positiveAmount(in.Target, 2, "target"); err != nil {
		return id, err
	}
	if v.TargetDate, err = optionalGoalDate(in.TargetDate); err != nil {
		return id, err
	}
	if !id.Valid && in.Status == "" {
		in.Status = goalActive
	}
	if !validGoalStatus(in.Status) || (!id.Valid && in.Status != goalActive) {
		return id, ValidationError("status")
	}
	err = withHousehold(ctx, s.db, space, true, func(tx pgx.Tx, _ string) error {
		q := repository.New(tx)
		admin, err := activeGoalMember(ctx, q, space)
		if err != nil {
			return err
		}
		if !id.Valid {
			if !idempotency.ValidKey(key) {
				return ValidationError("Idempotency-Key")
			}
			const resource = string(audit.ResourceGoal)
			reservation, replay, err := reserveGoalCommand(ctx, tx, space, "create-household-goal", resource, key, v)
			if err != nil {
				return err
			}
			if replay.Valid {
				id = replay
				return nil
			}
			if err := validateGoalTargetDate(ctx, tx, space, s.now, v.TargetDate); err != nil {
				return err
			}
			if err := space.CheckIncrease(ctx, tx, spaces.Goals); err != nil {
				return err
			}
			id, err = q.CreateHouseholdGoal(ctx, v)
			if err != nil {
				return err
			}
			if err := auditGoal(ctx, tx, space, audit.ResourceGoal, id, audit.ActionGoalCreated); err != nil {
				return err
			}
			return idempotency.Complete(ctx, tx, space.ActorUserID(), resource, reservation, id, 201)
		}
		row, err := q.LockHouseholdGoal(ctx, repository.LockHouseholdGoalParams{SpaceID: space.SpaceID(), PublicID: id})
		if err != nil {
			return notFound(err)
		}
		if !admin && row.CreatorID != space.ActorUserID() {
			return spaces.ErrSpaceNotFound
		}
		if sameGoalDate(row.TargetDate, v.TargetDate) {
			if row.Status == in.Status && row.Name == v.Name && row.TargetMinor == v.TargetMinor {
				return nil
			}
		} else {
			if err := validateGoalTargetDate(ctx, tx, space, s.now, v.TargetDate); err != nil {
				return err
			}
		}
		action := audit.ActionGoalUpdated
		if in.Status != row.Status {
			action = audit.ActionGoalReactivated
			if in.Status == goalArchived {
				amount, err := q.HouseholdGoalRemaining(ctx, row.ID)
				if err != nil {
					return err
				}
				if amount != 0 {
					return ErrGoalHasEarmarks
				}
				action = audit.ActionGoalArchived
			} else if err := space.CheckIncrease(ctx, tx, spaces.Goals); err != nil {
				return err
			}
		}
		if err := q.UpdateGoal(ctx, repository.UpdateGoal{SpaceID: space.SpaceID(), PublicID: id, Name: v.Name, TargetMinor: v.TargetMinor, TargetDate: v.TargetDate, Status: in.Status}); err != nil {
			return err
		}
		return auditGoal(ctx, tx, space, audit.ResourceGoal, id, action)
	})
	return id, err
}

func (s *Goals) FundHouseholdGoal(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key string, in CreateGoalContribution) error {
	if !idempotency.ValidKey(key) {
		return ValidationError("Idempotency-Key")
	}
	if in.Note != nil {
		return ValidationError("note")
	}
	return withHousehold(ctx, s.db, space, true, func(tx pgx.Tx, _ string) error {
		q := repository.New(tx)
		if _, err := activeGoalMember(ctx, q, space); err != nil {
			return err
		}
		g, err := q.LockHouseholdGoal(ctx, repository.LockHouseholdGoalParams{SpaceID: space.SpaceID(), PublicID: id})
		if err != nil {
			return notFound(err)
		}
		v, err := contributionValues(in)
		if err != nil {
			return err
		}
		personal, err := q.HouseholdGoalOwnerSpace(ctx, space.ActorUserID())
		if err != nil {
			return notFound(err)
		}
		account, err := q.LockUserFinancialAccount(ctx, repository.LockEarmarkAccount{SpaceID: personal, ID: v.FinancialAccountID})
		if err != nil {
			return notFound(err)
		}
		v.GoalID, v.SpaceID = g.ID, space.SpaceID()
		const resource = string(audit.ResourceGoal)
		reservation, replay, err := reserveGoalCommand(ctx, tx, space, "fund-household-goal", resource, key, v)
		if err != nil || replay.Valid {
			return err
		}
		if g.Status != goalActive {
			return ErrGoalArchived
		}
		if err := validateGoalContributionDate(ctx, tx, space, s.now, v.ContributionDate); err != nil {
			return err
		}
		if err := validateEarmarkChange(ctx, tx, personal, g.ID, v.FinancialAccountID, account, goalDelta(v.Kind, v.AmountMinor)); err != nil {
			return err
		}
		if v.Kind == goalDeposit {
			fits, err := q.HouseholdGoalProgressFits(ctx, repository.HouseholdGoalProgressFitsParams{GoalID: g.ID, Amount: v.AmountMinor})
			if err != nil {
				return err
			}
			if !fits {
				return ErrGoalProgressOverflow
			}
			if err := q.AddHouseholdLot(ctx, repository.AddHouseholdLotParams{GoalID: g.ID, SpaceID: space.SpaceID(), UserID: space.ActorUserID(), PersonalID: personal, AccountID: v.FinancialAccountID, AmountMinor: v.AmountMinor, ContributionDate: v.ContributionDate}); err != nil {
				return err
			}
		} else {
			amount, err := q.WithdrawHouseholdLot(ctx, repository.WithdrawHouseholdLotParams{GoalID: g.ID, PersonalID: personal, AccountID: v.FinancialAccountID, Amount: v.AmountMinor})
			if err != nil {
				return err
			}
			if amount != v.AmountMinor {
				return ErrGoalInsufficientEarmark
			}
		}
		return idempotency.Complete(ctx, tx, space.ActorUserID(), resource, reservation, id, 201)
	})
}
