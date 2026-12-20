package sharedexpenses

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const resourceReimbursement = "HOUSEHOLD_REIMBURSEMENT"

type ReimbursementCommand struct {
	Action         string
	ID             pgtype.UUID
	CounterpartyID pgtype.UUID
	AccountID      pgtype.UUID
	Date           string
	AmountMinor    int64
}

func (s *Service) ExecuteReimbursement(ctx context.Context, scope spaces.AuthorizedSpace, key string, command ReimbursementCommand) (pgtype.UUID, error) {
	id, err := s.executeReimbursement(ctx, scope, key, command)
	return id, mapDatabaseError(err)
}

func (s *Service) executeReimbursement(ctx context.Context, scope spaces.AuthorizedSpace, key string, command ReimbursementCommand) (pgtype.UUID, error) {
	if scope.Kind() != spaces.KindHousehold || !scope.ActorUserID().Valid {
		return pgtype.UUID{}, ErrUnavailable
	}
	if !idempotency.ValidKey(key) {
		return pgtype.UUID{}, ErrCommand
	}
	var date pgtype.Date
	status := int16(200)
	switch command.Action {
	case "REGISTER":
		day, err := time.Parse(time.DateOnly, command.Date)
		if err != nil || day.Year() < 1900 || day.Year() > 9999 {
			return pgtype.UUID{}, ErrExpenseDate
		}
		if command.ID.Valid || !command.CounterpartyID.Valid || !command.AccountID.Valid {
			return pgtype.UUID{}, ErrCommand
		}
		date = pgtype.Date{Time: day, Valid: true}
		status = 201
	case "CONFIRM", "DISPUTE", "CANCEL":
		if !command.ID.Valid || !command.CounterpartyID.Valid || command.Date != "" || command.AmountMinor != 0 ||
			command.AccountID.Valid != (command.Action == "CONFIRM") {
			return pgtype.UUID{}, ErrCommand
		}
	default:
		return pgtype.UUID{}, ErrCommand
	}
	payload, err := json.Marshal(struct {
		Household, Actor pgtype.UUID
		Command          ReimbursementCommand
	}{scope.SpaceID(), scope.ActorUserID(), command})
	if err != nil {
		return pgtype.UUID{}, err
	}
	hash := sha256.Sum256(payload)
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return pgtype.UUID{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := repository.New(tx)
	if err := lockMembership(ctx, q, scope); err != nil {
		return pgtype.UUID{}, err
	}
	reservation, replay, err := idempotency.Reserve(ctx, tx, scope.ActorUserID(), "reimbursement."+command.Action, resourceReimbursement, key, hash[:], status)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if replay.Valid {
		return replay, tx.Commit(ctx)
	}
	if date.Valid {
		if err := s.validateExpenseDate(ctx, tx, scope.ActorUserID(), date.Time); err != nil {
			return pgtype.UUID{}, err
		}
	}
	id, err := q.CommandHouseholdReimbursement(ctx, repository.CommandHouseholdReimbursementParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(), ReimbursementID: command.ID,
		CounterpartyID: command.CounterpartyID, Action: command.Action, AccountID: command.AccountID,
		EffectiveDate: date, AmountMinor: command.AmountMinor,
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err := idempotency.Complete(ctx, tx, scope.ActorUserID(), resourceReimbursement, reservation, id, status); err != nil {
		return pgtype.UUID{}, err
	}
	return id, tx.Commit(ctx)
}

type Reimbursement struct {
	ID            string `json:"id"`
	DebtorID      string `json:"debtorId"`
	CreditorID    string `json:"creditorId"`
	EffectiveDate string `json:"effectiveDate"`
	AmountMinor   string `json:"amountMinor"`
	Status        string `json:"status"`
}

func (s *Service) Reimbursements(ctx context.Context, scope spaces.AuthorizedSpace) ([]Reimbursement, error) {
	if scope.Kind() != spaces.KindHousehold {
		return nil, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadHouseholdReimbursements(ctx, repository.ReadHouseholdReimbursementsParams{
		HouseholdID: scope.SpaceID(), ActorID: scope.ActorUserID(),
	})
	if err != nil {
		return nil, mapDatabaseError(err)
	}
	if raw == nil {
		return nil, ErrUnavailable
	}
	var payments []Reimbursement
	if err := json.Unmarshal(raw, &payments); err != nil {
		return nil, err
	}
	return payments, nil
}
