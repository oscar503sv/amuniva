package planning

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/planning/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions"
)

type GoalUseResult struct {
	Movement transactions.Movement `json:"movement"`
	Goal     Goal                  `json:"goal"`
}

func (s *Goals) Use(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, key string, input transactions.CreateGoalUse) (GoalUseResult, error) {
	var result GoalUseResult
	err := transactions.UseGoal(ctx, s.db, s.now, space, id, key, input, func(tx pgx.Tx, movement transactions.Movement, reservation int64, replay bool) error {
		q := repository.New(tx)
		if replay {
			snapshot, err := q.GetGoalUseResponse(ctx, reservation)
			if err != nil {
				return err
			}
			return json.Unmarshal(snapshot, &result)
		}
		row, err := readGoal(ctx, tx, space, id)
		if err != nil {
			return err
		}
		earmarks, err := readEarmarks(ctx, tx, space)
		if err != nil {
			return err
		}
		result = GoalUseResult{Movement: movement, Goal: goal(row, earmarks[row.ID])}
		snapshot, err := json.Marshal(result)
		if err != nil {
			return err
		}
		return q.SaveGoalUseResponse(ctx, repository.SaveGoalUseResponse{ReservationID: reservation, Response: snapshot})
	})
	return result, err
}
