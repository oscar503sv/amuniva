package sharedexpenses

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/oscar503sv/amuniva/backend/internal/identity"
	"github.com/oscar503sv/amuniva/backend/internal/infra/db/idempotency"
	"github.com/oscar503sv/amuniva/backend/internal/sharedexpenses/internal/repository"
	"github.com/oscar503sv/amuniva/backend/internal/spaces"
)

const resourceReimbursement = "HOUSEHOLD_REIMBURSEMENT"

type ReimbursementCommand struct {
	Reason         string `json:",omitempty"`
	Action         string
	ID             pgtype.UUID
	CounterpartyID pgtype.UUID
	AccountID      pgtype.UUID
	Date           string
	AmountMinor    int64
}

func (s *Service) ExecuteReimbursement(ctx context.Context, scope spaces.AuthorizedSpace, key string, command ReimbursementCommand) (pgtype.UUID, error) {
	if scope.Kind() != spaces.KindHousehold {
		return pgtype.UUID{}, ErrUnavailable
	}
	id, err := s.executeReimbursement(ctx, scope.SpaceID(), scope.ActorUserID(), scope, key, command)
	return id, mapDatabaseError(err)
}

func (s *Service) ExecutePersonalReimbursement(ctx context.Context, principal identity.Principal, householdID pgtype.UUID, key string, command ReimbursementCommand) (pgtype.UUID, error) {
	var actor pgtype.UUID
	if actor.Scan(principal.UserID()) != nil || !actor.Valid {
		return pgtype.UUID{}, ErrUnavailable
	}
	id, err := s.executeReimbursement(ctx, householdID, actor, spaces.AuthorizedSpace{}, key, command)
	return id, mapDatabaseError(err)
}

func (s *Service) executeReimbursement(ctx context.Context, householdID, actorID pgtype.UUID, scope spaces.AuthorizedSpace, key string, command ReimbursementCommand) (pgtype.UUID, error) {
	if !idempotency.ValidKey(key) {
		return pgtype.UUID{}, ErrCommand
	}
	if command.Action == "DISPUTE" {
		switch command.Reason {
		case "NOT_RECEIVED", "WRONG_AMOUNT", "OTHER":
		default:
			return pgtype.UUID{}, ErrDisputeReason
		}
	} else if command.Reason != "" {
		return pgtype.UUID{}, ErrDisputeReason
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
	}{householdID, actorID, command})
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
	if err := authorizeReimbursement(ctx, q, householdID, actorID, command); err != nil {
		return pgtype.UUID{}, err
	}
	if scope.Kind() == spaces.KindHousehold {
		if err := lockMembership(ctx, q, scope); err != nil {
			return pgtype.UUID{}, err
		}
	} else {
		if err := lockHousehold(ctx, q, householdID); err != nil {
			return pgtype.UUID{}, err
		}
		member, err := q.CheckHouseholdMembershipHistory(ctx, repository.CheckHouseholdMembershipHistoryParams{
			HouseholdID: householdID, ActorID: actorID,
		})
		if err != nil {
			return pgtype.UUID{}, err
		}
		if !member {
			return pgtype.UUID{}, ErrUnavailable
		}
	}
	reservation, replay, err := idempotency.Reserve(ctx, tx, actorID, "reimbursement."+command.Action, resourceReimbursement, key, hash[:], status)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if replay.Valid {
		return replay, tx.Commit(ctx)
	}
	if date.Valid {
		if err := s.validateExpenseDate(ctx, tx, actorID, date.Time); err != nil {
			return pgtype.UUID{}, err
		}
	}
	id, err := q.CommandHouseholdReimbursement(ctx, repository.CommandHouseholdReimbursementParams{
		HouseholdID: householdID, ActorID: actorID, ReimbursementID: command.ID,
		CounterpartyID: command.CounterpartyID, Action: command.Action, AccountID: command.AccountID,
		EffectiveDate: date, AmountMinor: command.AmountMinor,
		Reason: pgtype.Text{String: command.Reason, Valid: command.Reason != ""},
	})
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err := idempotency.Complete(ctx, tx, actorID, resourceReimbursement, reservation, id, status); err != nil {
		return pgtype.UUID{}, err
	}
	return id, tx.Commit(ctx)
}

// Check the actor's relationship before waiting on the household lock.
// The posting facade revalidates eligibility and state under that lock.
func authorizeReimbursement(ctx context.Context, q *repository.Queries, householdID, actorID pgtype.UUID, command ReimbursementCommand) error {
	var allowed bool
	var err error
	if command.Action == "REGISTER" {
		allowed, err = q.HasHouseholdReimbursementRelationship(ctx, repository.HasHouseholdReimbursementRelationshipParams{
			HouseholdID: householdID, ActorID: actorID, CounterpartyID: command.CounterpartyID,
		})
	} else {
		debtor, creditor := command.CounterpartyID, actorID
		if command.Action == "CANCEL" {
			debtor, creditor = actorID, command.CounterpartyID
		}
		allowed, err = q.HasHouseholdReimbursementRole(ctx, repository.HasHouseholdReimbursementRoleParams{
			HouseholdID: householdID, ReimbursementID: command.ID, DebtorID: debtor, CreditorID: creditor,
		})
	}
	if err == nil && !allowed {
		return ErrUnavailable
	}
	return err
}

type Reimbursement struct {
	DisputeReason *string `json:"disputeReason"`
	ID            string  `json:"id"`
	DebtorID      string  `json:"debtorId"`
	CreditorID    string  `json:"creditorId"`
	EffectiveDate string  `json:"effectiveDate"`
	AmountMinor   string  `json:"amountMinor"`
	Status        string  `json:"status"`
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

func (s *Service) PersonalHouseholdBalances(ctx context.Context, principal identity.Principal) (json.RawMessage, error) {
	var actor pgtype.UUID
	if actor.Scan(principal.UserID()) != nil || !actor.Valid {
		return nil, ErrUnavailable
	}
	raw, err := repository.New(s.db).ReadPersonalHouseholdBalances(ctx, actor)
	return raw, mapDatabaseError(err)
}
