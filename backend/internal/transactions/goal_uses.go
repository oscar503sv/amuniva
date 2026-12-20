package transactions

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/audit"
	"github.com/oscar503sv/amuniva/backend/internal/financialrules/money"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
	"github.com/oscar503sv/amuniva/backend/internal/transactions/internal/repository"
)

var (
	ErrGoalUseAccountArchived       = errors.New("goal use account archived")
	ErrGoalUseGoalArchived          = errors.New("goal use goal archived")
	ErrGoalUseNoEarmark             = errors.New("goal has no earmark in account")
	ErrGoalUseInsufficientAvailable = errors.New("insufficient available balance for goal use")
)

type CreateGoalUse struct {
	AccountID     string  `json:"accountId"`
	CategoryID    string  `json:"categoryId"`
	Amount        string  `json:"amount"`
	EffectiveDate string  `json:"effectiveDate"`
	Description   *string `json:"description"`
}

// UseGoal records a personal expense and lets planning save its composite
// response within the movement transaction and idempotency reservation.
func UseGoal(ctx context.Context, db movementTxDB, now func() time.Time, space spaces.AuthorizedSpace, goalID pgtype.UUID, key string, input CreateGoalUse,
	saveResult func(pgx.Tx, Movement, int64, bool) error,
) error {
	_, err := writeMovement(ctx, db, now, space, key, "goal.use", audit.ActionFinancialTransactionRecorded,
		func(tx pgx.Tx, currency, today string) (writeCommand, error) {
			exponent, err := repository.CurrencyExponent(ctx, tx, currency)
			if err != nil {
				return writeCommand{}, err
			}
			validated, err := validateCreate(CreateMovement{
				Type: MovementExpense, AccountID: input.AccountID, CategoryID: &input.CategoryID,
				Amount: input.Amount, EffectiveDate: input.EffectiveDate, Description: input.Description,
			}, exponent)
			if err != nil {
				return writeCommand{}, err
			}
			q := repository.New(tx)
			inScope, err := q.GoalUseScopeExists(ctx, repository.GoalUseScope{
				SpaceID: space.SpaceID(), GoalID: goalID, AccountID: validated.Account, CategoryID: validated.Category,
			})
			if err != nil {
				return writeCommand{}, err
			}
			if !inScope {
				return writeCommand{}, spaces.ErrSpaceNotFound
			}
			return writeCommand{
				canonical: struct {
					GoalID   pgtype.UUID
					Movement repository.NewMovement
				}{goalID, validated},
				run: func() (pgtype.UUID, error) {
					if err := validateNotFuture(input.EffectiveDate, today); err != nil {
						return pgtype.UUID{}, err
					}
					return q.RecordGoalUse(ctx, repository.RecordGoalUse{
						SpaceID: space.SpaceID(), ActorID: space.ActorUserID(), GoalID: goalID,
						AccountID: validated.Account, CategoryID: validated.Category, Amount: validated.Amount,
						Description: validated.Description, EffectiveDate: validated.Date,
					})
				},
				result: func(result Movement, reservation int64, replay bool) error {
					return saveResult(tx, result, reservation, replay)
				},
			}, nil
		})
	return err
}

// A goal expense may also have an obligation link. Preserve ordinary reversal
// handling for that link after locking the goal and then the account.
func lockGoalUseForReversal(ctx context.Context, tx pgx.Tx, space spaces.AuthorizedSpace, id, account pgtype.UUID) (bool, error) {
	q := repository.New(tx)
	_, err := q.LockGoalForMovementReversal(ctx, repository.LockGoalForMovementReversal{
		SpaceID: space.SpaceID(), MovementID: id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = q.LockUserFinancialAccount(ctx, repository.LockGoalUseAccount{SpaceID: space.SpaceID(), ID: account})
	return true, err
}

// MovementGoalUse describes the earmark that ordinary reversal would restore.
type MovementGoalUse struct {
	Amount          string `json:"amount"`
	GoalName        string `json:"goalName"`
	AccountName     string `json:"accountName"`
	GoalArchived    bool   `json:"goalArchived"`
	AccountArchived bool   `json:"accountArchived"`
}

func (s *Movements) goalUseDetails(ctx context.Context, space spaces.AuthorizedSpace, id pgtype.UUID, exponent int) (*MovementGoalUse, error) {
	row, err := repository.New(s.db).GetMovementGoalUse(ctx, repository.GetMovementGoalUse{
		SpaceID: space.SpaceID(), MovementID: id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &MovementGoalUse{
		Amount: money.Format(row.AmountMinor, exponent), GoalName: row.GoalName, AccountName: row.AccountName,
		GoalArchived: row.GoalArchived, AccountArchived: row.AccountArchived,
	}, nil
}
