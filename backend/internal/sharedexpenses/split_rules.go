package sharedexpenses

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/split"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

type DefaultSplitRule struct {
	Method  split.Method    `json:"splitMethod"`
	Weights []DefaultWeight `json:"weights"`
}

type DefaultWeight struct {
	UserID      pgtype.UUID `json:"userId"`
	BasisPoints int32       `json:"basisPoints"`
}

func (s *Service) DefaultSplit(ctx context.Context, scope spaces.AuthorizedSpace) (DefaultSplitRule, error) {
	if scope.Kind() != spaces.KindHousehold {
		return DefaultSplitRule{}, ErrUnavailable
	}
	row, err := repository.New(s.db).GetHouseholdSplitRule(ctx, repository.GetHouseholdSplitRuleParams{
		SpaceID: scope.SpaceID(), UserID: scope.ActorUserID(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultSplitRule{}, ErrUnavailable
	}
	if err != nil {
		return DefaultSplitRule{}, mapDatabaseError(err)
	}
	rule := DefaultSplitRule{Method: split.Equal, Weights: make([]DefaultWeight, 0, len(row.MemberIds))}
	if row.MembersActive && len(row.MemberIds) != 0 {
		rule.Method = split.Percent
		for index, id := range row.MemberIds {
			rule.Weights = append(rule.Weights, DefaultWeight{UserID: id, BasisPoints: row.BasisPoints[index]})
		}
	}
	return rule, nil
}

func (s *Service) PutDefaultSplit(ctx context.Context, scope spaces.AuthorizedSpace, rule DefaultSplitRule) error {
	if scope.Kind() != spaces.KindHousehold {
		return ErrUnavailable
	}
	if len(rule.Weights) > spaces.MaxActiveHouseholdMembers {
		return ErrCommand
	}
	params := repository.PutHouseholdSplitRuleParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), SplitMethod: string(rule.Method),
		MemberIds: make([]pgtype.UUID, 0, len(rule.Weights)), BasisPoints: make([]int32, 0, len(rule.Weights)),
	}
	for _, weight := range rule.Weights {
		params.MemberIds = append(params.MemberIds, weight.UserID)
		params.BasisPoints = append(params.BasisPoints, weight.BasisPoints)
	}
	return mapDatabaseError(pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := repository.New(tx).PutHouseholdSplitRule(ctx, params); err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Event{
			Action: audit.ActionHouseholdDefaultSplitUpdated, ResourceType: audit.ResourceHousehold,
			ResourceID: scope.SpaceID(), SpaceID: scope.SpaceID(), ActorUserID: scope.ActorUserID(),
		})
	}))
}
