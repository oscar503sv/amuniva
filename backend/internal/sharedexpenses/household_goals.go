package sharedexpenses

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/split"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type goalUse struct {
	goal   int64
	active bool
	shares []MemberParameter
}

// Never accept caller-specified participants or amounts on the goal route.
func (c *Command) lockGoal(ctx context.Context, q *repository.Queries, scope spaces.AuthorizedSpace) (goalUse, error) {
	var use goalUse
	household, actor := scope.SpaceID(), scope.ActorUserID()
	g, err := q.LockHouseholdGoal(ctx, repository.LockHouseholdGoalParams{SpaceID: household, PublicID: *c.GoalID})
	if errors.Is(err, pgx.ErrNoRows) {
		return use, ErrUnavailable
	}
	if err != nil {
		return use, err
	}
	own, err := q.HouseholdGoalFunding(ctx, repository.HouseholdGoalFundingParams{UserID: actor, ID: c.AccountID})
	if err != nil {
		return use, err
	}
	if !own {
		return use, ErrUnavailable
	}
	use.goal, use.active = g.ID, g.Status == "ACTIVE"
	return use, nil
}

// Only derive shares on a fresh command. Replays keep the original split.
func (c *Command) prepareGoal(ctx context.Context, q *repository.Queries, scope spaces.AuthorizedSpace, use goalUse) (goalUse, error) {
	household, actor := scope.SpaceID(), scope.ActorUserID()
	if !use.active {
		return use, ErrState
	}
	rows, err := q.HouseholdGoalWeights(ctx, repository.HouseholdGoalWeightsParams{SpaceID: household, GoalID: use.goal})
	if err != nil {
		return use, err
	}
	savings := make([]int64, len(rows))
	payer := -1
	for i, row := range rows {
		savings[i] = row.Weight
		if row.UserID == actor {
			payer = i
		}
	}
	covered, excess, err := split.Savings(c.TotalMinor, savings, payer)
	if err != nil {
		return use, ErrState
	}
	extra := make([]int64, len(rows))
	if excess > 0 {
		rule, err := q.GetHouseholdSplitRule(ctx, repository.GetHouseholdSplitRuleParams{SpaceID: household, UserID: actor})
		if err != nil {
			return use, err
		}
		method := split.Equal
		if rule.MembersActive && len(rule.MemberIds) > 0 {
			matched := 0
			for i, row := range rows {
				for j, id := range rule.MemberIds {
					if id == row.UserID {
						extra[i] = int64(rule.BasisPoints[j])
						matched++
					}
				}
			}
			if matched == len(rule.MemberIds) {
				method = split.Percent
			} else {
				// A suspended member cannot take a new share. Fall back to the
				// household default for an inapplicable rule, as on departure.
				clear(extra)
			}
		}
		extra, err = split.Allocate(excess, method, extra, payer)
		if err != nil {
			return use, ErrState
		}
	}
	c.Method = split.Amounts
	for i, row := range rows {
		if covered[i] > 0 {
			use.shares = append(use.shares, MemberParameter{UserID: row.UserID, Value: covered[i]})
		}
		// Both parts together are bounded by the validated expense total.
		amount := covered[i] + extra[i]
		if amount > 0 {
			c.Members = append(c.Members, MemberParameter{UserID: row.UserID, Value: amount})
		} else if i == payer {
			c.CategoryID = pgtype.UUID{}
		}
	}
	return use, nil
}

func (u goalUse) commit(ctx context.Context, q *repository.Queries, id pgtype.UUID) error {
	for _, share := range u.shares {
		applied, err := q.CommitHouseholdGoalShare(ctx, repository.CommitHouseholdGoalShareParams{GoalID: u.goal, UserID: share.UserID, PublicID: id, Amount: share.Value})
		if err != nil {
			return err
		}
		if applied != share.Value {
			return ErrState
		}
	}
	return nil
}
