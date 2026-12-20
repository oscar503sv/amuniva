package sharedexpenses

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

func (s *Service) GiftAllocation(ctx context.Context, scope spaces.AuthorizedSpace, expense, participant, category pgtype.UUID, key string) error {
	if scope.Kind() != spaces.KindHousehold {
		return ErrUnavailable
	}
	return mapDatabaseError(s.executeGift(ctx, key, repository.CommandSharedExpenseGiftParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ExpenseID: expense,
		ParticipantID: participant, CategoryID: category,
	}))
}

func (s *Service) ConfirmGift(ctx context.Context, principal identity.Principal, household, expense pgtype.UUID, key string) error {
	var actor pgtype.UUID
	if actor.Scan(principal.UserID()) != nil || !actor.Valid {
		return ErrUnavailable
	}
	return mapDatabaseError(s.executeGift(ctx, key, repository.CommandSharedExpenseGiftParams{
		HouseholdID: household, ActorID: actor, ExpenseID: expense, ParticipantID: actor, Confirm: true,
	}))
}

func (s *Service) executeGift(ctx context.Context, key string, command repository.CommandSharedExpenseGiftParams) error {
	if !idempotency.ValidKey(key) || !command.ParticipantID.Valid {
		return ErrCommand
	}
	data, err := json.Marshal(command)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repository.New(tx)
	if command.Confirm {
		allowed, err := q.HasPersonalGift(ctx, repository.HasPersonalGiftParams{
			HouseholdID: command.HouseholdID, ActorID: command.ActorID, ExpenseID: command.ExpenseID,
		})
		if err != nil {
			return err
		}
		if !allowed {
			return ErrUnavailable
		}
	}
	if !command.Confirm {
		if err := checkExpensePayer(ctx, q, command.HouseholdID, command.ActorID, command.ExpenseID, false, ErrUnavailable); err != nil {
			return err
		}
	}
	if err := lockHousehold(ctx, q, command.HouseholdID); err != nil {
		return err
	}
	const resource = "SHARED_EXPENSE_GIFT"
	op := "shared_expense.gift"
	if command.Confirm {
		op += ".confirm"
	}
	reservation, replay, err := idempotency.Reserve(ctx, tx, command.ActorID, op, resource, key, hash[:], 204)
	if err != nil {
		return err
	}
	if !replay.Valid {
		id, err := q.CommandSharedExpenseGift(ctx, command)
		if err != nil {
			return err
		}
		if err := idempotency.Complete(ctx, tx, command.ActorID, resource, reservation, id, 204); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Service) ConfirmPersonalAdminVoid(ctx context.Context, principal identity.Principal, household, expense pgtype.UUID, key string) error {
	var actor pgtype.UUID
	if actor.Scan(principal.UserID()) != nil || !actor.Valid {
		return ErrUnavailable
	}
	return mapDatabaseError(s.confirmPersonalAdminVoid(ctx, household, expense, actor, key))
}

func (s *Service) confirmPersonalAdminVoid(ctx context.Context, household, expense, actor pgtype.UUID, key string) error {
	if !idempotency.ValidKey(key) {
		return ErrCommand
	}
	command := repository.CommandSharedExpenseAdminClosureParams{
		HouseholdID: household, ActorID: actor, ExpenseID: expense, Confirm: true,
	}
	data, err := json.Marshal(command)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(data)
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repository.New(tx)
	allowed, err := q.HasPersonalAdminVoid(ctx, repository.HasPersonalAdminVoidParams{
		HouseholdID: household, ActorID: actor, ExpenseID: expense,
	})
	if err != nil {
		return err
	}
	if !allowed {
		return ErrUnavailable
	}
	if err := lockHousehold(ctx, q, household); err != nil {
		return err
	}
	const op = "shared_expense.confirm_personal_admin_void"
	reservation, replay, err := idempotency.Reserve(ctx, tx, actor, op, resource, key, hash[:], 204)
	if err != nil {
		return err
	}
	if !replay.Valid {
		id, err := q.CommandSharedExpenseAdminClosure(ctx, command)
		if err != nil {
			return err
		}
		if err := idempotency.Complete(ctx, tx, actor, resource, reservation, id, 204); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func checkExpensePayer(ctx context.Context, q *repository.Queries, household, actor, expense pgtype.UUID, allowRegistrar bool, denied error) error {
	payer, err := q.IsSharedExpensePayer(ctx, repository.IsSharedExpensePayerParams{
		HouseholdID: household, ActorID: actor, ExpenseID: expense, AllowRegistrar: allowRegistrar,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnavailable
	}
	if err == nil && !payer {
		return denied
	}
	return err
}
